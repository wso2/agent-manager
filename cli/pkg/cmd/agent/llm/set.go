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

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmd/agent/modelconfig"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// setMode says what a write may do with the named config.
type setMode int

const (
	// modeUpsert is the deprecated "set": create the config, or update it.
	modeUpsert setMode = iota
	// modeCreate refuses a config that already exists.
	modeCreate
	// modeUpdate refuses a config that does not exist.
	modeUpdate
)

// SetOptions holds the dependencies and inputs shared by "agent llm create",
// "agent llm update" and the deprecated "agent llm set"; Mode tells them apart.
type SetOptions struct {
	Mode         setMode
	IO           *iostreams.IOStreams
	Client       func(context.Context) (*amsvc.ClientWithResponses, error)
	ResolveScope func(*cobra.Command, bool, bool) (string, string, error)
	MakeScope    func(org, proj, agent string) render.Scope
	ResolveAgent func([]string) (string, []string, error)

	Org       string
	Proj      string
	Scope     render.Scope
	AgentName string

	Name        string
	Provider    string
	URLEnv      string
	APIKeyEnv   string
	Description string
}

// NewCreateCmd builds "agent llm create", which adds a LLM config and
// fails if one with the name exists.
func NewCreateCmd(f *cmdutil.Factory) *cobra.Command {
	return newWriteCmd(f, modeCreate, "create [agent] --name <config> --provider <handle>", "Bind an LLM provider to an agent")
}

// NewUpdateCmd builds "agent llm update", which changes an existing LLM
// config; flags left out keep their stored values.
func NewUpdateCmd(f *cmdutil.Factory) *cobra.Command {
	return newWriteCmd(f, modeUpdate, "update [agent] --name <config> [--provider <handle>]", "Change an agent's LLM config")
}

// NewSetCmd builds the deprecated "agent llm set", which creates or updates.
func NewSetCmd(f *cmdutil.Factory) *cobra.Command {
	return newWriteCmd(f, modeUpsert, "set [agent] --name <config> --provider <handle>", "Bind an LLM provider to an agent")
}

func newWriteCmd(f *cmdutil.Factory, mode setMode, use, short string) *cobra.Command {
	opts := &SetOptions{
		Mode:         mode,
		IO:           f.IOStreams,
		Client:       f.AIGateway,
		ResolveScope: f.ResolveOrgProject,
		MakeScope:    f.AgentScope,
		ResolveAgent: f.ResolveAgent,
	}

	cmd := &cobra.Command{
		Use:   use,
		Short: short,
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
			return runSet(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Name, "name", "", "Name of the LLM configuration (required)")
	cmd.Flags().StringVar(&opts.Provider, "provider", "", "Handle of a configured LLM provider (required, except on update)")
	cmd.Flags().StringVar(&opts.URLEnv, "url-env", "", "Env var name for the provider URL (default: auto-generated)")
	cmd.Flags().StringVar(&opts.APIKeyEnv, "api-key-env", "", "Env var name for the provider API key (default: auto-generated)")
	cmd.Flags().StringVar(&opts.APIKeyEnv, "apikey-env", "", "Env var name for the provider API key")
	_ = cmd.Flags().MarkDeprecated("apikey-env", "use --api-key-env instead")
	cmd.Flags().StringVar(&opts.Description, "description", "", "Optional description for the configuration")
	_ = cmd.MarkFlagRequired("name")
	if mode != modeUpdate {
		_ = cmd.MarkFlagRequired("provider")
	}
	return cmd
}

func runSet(ctx context.Context, o *SetOptions) error {
	if err := cmdutil.ValidatePathParam("agent name", o.AgentName); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if o.URLEnv != "" {
		if err := cmdutil.ValidateEnvVarName("--url-env", o.URLEnv); err != nil {
			return render.Error(o.IO, o.Scope, err)
		}
	}
	if o.APIKeyEnv != "" {
		if err := cmdutil.ValidateEnvVarName("--api-key-env", o.APIKeyEnv); err != nil {
			return render.Error(o.IO, o.Scope, err)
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
	switch {
	case found && o.Mode == modeCreate:
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Conflict,
			"LLM config %q already exists on agent %q; to change it, use: amctl agent llm update", o.Name, o.AgentName))
	case !found && o.Mode == modeUpdate:
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.NotFound,
			"LLM config %q not found on agent %q; to add it, use: amctl agent llm create", o.Name, o.AgentName))
	}

	envVars := modelconfig.BuildEnvVars(o.URLEnv, o.APIKeyEnv)

	var result *amsvc.AgentModelConfigDocument
	var verb string
	if !found {
		body := amsvc.AgentModelConfigDocument{
			ApiVersion: amsvc.AgentModelConfigDocumentApiVersionAiControlPlaneChoreolabsComv1,
			Kind:       amsvc.AgentModelConfig,
			Metadata:   amsvc.GatewayDocumentMetadata{Name: o.Name, Annotations: cmdutil.AgentAnnotations(o.Proj, o.AgentName)},
			Spec: amsvc.AgentModelConfigSpec{
				ProviderName:         o.Provider,
				EnvironmentVariables: envVars,
				Description:          modelconfig.OptionalString(o.Description),
			},
		}
		resp, err := client.CreateAgentModelConfigWithResponse(ctx, o.AgentName, &amsvc.CreateAgentModelConfigParams{Project: o.Proj}, body)
		if err != nil {
			return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
		}
		if resp.JSON201 == nil {
			return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse,
				cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON409, resp.JSON500)))
		}
		result, verb = resp.JSON201, "created"
	} else {
		// Read-modify-write: the PUT carries the whole document, so start from the stored one.
		current, err := client.GetAgentModelConfigWithResponse(ctx, o.AgentName, id, &amsvc.GetAgentModelConfigParams{Project: o.Proj})
		if err != nil {
			return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
		}
		if current.JSON200 == nil {
			return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(current.HTTPResponse,
				cmdutil.FirstNonNil(current.JSON400, current.JSON404, current.JSON500)))
		}
		body := *current.JSON200
		body.Status = nil
		body.Metadata.Annotations = cmdutil.AgentAnnotations(o.Proj, o.AgentName)
		if o.Provider != "" {
			body.Spec.ProviderName = o.Provider
		}
		if envVars != nil {
			body.Spec.EnvironmentVariables = envVars
		}
		if d := modelconfig.OptionalString(o.Description); d != nil {
			body.Spec.Description = d
		}
		resp, err := client.UpdateAgentModelConfigWithResponse(ctx, o.AgentName, id, &amsvc.UpdateAgentModelConfigParams{Project: o.Proj}, body)
		if err != nil {
			return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
		}
		if resp.JSON200 == nil {
			return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(resp.HTTPResponse,
				cmdutil.FirstNonNil(resp.JSON400, resp.JSON404, resp.JSON500)))
		}
		result, verb = resp.JSON200, "updated"
	}

	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, result)
	}
	cs := o.IO.StderrColorScheme()
	fmt.Fprintf(o.IO.ErrOut, "%s %s LLM config %q: bound provider %q\n",
		cs.SuccessIcon(), verb, o.Name, result.Spec.ProviderName)
	return nil
}
