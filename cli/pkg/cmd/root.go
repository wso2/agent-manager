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

package cmd

import (
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/wso2/agent-manager/cli/pkg/cmd/agent"
	"github.com/wso2/agent-manager/cli/pkg/cmd/api"
	amapply "github.com/wso2/agent-manager/cli/pkg/cmd/apply"
	amcontext "github.com/wso2/agent-manager/cli/pkg/cmd/context"
	"github.com/wso2/agent-manager/cli/pkg/cmd/gateway"
	"github.com/wso2/agent-manager/cli/pkg/cmd/llmprovider"
	"github.com/wso2/agent-manager/cli/pkg/cmd/mcpproxy"
	"github.com/wso2/agent-manager/cli/pkg/cmd/mcpserver"
	"github.com/wso2/agent-manager/cli/pkg/cmd/model"
	"github.com/wso2/agent-manager/cli/pkg/cmd/project"
	"github.com/wso2/agent-manager/cli/pkg/cmd/skills"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/version"
)

func NewRootCmd(f *cmdutil.Factory) (*cobra.Command, error) {
	cmd := &cobra.Command{
		Use:           "amctl",
		Short:         "Interact with Agent Manager via CLI",
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	cmd.Version = version.Short()
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return cmdutil.FlagErrorWrap(err)
	})
	cmdutil.EnableOrgOverride(cmd, f)
	cmd.PersistentFlags().BoolVar(&f.IOStreams.JSON, "json", false, "Output as JSON envelopes")

	cmd.AddCommand(NewLoginCmd(f))
	cmd.AddCommand(agent.NewAgentCmd(f))
	cmd.AddCommand(api.NewAPICmd(f))
	cmd.AddCommand(amcontext.NewContextCmd(f))
	cmd.AddCommand(gateway.NewGatewayCmd(f))
	cmd.AddCommand(llmprovider.NewLLMProviderCmd(f))
	cmd.AddCommand(model.NewModelCmd(f))
	cmd.AddCommand(model.NewModelEndpointCmd(f))
	cmd.AddCommand(mcpserver.NewMCPServerCmd(f))
	cmd.AddCommand(mcpproxy.NewMCPProxyCmd(f))
	cmd.AddCommand(project.NewProjectCmd(f))
	cmd.AddCommand(amapply.NewApplyCmd(f))
	cmd.AddCommand(amapply.NewDeleteCmd(f))
	cmd.AddCommand(NewVersionCmd())
	cmd.AddCommand(skills.NewSkillsCmd(f))

	linkAlias := amcontext.NewLinkCmd(f)
	linkAlias.Hidden = true
	unlinkAlias := amcontext.NewUnlinkCmd(f)
	unlinkAlias.Hidden = true
	cmd.AddCommand(linkAlias)
	cmd.AddCommand(unlinkAlias)
	disableFileCompletion(cmd)

	return cmd, nil
}

func disableFileCompletion(cmd *cobra.Command) {
	if cmd.ValidArgsFunction == nil {
		cmd.ValidArgsFunction = cobra.NoFileCompletions
	}
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if _, ok := cmd.GetFlagCompletionFunc(f.Name); !ok {
			_ = cmd.RegisterFlagCompletionFunc(f.Name, cobra.NoFileCompletions)
		}
	})
	for _, child := range cmd.Commands() {
		disableFileCompletion(child)
	}
}
