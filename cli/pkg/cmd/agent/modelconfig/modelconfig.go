// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"context"
	"fmt"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// ConfigPageSize is the largest page the agent configuration list endpoints
// return; MaxConfigItems bounds a walk so a server that ignores offset cannot
// keep a caller looping.
const (
	ConfigPageSize = 100
	MaxConfigItems = 10000
)

// ListAllAgentConfigs reads every page of an agent's configurations. The list
// endpoint pages its response, so one request returns the first page only and a
// caller that filters or searches the result would miss everything past it.
func ListAllAgentConfigs(ctx context.Context,
	fetch func(ctx context.Context, limit, offset int) ([]amsvc.AgentModelConfigListItem, error),
) ([]amsvc.AgentModelConfigListItem, error) {
	var all []amsvc.AgentModelConfigListItem
	for offset := 0; offset < MaxConfigItems; {
		page, err := fetch(ctx, ConfigPageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		// A short page is the last one: the endpoint honours limit up to
		// ConfigPageSize, so anything smaller ends the walk.
		if len(page) < ConfigPageSize {
			return all, nil
		}
		offset += len(page)
	}
	// The walk stopped at its bound with a full page in hand, so there may be more.
	// Returning what was read would present a partial list as the whole one.
	return nil, fmt.Errorf("the configuration list did not end within %d entries; refusing to report a partial list as complete", MaxConfigItems)
}

// FindAgentConfig walks the pages of an agent's configurations and returns the first entry that
// matches. It stops at the page the match is on, so a later page that fails cannot lose an
// answer the walk already has.
func FindAgentConfig(ctx context.Context,
	fetch func(ctx context.Context, limit, offset int) ([]amsvc.AgentModelConfigListItem, error),
	match func(amsvc.AgentModelConfigListItem) bool,
) (amsvc.AgentModelConfigListItem, bool, error) {
	for offset := 0; offset < MaxConfigItems; {
		page, err := fetch(ctx, ConfigPageSize, offset)
		if err != nil {
			return amsvc.AgentModelConfigListItem{}, false, err
		}
		for _, item := range page {
			if match(item) {
				return item, true, nil
			}
		}
		if len(page) < ConfigPageSize {
			return amsvc.AgentModelConfigListItem{}, false, nil
		}
		offset += len(page)
	}
	return amsvc.AgentModelConfigListItem{}, false, nil
}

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
