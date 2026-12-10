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

package gwsvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

var (
	testOpenAIProvider = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	testAzureProvider  = uuid.MustParse("22222222-2222-2222-2222-222222222222")
	testFoundry        = uuid.MustParse("33333333-3333-3333-3333-333333333333")
)

func modelTestRepo(nameTaken bool) *gwrepomocks.ModelRepositoryMock {
	providers := map[uuid.UUID]gwmodels.ModelProviderRef{
		testOpenAIProvider: {UUID: testOpenAIProvider, Handle: "openai-prod", Template: "openai", Exposure: "route"},
		testAzureProvider:  {UUID: testAzureProvider, Handle: "azure-eu", Template: "azure-openai", Exposure: "none"},
		testFoundry:        {UUID: testFoundry, Handle: "foundry", Template: "azureai-foundry", Exposure: "none"},
	}
	return &gwrepomocks.ModelRepositoryMock{
		ModelNameTakenFunc: func(context.Context, string, string, uuid.UUID) (bool, error) { return nameTaken, nil },
		// Providers resolve by UUID or by handle, as the repository does.
		ArtifactIDFunc: func(_ context.Context, _, _ string, ref string) (uuid.UUID, error) {
			if id, err := uuid.Parse(ref); err == nil {
				return id, nil
			}
			for id, p := range providers {
				if p.Handle == ref {
					return id, nil
				}
			}
			return uuid.Nil, gorm.ErrRecordNotFound
		},
		ProvidersFunc: func(_ context.Context, _ string, ids []uuid.UUID) (map[uuid.UUID]gwmodels.ModelProviderRef, error) {
			out := map[uuid.UUID]gwmodels.ModelProviderRef{}
			for _, id := range ids {
				if p, ok := providers[id]; ok {
					out[id] = p
				}
			}
			return out, nil
		},
		GetEndpointByHandleFunc: func(context.Context, string, string) (*gwmodels.ModelEndpoint, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
}

func validModelInput() *ModelInput {
	return &ModelInput{
		Handle: "chat-standard", Name: "Chat Standard", Version: "v1.0", ModelName: "chat-standard",
		Targets: []ModelTargetInput{
			{ProviderID: testOpenAIProvider.String(), Name: "gpt-4o-mini", Alias: "primary"},
			{ProviderID: testAzureProvider.String(), Name: "prod-gpt4o-mini", Alias: "azure"},
		},
		Routing: &gwmodels.ModelRouting{
			Policy: gwmodels.ModelRoutingPolicy{Name: "model-weighted-round-robin", Version: "v1"},
			Params: map[string]interface{}{"models": []interface{}{
				map[string]interface{}{"model": "primary", "weight": 3},
				map[string]interface{}{"model": "azure", "weight": 1},
			}},
		},
	}
}

func TestValidateModel(t *testing.T) {
	tests := []struct {
		name    string
		taken   bool
		mutate  func(in *ModelInput)
		wantErr error
		wantMsg string
	}{
		{name: "valid two-target model on the default endpoint", mutate: func(*ModelInput) {}},
		{name: "modelName already used in the org", taken: true, mutate: func(*ModelInput) {}, wantErr: gwerr.ErrModelNameInUse},
		{
			name: "two targets need routing", mutate: func(in *ModelInput) { in.Routing = nil },
			wantErr: httpx.ErrInvalidInput, wantMsg: "routing is required",
		},
		{
			name: "unknown router", mutate: func(in *ModelInput) { in.Routing.Policy.Name = "semantic-router" },
			wantErr: httpx.ErrInvalidInput, wantMsg: "not a supported model router",
		},
		{
			// The gateway ships llm-header-router at v0 only; a Model naming it would fail its deploy.
			name: "router the gateway ships only at v0", mutate: func(in *ModelInput) { in.Routing.Policy.Name = "llm-header-router" },
			wantErr: httpx.ErrInvalidInput, wantMsg: "not a supported model router",
		},
		{
			name: "router at a version the gateway doesn't ship", mutate: func(in *ModelInput) { in.Routing.Policy.Version = "v2" },
			wantErr: httpx.ErrInvalidInput, wantMsg: "routing.policy.version must be v1",
		},
		{name: "routing names no target", mutate: func(in *ModelInput) {
			in.Routing.Params = map[string]interface{}{"models": []interface{}{map[string]interface{}{"model": "nope"}}}
		}, wantErr: httpx.ErrInvalidInput, wantMsg: `"nope"`},
		{
			name: "unknown provider", mutate: func(in *ModelInput) { in.Targets[0].ProviderID = uuid.NewString() },
			wantErr: httpx.ErrInvalidInput, wantMsg: "not found",
		},
		{name: "same routing name twice", mutate: func(in *ModelInput) {
			in.Targets[1].Alias = "primary"
		}, wantErr: httpx.ErrInvalidInput, wantMsg: "give one of them an alias"},
		{name: "default endpoint has no transformer for azureai-foundry", mutate: func(in *ModelInput) {
			in.Targets = []ModelTargetInput{{ProviderID: testFoundry.String(), Name: "gpt"}}
			in.Routing = nil
		}, wantErr: httpx.ErrInvalidInput, wantMsg: "no transformer"},
		{
			name: "unknown endpoint", mutate: func(in *ModelInput) { in.Endpoints = []string{"partners"} },
			wantErr: httpx.ErrInvalidInput, wantMsg: `"partners" not found`,
		},
		{
			name: "bad version", mutate: func(in *ModelInput) { in.Version = "1.0" },
			wantErr: httpx.ErrInvalidInput, wantMsg: "version",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &ModelService{repo: modelTestRepo(tt.taken)}
			in := validModelInput()
			tt.mutate(in)
			targets, _, err := s.validateModel(context.Background(), "org", in, uuid.Nil)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(targets) != 2 || in.Endpoints[0] != gwmodels.DefaultModelEndpointHandle {
					t.Fatalf("targets %v, endpoints %v", targets, in.Endpoints)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error %v, want %v", err, tt.wantErr)
			}
			if tt.wantMsg != "" && !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("error %q does not mention %q", err, tt.wantMsg)
			}
		})
	}
}

