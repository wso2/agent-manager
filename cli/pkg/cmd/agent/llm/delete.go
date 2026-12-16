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

package llm

import (
	"context"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	openapi_types "github.com/oapi-codegen/runtime/types"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// DeleteOptions holds the dependencies and resolved inputs for "agent llm delete".
type DeleteOptions struct {
	IO           *iostreams.IOStreams
	Prompter     prompter.Prompter
	Client       func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(org, proj, agent string) render.Scope
	ResolveAgent func([]string) (string, []string, error)

	Org       string
	Proj      string
	Scope     render.Scope
	AgentName string

	Name string
	Yes  bool
}

// UnsetResult is the JSON envelope payload for a full-config delete.
type UnsetResult struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// NewDeleteCmd builds "agent llm delete", which removes an agent's LLM
// config. It is also registered as the deprecated "agent llm unset".
func NewDeleteCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &DeleteOptions{
		IO:           f.IOStreams,
		Prompter:     f.Prompter,
		Client:       f.AIGateway,
		ResolveScope: f.ResolveOrgProject,
		MakeScope:    f.AgentScope,
		ResolveAgent: f.ResolveAgent,
	}

	cmd := &cobra.Command{
		Use:   "delete [agent] --name <config>",
		Short: "Remove an LLM provider binding from an agent",
		Long:  "Deletes the whole LLM configuration.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			org, proj, err := opts.ResolveScope(cmd, true, true)
			if err != nil {
				return render.Error(opts.IO, opts.MakeScope(org, proj, ""), err)
			}
			agent, _, agentErr := opts.ResolveAgent(args)
			scope := opts.MakeScope(org, proj, agent)
			if agentErr != nil {
				return render.Error(opts.IO, scope, agentErr)
			}
			opts.Org, opts.Proj, opts.Scope = org, proj, scope
			opts.AgentName = agent
			return runDelete(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Name, "name", "", "Name of the LLM configuration (required)")
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip confirmation prompt")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func runDelete(ctx context.Context, o *DeleteOptions) error {
	if err := cmdutil.ValidatePathParam("agent name", o.AgentName); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if !o.Yes {
		if !o.IO.CanPrompt() {
			return render.Error(o.IO, o.Scope, clierr.New(clierr.ConfirmationRequired, "deletion requires --yes when stdin is not a terminal"))
		}
		if err := o.Prompter.ConfirmDeletion(o.Name); err != nil {
			return render.Error(o.IO, o.Scope, clierr.Newf(clierr.ConfirmationRequired, "%v", err))
		}
	}

	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}

	id, found, err := findLLMConfigByName(ctx, client, o.Org, o.Proj, o.AgentName, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if !found {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.NotFound, "no LLM configuration named %q for agent %q", o.Name, o.AgentName))
	}

	return runDeleteConfig(ctx, o, client, id)
}

func runDeleteConfig(ctx context.Context, o *DeleteOptions, client *amsvc.ClientWithResponses, id openapi_types.UUID) error {
	resp, err := client.DeleteAgentModelConfigWithResponse(ctx, o.AgentName, id, &amsvc.DeleteAgentModelConfigParams{Project: o.Proj})
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if resp.HTTPResponse == nil || resp.HTTPResponse.StatusCode != http.StatusNoContent {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON404, resp.JSON500)))
	}

	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, UnsetResult{Name: o.Name, Deleted: true})
	}
	cs := o.IO.StderrColorScheme()
	fmt.Fprintf(o.IO.ErrOut, "%s deleted LLM config %q\n", cs.SuccessIcon(), o.Name)
	return nil
}
