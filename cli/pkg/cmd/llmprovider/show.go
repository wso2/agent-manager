// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package llmprovider

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

// ShowOptions carries the show command's dependencies.
type ShowOptions struct {
	IO     *iostreams.IOStreams
	Client func(context.Context) (*amsvc.ClientWithResponses, error)
	Scope  render.Scope
	Name   string
}

// GatewayState is one gateway the provider is placed on and how its
// deployment stands there.
type GatewayState struct {
	Gateway string `json:"gateway"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	// Removing marks a gateway the provider is no longer placed on whose
	// deployment is still being removed, or failed to be removed.
	Removing bool `json:"removing,omitempty"`
}

// ShowResult is the --json payload of show.
type ShowResult struct {
	Provider      *amsvc.LlmProviderDocument      `json:"provider"`
	GatewayConfig *amsvc.LlmProviderGatewayConfig `json:"gatewayConfig,omitempty"`
	Gateways      []GatewayState                  `json:"gateways"`
	// Warning says why the gateway part is missing (the AI Gateway is off).
	Warning string `json:"warning,omitempty"`
}

// Statuses for a placed gateway with no deployment, or one the server no
// longer knows.
const (
	statusNotDeployed     = "NOT DEPLOYED"
	statusGatewayNotFound = "GATEWAY NOT FOUND"
)

const gatewayOff = "AI Gateway is disabled; gateway placement and deployment status are unavailable"

// NewShowCmd builds "llm-provider show".
func NewShowCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ShowOptions{IO: f.IOStreams, Client: f.AIGateway}
	return &cobra.Command{
		Use:     "show <name>",
		Short:   "Show an LLM provider and where it is deployed",
		Example: "  amctl llm-provider show openai-main",
		Args:    cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return cmdutil.CompleteLLMProviders(cmd, f), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// The org comes from the token, so --org is ignored.
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runShow(cmd.Context(), opts)
		},
	}
}

func runShow(ctx context.Context, o *ShowOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	res, err := loadShow(ctx, client, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, res)
	}
	return printShow(o.IO, res)
}

func loadShow(ctx context.Context, c *amsvc.ClientWithResponses, name string) (ShowResult, error) {
	p, err := c.GetLLMProviderWithResponse(ctx, name)
	if err != nil {
		return ShowResult{}, clierr.Newf(clierr.Transport, "%v", err)
	}
	if p.JSON200 == nil {
		return ShowResult{}, cmdutil.ErrorFromServer(p.HTTPResponse, cmdutil.FirstNonNil(p.JSON400, p.JSON401, p.JSON404, p.JSON500))
	}
	res := ShowResult{Provider: p.JSON200, Gateways: []GatewayState{}}
	gc, err := c.GetLLMProviderGatewayConfigWithResponse(ctx, name)
	if err != nil {
		return ShowResult{}, clierr.Newf(clierr.Transport, "%v", err)
	}
	if gc.JSON200 == nil {
		e := cmdutil.ErrorFromServer(gc.HTTPResponse, cmdutil.FirstNonNil(gc.JSON401, gc.JSON403, gc.JSON404, gc.JSON500))
		if e.Code == clierr.FeatureUnavailable {
			res.Warning = gatewayOff
			return res, nil
		}
		return ShowResult{}, e
	}
	res.GatewayConfig = gc.JSON200
	var placed []string
	if gc.JSON200.Gateways != nil {
		placed = *gc.JSON200.Gateways
	}
	res.Gateways, err = gatewayStates(ctx, c, name, placed)
	if err != nil {
		var ce clierr.CLIError
		if errors.As(err, &ce) && ce.Code == clierr.FeatureUnavailable {
			res.Warning = gatewayOff
			return res, nil
		}
		return ShowResult{}, err
	}
	return res, nil
}

// gatewayStates reports the status of the provider's latest deployment on
// each placed gateway, then on each gateway it is still being removed from:
// a removal leaves the placement at once, but the deployment stays until the
// gateway confirms, and stays FAILED if it never does. Deployments name their
// gateway by UUID and the placement by handle, so one gateway list maps them.
func gatewayStates(ctx context.Context, c *amsvc.ClientWithResponses, name string, placed []string) ([]GatewayState, error) {
	d, err := c.GetLLMProviderDeploymentsWithResponse(ctx, name, &amsvc.GetLLMProviderDeploymentsParams{})
	if err != nil {
		return nil, clierr.Newf(clierr.Transport, "%v", err)
	}
	if d.JSON200 == nil {
		return nil, cmdutil.ErrorFromServer(d.HTTPResponse, cmdutil.FirstNonNil(d.JSON400, d.JSON401, d.JSON404, d.JSON500))
	}
	latest := map[string]amsvc.LLMDeploymentResponse{}
	for _, dep := range *d.JSON200 {
		if dep.Status == amsvc.LLMDeploymentResponseStatusARCHIVED {
			continue
		}
		id := dep.GatewayId.String()
		if cur, ok := latest[id]; !ok || dep.CreatedAt.After(cur.CreatedAt) {
			latest[id] = dep
		}
	}
	out := make([]GatewayState, 0, len(placed))
	if len(placed) == 0 && len(latest) == 0 {
		return out, nil
	}
	uidOf, handleOf, err := gatewayNames(ctx, c)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, h := range placed {
		st := GatewayState{Gateway: h, Status: statusNotDeployed}
		uid, ok := uidOf[h]
		if !ok {
			// Offset paging can skip a gateway when another is deleted
			// between pages, so ask for this one before calling it missing.
			if uid, err = gatewayUID(ctx, c, h); err != nil {
				return nil, err
			}
			ok = uid != ""
		}
		if !ok {
			st.Status = statusGatewayNotFound
		} else if dep, ok := latest[uid]; ok {
			seen[uid] = true
			st.Status, st.Reason = string(dep.Status), deref(dep.StatusReason)
		}
		out = append(out, st)
	}
	var removing []GatewayState
	for uid, dep := range latest {
		if seen[uid] || dep.Status == amsvc.LLMDeploymentResponseStatusUNDEPLOYED {
			continue
		}
		gw := handleOf[uid]
		if gw == "" {
			gw = uid
		}
		removing = append(removing, GatewayState{Gateway: gw, Status: string(dep.Status), Reason: deref(dep.StatusReason),
			Removing: dep.StatusDesired != nil && *dep.StatusDesired == amsvc.LLMDeploymentResponseStatusDesiredUNDEPLOYED})
	}
	sort.Slice(removing, func(i, j int) bool { return removing[i].Gateway < removing[j].Gateway })
	return append(out, removing...), nil
}

// gatewayUID looks one gateway up by handle; "" means it does not exist.
func gatewayUID(ctx context.Context, c *amsvc.ClientWithResponses, handle string) (string, error) {
	g, err := c.GetGatewayWithResponse(ctx, handle)
	if err != nil {
		return "", clierr.Newf(clierr.Transport, "%v", err)
	}
	if g.JSON404 != nil {
		return "", nil
	}
	if g.JSON200 == nil {
		return "", cmdutil.ErrorFromServer(g.HTTPResponse, cmdutil.FirstNonNil(g.JSON401, g.JSON500))
	}
	if g.JSON200.Metadata.Uid == nil {
		return "", nil
	}
	return g.JSON200.Metadata.Uid.String(), nil
}

// gatewayNames lists the org's gateways, across pages, as handle → UUID and
// UUID → handle.
func gatewayNames(ctx context.Context, c *amsvc.ClientWithResponses) (map[string]string, map[string]string, error) {
	uidOf, handleOf := map[string]string{}, map[string]string{}
	limit := int32(100)
	for offset := int32(0); ; offset += limit {
		off := offset
		resp, err := c.ListGatewaysWithResponse(ctx, &amsvc.ListGatewaysParams{Limit: &limit, Offset: &off})
		if err != nil {
			return nil, nil, clierr.Newf(clierr.Transport, "%v", err)
		}
		if resp.JSON200 == nil {
			return nil, nil, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON500))
		}
		for _, g := range resp.JSON200.List {
			if g.Metadata.Uid != nil {
				uidOf[g.Metadata.Name] = g.Metadata.Uid.String()
				handleOf[g.Metadata.Uid.String()] = g.Metadata.Name
			}
		}
		if int32(len(resp.JSON200.List)) < limit {
			return uidOf, handleOf, nil
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func printShow(ios *iostreams.IOStreams, r ShowResult) error {
	w, cs := ios.Out, ios.ColorScheme()
	p := r.Provider
	fmt.Fprintf(w, "name:          %s\n", cs.Bold(p.Metadata.Name))
	fmt.Fprintf(w, "display name:  %s\n", p.Spec.DisplayName)
	if p.Spec.Description != nil && *p.Spec.Description != "" {
		fmt.Fprintf(w, "description:   %s\n", *p.Spec.Description)
	}
	fmt.Fprintf(w, "template:      %s\n", p.Spec.Template)
	for _, u := range []struct {
		label string
		ep    *amsvc.UpstreamEndpoint
	}{{"upstream:      ", p.Spec.Upstream.Main}, {"sandbox:       ", p.Spec.Upstream.Sandbox}} {
		if u.ep == nil {
			continue
		}
		target := cmdutil.Deref(u.ep.Url)
		if u.ep.Url == nil && u.ep.Ref != nil {
			target = "ref " + *u.ep.Ref
		}
		fmt.Fprintf(w, "%s%s  (auth: %s)\n", u.label, target, cmdutil.AuthSummary(u.ep.Auth))
	}
	if gc := r.GatewayConfig; gc != nil {
		ctx := "/"
		if gc.Context != nil && *gc.Context != "" {
			ctx = *gc.Context
		}
		fmt.Fprintf(w, "context:       %s\n", ctx)
		fmt.Fprintf(w, "in catalog:    %s\n", cmdutil.YesNo(gc.InCatalog, true))
	}
	fmt.Fprintf(w, "created:       %s\n", cs.Gray(cmdutil.DateOf(p.Metadata.CreationTimestamp)))
	if r.Warning != "" {
		fmt.Fprintf(ios.ErrOut, "! %s\n", r.Warning)
		return nil
	}
	if len(r.Gateways) == 0 {
		fmt.Fprintln(w, "gateways:      none")
		return nil
	}
	fmt.Fprintln(w)
	tp := tableprinter.New(ios, "GATEWAY", "STATUS", "DETAIL")
	for _, g := range r.Gateways {
		tp.AddField(g.Gateway)
		tp.AddField(g.Status)
		tp.AddField(detailOf(g))
		tp.EndRow()
	}
	return tp.Render()
}

// detailOf is a gateway row's DETAIL: the status reason, marked when the
// provider is being removed from that gateway.
func detailOf(g GatewayState) string {
	switch {
	case g.Removing && g.Reason != "":
		return "removing: " + g.Reason
	case g.Removing:
		return "removing"
	}
	return g.Reason
}
