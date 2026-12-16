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
	if gc.JSON200.Gateways == nil || len(*gc.JSON200.Gateways) == 0 {
		return res, nil
	}
	res.Gateways, err = gatewayStates(ctx, c, name, *gc.JSON200.Gateways)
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

// gatewayStates reports, per placed gateway handle, the status of the
// provider's latest deployment there. Deployments name their gateway by
// UUID, the placement by handle, so each handle is looked up.
func gatewayStates(ctx context.Context, c *amsvc.ClientWithResponses, name string, handles []string) ([]GatewayState, error) {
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
	out := make([]GatewayState, 0, len(handles))
	for _, h := range handles {
		st := GatewayState{Gateway: h, Status: statusNotDeployed}
		gw, err := c.GetGatewayWithResponse(ctx, h)
		if err != nil {
			return nil, clierr.Newf(clierr.Transport, "%v", err)
		}
		switch {
		case gw.JSON404 != nil || (gw.HTTPResponse != nil && gw.HTTPResponse.StatusCode == 404):
			st.Status = statusGatewayNotFound
		case gw.JSON200 == nil:
			return nil, cmdutil.ErrorFromServer(gw.HTTPResponse, cmdutil.FirstNonNil(gw.JSON401, gw.JSON500))
		case gw.JSON200.Metadata.Uid != nil:
			if dep, ok := latest[gw.JSON200.Metadata.Uid.String()]; ok {
				st.Status = string(dep.Status)
				if dep.StatusReason != nil {
					st.Reason = *dep.StatusReason
				}
			}
		}
		out = append(out, st)
	}
	return out, nil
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
		tp.AddField(g.Reason)
		tp.EndRow()
	}
	return tp.Render()
}
