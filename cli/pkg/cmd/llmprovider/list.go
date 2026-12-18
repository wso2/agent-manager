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

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

type ListOptions struct {
	IO        *iostreams.IOStreams
	Client    func(context.Context) (*amsvc.ClientWithResponses, error)
	MakeScope func(org, proj string) render.Scope

	Scope render.Scope
	Page  cmdutil.Page
}

func NewListCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ListOptions{
		IO:        f.IOStreams,
		Client:    f.AIGateway,
		MakeScope: f.Scope,
	}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the LLM providers in your organization",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The org comes from the token, so --org is ignored.
			opts.Scope = opts.MakeScope("", "")
			return runList(cmd.Context(), opts)
		},
	}
	cmdutil.AddPageFlags(cmd, &opts.Page)
	return cmd
}

func runList(ctx context.Context, o *ListOptions) error {
	if err := o.Page.Validate(); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}

	limit, offset := o.Page.Query()
	resp, err := client.ListLLMProvidersWithResponse(ctx, &amsvc.ListLLMProvidersParams{Limit: limit, Offset: offset})
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON500)))
	}

	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, resp.JSON200)
	}

	if len(resp.JSON200.List) == 0 {
		return render.EmptyList(o.IO, "No LLM providers found.")
	}

	tp := tableprinter.New(o.IO, "id", "name", "template", "created")
	cs := o.IO.ColorScheme()
	for _, p := range resp.JSON200.List {
		tp.AddField(p.Metadata.Name, tableprinter.WithColor(cs.Bold))
		tp.AddField(p.Spec.DisplayName)
		tp.AddField(p.Spec.Template)
		created := ""
		if p.Metadata.CreationTimestamp != nil {
			created = p.Metadata.CreationTimestamp.Format("2006-01-02")
		}
		tp.AddField(created, tableprinter.WithColor(cs.Gray))
		tp.EndRow()
	}
	if err := tp.Render(); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	cmdutil.PrintMore(o.IO, o.Page, len(resp.JSON200.List), resp.JSON200.Pagination)
	return nil
}
