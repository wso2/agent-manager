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
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
)

// modelBindingConfigs is the configuration service for agent-create Model bindings: it knows the Model "opus"
// and records what it was asked to validate and create.
type modelBindingConfigs struct {
	*bindingConfigs
	validated []ModelBindingRef
	providers []string
	lastReq   gwmodels.CreateAgentModelConfigRequest
}

func (m *modelBindingConfigs) ValidateModelBindings(_ context.Context, _ string, refs []ModelBindingRef) error {
	m.validated = append(m.validated, refs...)
	for _, r := range refs {
		if r.Model != "opus" {
			return gwerr.ErrModelNotFound
		}
	}
	return nil
}

func (m *modelBindingConfigs) ValidateProvidersInCatalog(_ context.Context, _ string, handles []string) error {
	m.providers = append(m.providers, handles...)
	return nil
}

func (m *modelBindingConfigs) Create(ctx context.Context, ou, p, a string, req gwmodels.CreateAgentModelConfigRequest, by string) (*gwmodels.AgentModelConfigResponse, error) {
	m.lastReq = req
	return m.bindingConfigs.Create(ctx, ou, p, a, req, by)
}

func TestAgentCreateValidatesModelBindings(t *testing.T) {
	configs := &modelBindingConfigs{bindingConfigs: newBindingConfigs()}
	s := &AgentGatewayService{agentConfigurationService: configs, logger: discardLogger()}
	validate := func(items ...gwspec.ModelConfigRequest) error {
		req := modkit.HookRequest{
			Resource: modkit.ResourceAgent, Action: modkit.ActionUpdate, OrgID: "org",
			Object: map[string]any{"projectName": "p", "name": "a"},
		}
		return s.ValidateAgentExtension(context.Background(), nil, req, AgentExtension{ModelConfig: &items})
	}
	rejected := func(name string, err error, want string) {
		t.Helper()
		var me *modkit.Error
		if !errors.As(err, &me) || me.Status != http.StatusBadRequest || !strings.Contains(me.Message, want) {
			t.Fatalf("%s: got %v, want a 400 mentioning %q", name, err, want)
		}
	}
	str := gwspec.PtrString

	rejected("both", validate(gwspec.ModelConfigRequest{ProviderName: str("openai-prod"), ModelName: str("opus")}), "exactly one")
	rejected("neither", validate(gwspec.ModelConfigRequest{}), "exactly one")
	rejected("endpoint without a Model", validate(gwspec.ModelConfigRequest{ProviderName: str("openai-prod"), EndpointName: str("partners")}), "endpointName goes with modelName")
	rejected("per-agent configuration on a Model", validate(gwspec.ModelConfigRequest{
		ModelName:     str("opus"),
		Configuration: &gwspec.EnvProviderConfiguration{Resilience: &gwspec.Resilience{}},
	}), "applies to LLM provider bindings only")
	rejected("unknown Model", validate(gwspec.ModelConfigRequest{ModelName: str("nope")}), "model not found")

	configs.validated, configs.providers = nil, nil
	if err := validate(gwspec.ModelConfigRequest{ModelName: str("opus"), EndpointName: str("partners")},
		gwspec.ModelConfigRequest{ProviderName: str("openai-prod")}); err != nil {
		t.Fatalf("a Model and a provider binding: %v", err)
	}
	if len(configs.validated) != 1 || configs.validated[0] != (ModelBindingRef{Model: "opus", Endpoint: "partners"}) ||
		len(configs.providers) != 1 || configs.providers[0] != "openai-prod" {
		t.Fatalf("each kind is checked by its own check: models %+v, providers %v", configs.validated, configs.providers)
	}
}

func TestAgentCreateBindsAModel(t *testing.T) {
	configs := &modelBindingConfigs{bindingConfigs: newBindingConfigs()}
	s := &AgentGatewayService{agentConfigurationService: configs, logger: discardLogger()}
	_, err := s.createLLMConfig(context.Background(), "org", "p", "a", "default", "a-llm-config-1",
		gwspec.ModelConfigRequest{ModelName: gwspec.PtrString("opus"), EndpointName: gwspec.PtrString("partners")})
	if err != nil {
		t.Fatal(err)
	}
	got := configs.lastReq
	m := got.EnvMappings["default"]
	if got.Type != gwmodels.AgentConfigTypeModel || m.ModelID != "opus" || m.EndpointID != "partners" {
		t.Fatalf("want a Model configuration for opus on partners, got type %q mapping %+v", got.Type, m)
	}
	if llmBindingTarget(gwspec.ModelConfigRequest{ModelName: gwspec.PtrString("opus")}) == llmBindingTarget(gwspec.ModelConfigRequest{ProviderName: gwspec.PtrString("opus")}) {
		t.Fatal("a Model and a provider of the same name must be different bindings")
	}
}
