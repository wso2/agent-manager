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

package gateway

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// ShowOptions holds the dependencies and resolved inputs for "gateway show".
type ShowOptions struct {
	IO           *iostreams.IOStreams
	Client       func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(org, proj string) render.Scope

	Org     string
	Scope   render.Scope
	Gateway string
}

// NewShowCmd builds "gateway show", which prints a gateway. It is also
// registered as the deprecated "gateway get".
func NewShowCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ShowOptions{
		IO:           f.IOStreams,
		Client:       f.AIGateway,
		ResolveScope: f.ResolveOrgProject,
		MakeScope:    f.Scope,
	}
	cmd := &cobra.Command{
		Use:   "show <gateway>",
		Short: "Show details of a gateway by name or UUID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			org, _, err := opts.ResolveScope(cmd, true, false)
			scope := opts.MakeScope(org, "")
			if err != nil {
				return render.Error(opts.IO, scope, err)
			}
			opts.Org, opts.Scope = org, scope
			opts.Gateway = args[0]
			return runShow(cmd.Context(), opts)
		},
	}
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return cmdutil.CompleteGateways(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
	return cmd
}

func runShow(ctx context.Context, o *ShowOptions) error {
	if err := cmdutil.ValidatePathParam("gateway", o.Gateway); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}

	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}

	resp, err := client.GetGatewayWithResponse(ctx, o.Gateway)
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse,
			cmdutil.FirstNonNil(resp.JSON401, resp.JSON404, resp.JSON500)))
	}

	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, resp.JSON200)
	}

	g := resp.JSON200
	v := viewOf(g)
	w := o.IO.Out
	cs := o.IO.ColorScheme()
	fmt.Fprintf(w, "name:          %s\n", cs.Bold(v.name))
	fmt.Fprintf(w, "display name:  %s\n", v.displayName)
	fmt.Fprintf(w, "uuid:          %s\n", v.uid)
	fmt.Fprintf(w, "type:          %s\n", v.gwType)
	fmt.Fprintf(w, "hosting:       %s\n", v.hosting)
	fmt.Fprintf(w, "status:        %s\n", v.status)
	fmt.Fprintf(w, "endpoint:      %s\n", v.endpoint)
	if g.Spec.RuntimeUrl != nil && *g.Spec.RuntimeUrl != "" {
		fmt.Fprintf(w, "runtime url:   %s\n", *g.Spec.RuntimeUrl)
	}
	fmt.Fprintf(w, "critical:      %t\n", g.Spec.IsCritical != nil && *g.Spec.IsCritical)
	fmt.Fprintf(w, "org:           %s\n", o.Org)
	if g.Metadata.CreationTimestamp != nil {
		fmt.Fprintf(w, "created:       %s\n", cs.Gray(g.Metadata.CreationTimestamp.Format("2006-01-02T15:04:05Z07:00")))
	}
	return nil
}
