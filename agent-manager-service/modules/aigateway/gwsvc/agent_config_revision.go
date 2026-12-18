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

package gwsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// ErrAgentConfigChanged is Update's refusal when the configuration is not the one ExpectAgentConfigRevision gave.
var ErrAgentConfigChanged = fmt.Errorf("%w: the configuration changed since it was read; read it again and retry",
	httpx.ErrConflict)

type expectedAgentConfigRevisionKey struct{}

// ExpectAgentConfigRevision makes Update and UpdateMCP refuse with ErrAgentConfigChanged unless the stored
// configuration still has revision, the Revision of the response the caller built its update from. A caller that
// fills the fields it leaves out from an earlier read uses it, so a change saved in between, such as another target,
// is not undone. Without it the update takes the configuration as it finds it, as REST does.
func ExpectAgentConfigRevision(ctx context.Context, revision string) context.Context {
	return context.WithValue(ctx, expectedAgentConfigRevisionKey{}, revision)
}

func checkExpectedAgentConfigRevision(ctx context.Context, config *gwmodels.AgentConfiguration) error {
	want, ok := ctx.Value(expectedAgentConfigRevisionKey{}).(string)
	if !ok {
		return nil
	}
	if want == "" || agentConfigRevision(config) != want {
		return ErrAgentConfigChanged
	}
	return nil
}

// agentConfigRevision is a digest of what an update can change: the name, the description, and each environment's
// target, guardrails and proxy configuration (resilience and routing). The mapping rows keep no update time, so the
// digest is taken of their content.
func agentConfigRevision(config *gwmodels.AgentConfiguration) string {
	if config == nil {
		return ""
	}
	type llmEnv struct {
		Environment uuid.UUID
		Proxy       uuid.UUID
		Policies    gwmodels.LLMPolicies
		Provider    *uuid.UUID               `json:",omitempty"`
		ProxyConfig *gwmodels.LLMProxyConfig `json:",omitempty"`
	}
	type mcpEnv struct {
		Environment uuid.UUID
		Proxy       uuid.UUID
		Artifact    uuid.UUID
	}
	state := struct {
		Name        string
		Description string
		LLM         []llmEnv
		MCP         []mcpEnv
		MCPProxy    *uuid.UUID `json:",omitempty"`
	}{Name: config.Name, Description: config.Description}
	for _, m := range config.EnvMappings {
		e := llmEnv{Environment: m.EnvironmentUUID, Proxy: m.LLMProxyUUID, Policies: m.PolicyConfiguration}
		if m.LLMProxy != nil {
			provider := m.LLMProxy.ProviderUUID
			cfg := m.LLMProxy.Configuration
			e.Provider, e.ProxyConfig = &provider, &cfg
		}
		state.LLM = append(state.LLM, e)
	}
	sort.Slice(state.LLM, func(i, j int) bool {
		return state.LLM[i].Environment.String() < state.LLM[j].Environment.String()
	})
	for _, m := range config.EnvMCPMappings {
		state.MCP = append(state.MCP, mcpEnv{Environment: m.EnvironmentUUID, Proxy: m.MCPProxyUUID, Artifact: m.ArtifactUUID})
	}
	sort.Slice(state.MCP, func(i, j int) bool {
		return state.MCP[i].Environment.String() < state.MCP[j].Environment.String()
	})
	if config.MCPProxyRef != nil {
		ref := config.MCPProxyRef.MCPProxyUUID
		state.MCPProxy = &ref
	}
	b, err := json.Marshal(state)
	if err != nil {
		// Every field marshals; an error would mean a type changed. No revision matches it, so updates refuse.
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
