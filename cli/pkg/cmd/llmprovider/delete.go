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
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

type DeleteOptions struct {
	IO        *iostreams.IOStreams
	Prompter  prompter.Prompter
	Client    func(context.Context) (*amsvc.ClientWithResponses, error)
	MakeScope func(org, proj string) render.Scope

	Scope    render.Scope
	Provider string
	Yes      bool
}

type DeleteResult struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

func NewDeleteCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &DeleteOptions{
		IO:        f.IOStreams,
		Prompter:  f.Prompter,
		Client:    f.AIGateway,
		MakeScope: f.Scope,
	}
	cmd := &cobra.Command{
		Use:   "delete <provider>",
		Short: "Delete an LLM provider",
		Long:  "Delete an LLM provider by its handle, the id 'amctl llm-provider list' shows.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The org comes from the token, so --org is ignored.
			opts.Scope = opts.MakeScope("", "")
			opts.Provider = args[0]
			return runDelete(cmd.Context(), opts)
		},
	}
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip confirmation prompt")
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return cmdutil.CompleteLLMProviders(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
	return cmd
}

func runDelete(ctx context.Context, o *DeleteOptions) error {
	if err := cmdutil.ValidatePathParam("provider", o.Provider); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if !o.Yes {
		if !o.IO.CanPrompt() {
			return render.Error(o.IO, o.Scope, clierr.New(clierr.ConfirmationRequired, "deletion requires --yes when stdin is not a terminal"))
		}
		if err := o.Prompter.ConfirmDeletion(o.Provider); err != nil {
			return render.Error(o.IO, o.Scope, clierr.Newf(clierr.ConfirmationRequired, "%v", err))
		}
	}

	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := client.DeleteLLMProviderWithResponse(ctx, o.Provider)
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if resp.HTTPResponse == nil || resp.HTTPResponse.StatusCode != http.StatusNoContent {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON403, resp.JSON404, cmdutil.ConflictError(resp.JSON409), resp.JSON500)))
	}

	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, DeleteResult{Name: o.Provider, Deleted: true})
	}

	cs := o.IO.StderrColorScheme()
	fmt.Fprintf(o.IO.ErrOut, "%s Deleted LLM provider %s\n", cs.SuccessIcon(), o.Provider)
	return nil
}