func TestRenderModelNamesProvidersByHandle(t *testing.T) {
	alias := "primary"
	m := &gwmodels.Model{
		ModelName:     "chat-standard",
		Configuration: gwmodels.ModelConfig{Name: "Chat Standard", Handle: "chat-standard", Version: "v1.0"},
		Targets: []gwmodels.ModelTarget{
			{Position: 0, ProviderID: testOpenAIProvider, UpstreamName: "gpt-4o-mini", Alias: &alias},
			{Position: 1, ProviderID: testAzureProvider, UpstreamName: "prod-gpt4o-mini"},
		},
	}
	providers := map[uuid.UUID]gwmodels.ModelProviderRef{
		testOpenAIProvider: {Handle: "openai-prod"}, testAzureProvider: {Handle: "azure-eu"},
	}
	out, err := renderModel(m, providers, map[int]*ModelTargetAuth{0: {Type: "api-key", Header: "X-API-Key", SecretRef: "models/x/targets/0"}})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct{ Name string }
		Spec       struct {
			ModelName string   `yaml:"modelName"`
			Endpoints []string `yaml:"endpoints"`
			Targets   []struct {
				Name, Provider, Alias string
				Auth                  *ModelTargetAuth
			}
		}
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.APIVersion != "gateway.api-platform.wso2.com/v1" || doc.Kind != "Model" || doc.Metadata.Name != "chat-standard" {
		t.Fatalf("header %+v", doc)
	}
	if len(doc.Spec.Endpoints) != 1 || doc.Spec.Endpoints[0] != "openai" {
		t.Fatalf("endpoints %v, want [openai]", doc.Spec.Endpoints)
	}
	if doc.Spec.Targets[0].Provider != "openai-prod" || doc.Spec.Targets[0].Alias != "primary" || doc.Spec.Targets[0].Auth == nil {
		t.Fatalf("target 0 %+v", doc.Spec.Targets[0])
	}
	if doc.Spec.Targets[1].Provider != "azure-eu" || doc.Spec.Targets[1].Auth != nil {
		t.Fatalf("target 1 %+v", doc.Spec.Targets[1])
	}
}

