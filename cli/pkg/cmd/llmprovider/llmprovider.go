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
	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

// NewLLMProviderCmd builds the `llm-provider` command group. The server takes the org from
// the token, so --org is ignored.
func NewLLMProviderCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "llm-provider",
		Short:   "Manage the LLM providers in your organization",
		Aliases: []string{"llm-providers"},
	}
	cmd.AddCommand(NewListCmd(f))
	cmd.AddCommand(NewShowCmd(f))
	cmd.AddCommand(NewCreateCmd(f))
	cmd.AddCommand(NewDeployCmd(f))
	cmd.AddCommand(NewDeleteCmd(f))
	cmd.AddCommand(NewInitCmd(f))
	cmd.AddCommand(NewExportCmd(f))
	return cmd
}
