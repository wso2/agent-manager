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
	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

// NewGatewayCmd builds the `gateway` command group. Gateways are org-scoped and
// shared by LLM providers, MCP proxies and IdP config, so this is a top-level noun
// rather than a subcommand of any one consumer.
func NewGatewayCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "gateway",
		Short:   "List and inspect gateways in an organization",
		Aliases: []string{"gateways"},
	}
	cmd.AddCommand(NewListCmd(f))
	cmd.AddCommand(NewShowCmd(f))
	cmd.AddCommand(cmdutil.Deprecate(f.IOStreams, NewShowCmd(f), "get", "amctl gateway show"))
	return cmd
}