func TestRenderModelEndpointPolicyListIsExplicit(t *testing.T) {
	for _, secured := range []bool{true, false} {
		e := &gwmodels.ModelEndpoint{Configuration: gwmodels.ModelEndpointConfig{
			Name: "Partners", Handle: "partners", Version: "v1.0", Context: "/partners/v1", InboundFormat: "openai",
			Security: gwmodels.ModelEndpointSecurity{Enabled: secured}, Transformers: DefaultModelEndpointTransformers(),
		}}
		out, err := renderModelEndpoint(e, nil)
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		if !strings.Contains(text, "policies:") {
			t.Fatalf("policies must always be rendered:\n%s", text)
		}
		if secured != strings.Contains(text, "api-key-auth") {
			t.Fatalf("secured=%v, rendered:\n%s", secured, text)
		}
		if !strings.Contains(text, "/v1/messages") {
			t.Fatalf("seed transformer paths missing:\n%s", text)
		}
	}
}

func TestEndpointServesNeedsATransformerPerForeignTemplate(t *testing.T) {
	providers := map[uuid.UUID]gwmodels.ModelProviderRef{
		testOpenAIProvider: {UUID: testOpenAIProvider, Handle: "openai-prod", Template: "openai"},
		testAzureProvider:  {UUID: testAzureProvider, Handle: "azure-eu", Template: "azure-openai"},
	}
	targets := []gwmodels.ModelTarget{{ProviderID: testOpenAIProvider}, {ProviderID: testAzureProvider}}
	bare := gwmodels.ModelEndpointConfig{Handle: "partners", InboundFormat: "openai"}
	if err := endpointServes(bare, targets, providers); err == nil || !strings.Contains(err.Error(), "azure-eu") {
		t.Fatalf("want a missing-transformer error for azure-eu, got %v", err)
	}
	seeded := bare
	seeded.Transformers = DefaultModelEndpointTransformers()
	if err := endpointServes(seeded, targets, providers); err != nil {
		t.Fatalf("seeded endpoint should serve both: %v", err)
	}
}

func TestReservedModelContext(t *testing.T) {
	for c, want := range map[string]bool{"/openai/v1": true, "/openai/v1/": true, "/openai": false, "/partners/v1": false} {
		if got := IsReservedModelContext(c); got != want {
			t.Errorf("IsReservedModelContext(%q) = %v, want %v", c, got, want)
		}
	}
}

func TestRefuseBoundRemoval(t *testing.T) {
	model, kept, dropped := uuid.New(), uuid.New(), uuid.New()
	s := &ModelDeploymentService{}
	s.SetBindingCheck(func(_ context.Context, _ string, _ uuid.UUID, gatewayID string) ([]gwerr.BoundAgentUse, error) {
		if gatewayID == dropped.String() {
			return []gwerr.BoundAgentUse{{AgentName: "support-agent", ProjectName: "care", ConfigurationName: "support-llm"}}, nil
		}
		return nil, nil
	})
	ctx := context.Background()
	current := []string{kept.String(), dropped.String()}

	if err := s.refuseBoundRemoval(ctx, "org", model, current, []*gwmodels.Gateway{{UUID: kept}, {UUID: dropped}}); err != nil {
		t.Fatalf("keeping both gateways: %v", err)
	}
	err := s.refuseBoundRemoval(ctx, "org", model, current, []*gwmodels.Gateway{{UUID: kept}})
	var bound *gwerr.BoundAgentsError
	if !errors.As(err, &bound) || !errors.Is(err, gwerr.ErrModelInUse) || !bound.NoForce || len(bound.Uses) != 1 ||
		bound.Uses[0].ProjectName != "care" || !strings.Contains(err.Error(), "support-agent/support-llm") ||
		strings.Contains(err.Error(), "force=true") {
		t.Fatalf("dropping the bound gateway: got %v, want MODEL_IN_USE listing the agent, not forceable", err)
	}
	if err := s.refuseBoundRemoval(ctx, "org", model, current, nil); !errors.Is(err, gwerr.ErrModelInUse) {
		t.Fatalf("undeploying everywhere: got %v, want ErrModelInUse", err)
	}
	if err := (&ModelDeploymentService{}).refuseBoundRemoval(ctx, "org", model, current, nil); err != nil {
		t.Fatalf("without a binding check: %v", err)
	}
}

