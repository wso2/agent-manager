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

	"github.com/spf13/cobra"

	openapi_types "github.com/oapi-codegen/runtime/types"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

// NewLLMCmd is the `agent llm` command group for managing an agent's LLM
// provider configurations, after the agent is created.
func NewLLMCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "llm",
		Short: "Manage an agent's LLM provider configurations",
	}
	cmd.AddCommand(NewListCmd(f))
	cmd.AddCommand(NewShowCmd(f))
	cmd.AddCommand(cmdutil.Deprecate(f.IOStreams, NewShowCmd(f), "get", "amctl agent llm show"))
	cmd.AddCommand(NewCreateCmd(f))
	cmd.AddCommand(NewUpdateCmd(f))
	cmd.AddCommand(NewDeleteCmd(f))
	cmd.AddCommand(cmdutil.Deprecate(f.IOStreams, NewSetCmd(f), "set", "amctl agent llm create or update"))
	cmd.AddCommand(cmdutil.Deprecate(f.IOStreams, NewDeleteCmd(f), "unset", "amctl agent llm delete"))
	return cmd
}

// findLLMConfigByName resolves a config name to its UUID via List, considering
// only llm-typed configs. found is false when no llm config matches the name.
func findLLMConfigByName(ctx context.Context, client *amsvc.ClientWithResponses, org, proj, agent, name string) (openapi_types.UUID, bool, error) {
	resp, err := client.ListAgentModelConfigsWithResponse(ctx, agent, &amsvc.ListAgentModelConfigsParams{Project: proj})
	if err != nil {
		return openapi_types.UUID{}, false, clierr.Newf(clierr.Transport, "%v", err)
	}
	if resp.JSON200 == nil {
		return openapi_types.UUID{}, false, cmdutil.ErrorFromServer(resp.HTTPResponse, resp.JSON500)
	}
	for _, c := range resp.JSON200.List {
		if c.Metadata.Name == name && c.Metadata.Uid != nil {
			return *c.Metadata.Uid, true, nil
		}
	}
	return openapi_types.UUID{}, false, nil
}
