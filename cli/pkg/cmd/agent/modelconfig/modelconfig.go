// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

// Package modelconfig holds helpers shared by the agent llm and mcp commands.
package modelconfig

import (
	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

// StringPtr returns a pointer to v.
func StringPtr(v string) *string {
	return &v
}

// OptionalString returns a pointer to s, or nil when s is empty.
func OptionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// BuildEnvVars maps the url/apikey env-var flags to request config; nil when neither is set.
func BuildEnvVars(urlEnv, apiKeyEnv string) *[]amsvc.EnvironmentVariableConfig {
	var evs []amsvc.EnvironmentVariableConfig
	if urlEnv != "" {
		evs = append(evs, amsvc.EnvironmentVariableConfig{Key: "url", Name: urlEnv})
	}
	if apiKeyEnv != "" {
		evs = append(evs, amsvc.EnvironmentVariableConfig{Key: "apikey", Name: apiKeyEnv})
	}
	if len(evs) == 0 {
		return nil
	}
	return &evs
}

// MergeExistingEnvMappings translates every env mapping of an existing config into request shape.
func MergeExistingEnvMappings(
	resp *amsvc.AgentModelConfigResponse,
	toRequest func(amsvc.EnvProviderConfigMappings) amsvc.EnvModelConfigRequest,
) map[string]amsvc.EnvModelConfigRequest {
	out := make(map[string]amsvc.EnvModelConfigRequest, len(resp.EnvMappings))
	for env, m := range resp.EnvMappings {
		out[env] = toRequest(m)
	}
	return out
}

// CompleteAgentArg completes the optional [agent] positional argument with the
// project's agents.
func CompleteAgentArg(f *cmdutil.Factory) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return cmdutil.CompleteAgents(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
}

// CompleteEnvFlag completes the --env flag with the resolved org's environment names.
func CompleteEnvFlag(f *cmdutil.Factory) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteEnvironments(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
}