// boundModelService is a ModelService whose org binds two agents to the Model m1: one through openai, one through
// partners.
func boundModelService(m1 uuid.UUID) *ModelService {
	repo := modelTestRepo(false)
	repo.GetModelFunc = func(_ context.Context, _ string, id uuid.UUID) (*gwmodels.Model, error) {
		return &gwmodels.Model{UUID: id, Configuration: gwmodels.ModelConfig{Handle: "chat-standard"}}, nil
	}
	s := &ModelService{repo: repo}
	s.SetBindingLookup(func(context.Context, string) ([]ModelBindingUse, error) {
		return []ModelBindingUse{
			{ModelID: m1, Model: "chat-standard", Endpoint: "openai", AgentID: "support-agent", Project: "care", Config: "llm"},
			{ModelID: m1, Model: "chat-standard", Endpoint: "partners", AgentID: "billing-agent", Project: "billing", Config: "llm"},
			{ModelID: uuid.New(), Model: "other", Endpoint: "partners", AgentID: "other-agent", Project: "care", Config: "llm"},
		}, nil
	})
	return s
}

func TestModelChangeBreaksBoundAgents(t *testing.T) {
	m1 := uuid.New()
	s := boundModelService(m1)
	existing := &gwmodels.Model{UUID: m1, ModelName: "chat-standard"}
	ctx := context.Background()

	// Unchanged name and endpoints: nothing breaks.
	if got, err := s.modelChangeBreaks(ctx, "org", existing, &ModelInput{ModelName: "chat-standard", Endpoints: []string{"openai", "partners"}}); err != nil || len(got) != 0 {
		t.Fatalf("an unbreaking update: got %v, %v", got, err)
	}
	// Dropping partners breaks the agent bound through it, and only that one.
	_, err := s.modelChangeBreaks(ctx, "org", existing, &ModelInput{ModelName: "chat-standard", Endpoints: []string{"openai"}})
	var bound *gwerr.BoundAgentsError
	if !errors.As(err, &bound) || !errors.Is(err, gwerr.ErrModelInUse) || len(bound.Uses) != 1 || bound.Uses[0].AgentName != "billing-agent" {
		t.Fatalf("dropping a bound endpoint: got %v", err)
	}
	// A new modelName breaks every agent bound to the Model.
	_, err = s.modelChangeBreaks(ctx, "org", existing, &ModelInput{ModelName: "chat-v2", Endpoints: []string{"openai", "partners"}})
	if !errors.As(err, &bound) || len(bound.Uses) != 2 || !strings.Contains(err.Error(), "force=true") {
		t.Fatalf("renaming a bound Model: got %v", err)
	}
	// Forced, the change goes through and names what it broke.
	got, err := s.modelChangeBreaks(ctx, "org", existing, &ModelInput{ModelName: "chat-v2", Endpoints: []string{"openai"}, Force: true})
	if err != nil || len(got) != 2 || got[0].Model != "chat-standard" || got[0].ProjectName != "care" {
		t.Fatalf("a forced rename: got %v, %v", got, err)
	}
}

func TestEndpointChangeBreaksBoundAgents(t *testing.T) {
	s := boundModelService(uuid.New())
	ctx := context.Background()
	prev := gwmodels.ModelEndpointConfig{Handle: "partners", Context: "/partners/v1", InboundFormat: "openai", Security: gwmodels.ModelEndpointSecurity{Enabled: true}}

	same := prev
	same.Policies = []gwmodels.GatewayPolicy{{Name: "token-based-ratelimit", Version: "v1"}}
	if got, err := s.endpointChangeBreaks(ctx, "org", prev, same, false); err != nil || got != nil {
		t.Fatalf("a policy change breaks no agent: got %v, %v", got, err)
	}
	for name, mutate := range map[string]func(*gwmodels.ModelEndpointConfig){
		"context": func(c *gwmodels.ModelEndpointConfig) { c.Context = "/partners/v2" },
		"format":  func(c *gwmodels.ModelEndpointConfig) { c.InboundFormat = "anthropic" },
		"keys":    func(c *gwmodels.ModelEndpointConfig) { c.Security.Enabled = false },
	} {
		next := prev
		mutate(&next)
		_, err := s.endpointChangeBreaks(ctx, "org", prev, next, false)
		var bound *gwerr.BoundAgentsError
		// Both agents bound through partners are named, whichever Model they call.
		if !errors.As(err, &bound) || !errors.Is(err, gwerr.ErrModelEndpointInUse) || len(bound.Uses) != 2 {
			t.Fatalf("%s change: got %v", name, err)
		}
		if got, err := s.endpointChangeBreaks(ctx, "org", prev, next, true); err != nil || len(got) != 2 {
			t.Fatalf("%s change, forced: got %v, %v", name, got, err)
		}
	}
}

func TestEndpointUpdateReplacesTheWholeSpec(t *testing.T) {
	// An update that omits security and transformers gets the create defaults, not the stored values.
	c := endpointConfig(&ModelEndpointInput{Handle: "partners", Name: "Partners", Version: "v1.0", Context: "/partners/v1", InboundFormat: "openai"})
	if !c.Security.Enabled || len(c.Transformers) == 0 {
		t.Fatalf("omitted fields must take their defaults: %+v", c)
	}
	off := false
	c = endpointConfig(&ModelEndpointInput{Handle: "a", Context: "/a", InboundFormat: "anthropic", SecurityEnabled: &off})
	if c.Security.Enabled || len(c.Transformers) != 0 {
		t.Fatalf("a non-OpenAI endpoint gets no default transformers, and security follows the request: %+v", c)
	}
}

// endpointKeyService serves the stored endpoints given, by handle and UUID, with the keys given.
func endpointKeyService(keys *gwrepomocks.APIKeyRepositoryMock, endpoints ...*gwmodels.ModelEndpoint) *ModelEndpointAPIKeyService {
	repo := &gwrepomocks.ModelRepositoryMock{
		GetEndpointByHandleFunc: func(_ context.Context, _ string, handle string) (*gwmodels.ModelEndpoint, error) {
			for _, e := range endpoints {
				if e.Configuration.Handle == handle {
					return e, nil
				}
			}
			return nil, gorm.ErrRecordNotFound
		},
		GetEndpointFunc: func(_ context.Context, _ string, id uuid.UUID) (*gwmodels.ModelEndpoint, error) {
			for _, e := range endpoints {
				if e.UUID == id {
					return e, nil
				}
			}
			return nil, gorm.ErrRecordNotFound
		},
	}
	return &ModelEndpointAPIKeyService{repo: repo, apiKeyRepo: keys}
}

func storedEndpoint(handle string, checksKeys bool) *gwmodels.ModelEndpoint {
	return &gwmodels.ModelEndpoint{UUID: uuid.New(), Configuration: gwmodels.ModelEndpointConfig{
		Handle: handle, Security: gwmodels.ModelEndpointSecurity{Enabled: checksKeys},
	}}
}

func TestEndpointKeyRoutesRefuseAgentManagedKeys(t *testing.T) {
	keys := &gwrepomocks.APIKeyRepositoryMock{
		GetByArtifactAndNameFunc: func(_ string, name string) (*gwmodels.StoredAPIKey, error) {
			switch name {
			case "agent-support-agent-llm-default":
				return &gwmodels.StoredAPIKey{Name: name, Purpose: gwmodels.APIKeyPurposeConsoleManaged}, nil
			case "billing-service":
				return &gwmodels.StoredAPIKey{Name: name, Purpose: gwmodels.APIKeyPurposeUserManaged}, nil
			}
			return nil, gorm.ErrRecordNotFound
		},
	}
	e := storedEndpoint("openai", true)
	s := endpointKeyService(keys, e)
	if err := s.refuseAgentManaged(e, "agent-support-agent-llm-default"); !errors.Is(err, gwerr.ErrModelKeyAgentManaged) {
		t.Fatalf("an agent's key: got %v", err)
	}
	for _, name := range []string{"billing-service", "new-key", ""} {
		if err := s.refuseAgentManaged(e, name); err != nil {
			t.Fatalf("%q is not agent-managed: got %v", name, err)
		}
	}
	// A create can't take over an agent key's name either, by handle or by UUID.
	for _, ref := range []string{"openai", e.UUID.String()} {
		if _, err := s.CreateUserAPIKey(context.Background(), "org", ref, &gwmodels.CreateAPIKeyRequest{Name: "agent-support-agent-llm-default"}); !errors.Is(err, gwerr.ErrModelKeyAgentManaged) {
			t.Fatalf("a create with an agent key's name on %s: got %v", ref, err)
		}
	}
}

func TestEndpointKeysNeedAnEndpointThatChecksThem(t *testing.T) {
	keys := &gwrepomocks.APIKeyRepositoryMock{
		GetByArtifactAndNameFunc: func(string, string) (*gwmodels.StoredAPIKey, error) { return nil, gorm.ErrRecordNotFound },
	}
	s := endpointKeyService(keys, storedEndpoint("sandbox", false))
	if _, err := s.CreateAPIKey(context.Background(), "org", "sandbox", &gwmodels.CreateAPIKeyRequest{Name: "k"}); !errors.Is(err, gwerr.ErrEndpointKeyUncheckable) {
		t.Fatalf("a key on an endpoint without security: got %v", err)
	}
	// The default endpoint has no keys until a gateway provisions it and pushes it to AMP.
	_, err := s.ListAPIKeys(context.Background(), "org", gwmodels.DefaultModelEndpointHandle)
	if !errors.Is(err, gwerr.ErrModelEndpointNotFound) || !strings.Contains(err.Error(), "provisioned") {
		t.Fatalf("an unprovisioned default endpoint: got %v", err)
	}
}

func TestListModelConsumers(t *testing.T) {
	m1 := uuid.New()
	s := boundModelService(m1)
	s.bindings = func(context.Context, string) ([]ModelBindingUse, error) {
		return []ModelBindingUse{
			{ModelID: m1, Endpoint: "openai", AgentID: "support-agent", Project: "care", Config: "llm", KeyName: "agent-support-agent-llm-default"},
			// The same configuration in a second environment is one consumer.
			{ModelID: m1, Endpoint: "openai", AgentID: "support-agent", Project: "care", Config: "llm", KeyName: "agent-support-agent-llm-staging"},
			{ModelID: m1, Endpoint: "partners", AgentID: "billing-agent", Project: "billing", Config: "llm"},
			{ModelID: uuid.New(), Endpoint: "openai", AgentID: "other-agent", Project: "care", Config: "llm"},
		}, nil
	}
	got, err := s.ListModelConsumers(context.Background(), "org", m1)
	if err != nil || len(got) != 2 {
		t.Fatalf("want the two configurations bound to the Model, got %+v, %v", got, err)
	}
	if got[0].AgentName != "support-agent" || got[0].ProjectName != "care" || got[0].APIKeyName == "" || got[1].Endpoint != "partners" {
		t.Fatalf("consumers: %+v", got)
	}
	none := &ModelService{repo: modelTestRepo(false)}
	none.repo.(*gwrepomocks.ModelRepositoryMock).GetModelFunc = func(context.Context, string, uuid.UUID) (*gwmodels.Model, error) {
		return &gwmodels.Model{}, nil
	}
	if got, err := none.ListModelConsumers(context.Background(), "org", m1); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no binding lookup: want an empty list, got %+v, %v", got, err)
	}
}

func TestEndpointContextLength(t *testing.T) {
	s := &ModelService{repo: modelTestRepo(false)}
	in := func(ctx string) *ModelEndpointInput {
		return &ModelEndpointInput{Handle: "partners", Name: "Partners", Version: "v1.0", Context: ctx}
	}
	// The gateway accepts at most 200 characters; a longer context would pass here and fail the deploy.
	if err := s.validateEndpoint(context.Background(), "org", in("/"+strings.Repeat("a", 199))); err != nil {
		t.Fatalf("a 200-character context: got %v", err)
	}
	if err := s.validateEndpoint(context.Background(), "org", in("/"+strings.Repeat("a", 200))); !errors.Is(err, httpx.ErrInvalidInput) || !strings.Contains(err.Error(), "at most 200") {
		t.Fatalf("a 201-character context: got %v", err)
	}
}

func TestRenderNoneTransformerHasNoUpstreamPaths(t *testing.T) {
	none, openai, ver := "none", "openai", "v1"
	conv := "openai-to-anthropic-transformer"
	anthropic := "anthropic"
	e := &gwmodels.ModelEndpoint{Configuration: gwmodels.ModelEndpointConfig{
		Name: "Partners", Handle: "partners", Version: "v1.0", Context: "/partners/v1", InboundFormat: "openai",
		Security: gwmodels.ModelEndpointSecurity{Enabled: true},
		Transformers: []gwmodels.ModelEndpointTransformer{
			{Template: &openai, Type: none},
			{Template: &anthropic, Type: conv, Version: &ver},
		},
	}}
	out, err := renderModelEndpoint(e, nil)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Spec struct {
			Transformers []struct {
				Type          string   `yaml:"type"`
				UpstreamPaths []string `yaml:"upstreamPaths"`
			} `yaml:"transformers"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Spec.Transformers; len(got) != 2 || len(got[0].UpstreamPaths) != 0 || len(got[1].UpstreamPaths) == 0 {
		t.Fatalf("a 'none' entry must carry no upstreamPaths, a converter keeps them: %+v", got)
	}
}

// An endpoint change that would stop it serving a Model is MODEL_ENDPOINT_UNSERVABLE, listing each Model with why;
// it is not the forceable "affects agents" refusal.
func TestEndpointChangeThatStopsServingAModel(t *testing.T) {
	repo := modelTestRepo(false)
	repo.ListModelsFunc = func(context.Context, string, gwmodels.ModelListFilter, int, int) ([]*gwmodels.Model, int64, error) {
		return []*gwmodels.Model{{
			Configuration: gwmodels.ModelConfig{Handle: "chat-standard"},
			Targets:       []gwmodels.ModelTarget{{ProviderID: testAzureProvider, UpstreamName: "gpt-4o-mini"}},
		}}, 1, nil
	}
	s := &ModelService{repo: repo}
	// No transformer for the Azure template: the endpoint could not serve chat-standard any more.
	next := gwmodels.ModelEndpointConfig{Handle: "partners", Context: "/partners/v1", InboundFormat: "openai"}
	err := s.checkEndpointStillServes(context.Background(), "org", next)
	var em *gwerr.EndpointModelsError
	if !errors.As(err, &em) || !errors.Is(err, gwerr.ErrModelEndpointUnservable) || errors.Is(err, gwerr.ErrModelEndpointInUse) {
		t.Fatalf("got %v, want MODEL_ENDPOINT_UNSERVABLE", err)
	}
	if len(em.Models) != 1 || em.Models[0].Model != "chat-standard" || em.Models[0].Reason == "" ||
		strings.HasPrefix(em.Models[0].Reason, httpx.ErrInvalidInput.Error()) {
		t.Fatalf("models: %+v", em.Models)
	}
}

// Deleting a Model agents are bound to is refused with them listed (agent, project, configuration), not forceable.
func TestDeleteBoundModelListsAgents(t *testing.T) {
	m1 := uuid.New()
	s := boundModelService(m1)
	err := s.DeleteModel(context.Background(), "org", m1)
	var bound *gwerr.BoundAgentsError
	if !errors.As(err, &bound) || !errors.Is(err, gwerr.ErrModelInUse) || !bound.NoForce || len(bound.Uses) != 2 {
		t.Fatalf("got %v, want MODEL_IN_USE listing both agents", err)
	}
	if bound.Uses[0].ProjectName == "" || bound.Uses[0].AgentName == "" || strings.Contains(err.Error(), "force=true") {
		t.Fatalf("uses %+v, message %q", bound.Uses, err.Error())
	}
}

func TestEndpointModelCount(t *testing.T) {
	repo := modelTestRepo(false)
	repo.ListModelsFunc = func(context.Context, string, gwmodels.ModelListFilter, int, int) ([]*gwmodels.Model, int64, error) {
		return []*gwmodels.Model{
			{Configuration: gwmodels.ModelConfig{Endpoints: []string{"openai", "partners"}}},
			{Configuration: gwmodels.ModelConfig{Endpoints: []string{"openai"}}},
		}, 2, nil
	}
	s := &ModelService{repo: repo}
	def := &ModelEndpointView{}
	partners := &ModelEndpointView{Endpoint: &gwmodels.ModelEndpoint{Configuration: gwmodels.ModelEndpointConfig{Handle: "partners"}}}
	unused := &ModelEndpointView{Endpoint: &gwmodels.ModelEndpoint{Configuration: gwmodels.ModelEndpointConfig{Handle: "edge"}}}
	if err := s.countModels(context.Background(), "org", []*ModelEndpointView{def, partners, unused}); err != nil {
		t.Fatal(err)
	}
	if def.ModelCount != 2 || partners.ModelCount != 1 || unused.ModelCount != 0 {
		t.Fatalf("counts: openai %d, partners %d, edge %d", def.ModelCount, partners.ModelCount, unused.ModelCount)
	}
}
