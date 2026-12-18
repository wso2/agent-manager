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
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// fakePolicyHubClient is a canned PolicyHubClient.
type fakePolicyHubClient struct {
	policies []HubPolicy
	ok       bool
}

func (f fakePolicyHubClient) Snapshot(_ context.Context) ([]HubPolicy, bool) {
	return f.policies, f.ok
}

// undeployedProviderFixture is a provider with no placements and one managed gateway
// reporting the given policies.
func undeployedProviderFixture(policies ...map[string]interface{}) *LLMProviderService {
	provider := &gwmodels.LLMProvider{UUID: uuid.New()}
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, _ string, _ string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) { return []string{}, nil },
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{catalogGateway("managed", policies...)}, nil
		},
	}
	return &LLMProviderService{providerRepo: providerRepo, gatewayRepo: gatewayRepo, deploymentRepo: deploymentRepo}
}

func TestListAvailableLLMPolicies_UndeployedProviderUsesOrgManagedScope(t *testing.T) {
	svc := undeployedProviderFixture(map[string]interface{}{"name": "word-count-guardrail", "version": "v1.0.0"})
	svc.policyHub = fakePolicyHubClient{ok: true, policies: []HubPolicy{
		{Name: "word-count-guardrail", Version: "v1.0.0", Categories: []string{"Guardrails"}},
		{Name: "pii-masking", Version: "v1.0.0", Categories: []string{"Guardrails"}},
	}}

	resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", uuid.New().String())

	require.NoError(t, err)
	assert.Equal(t, gwmodels.PolicyAvailabilityScopeOrgManaged, resp.AvailabilityScope)
	assert.True(t, resp.HubAvailable)
	require.Len(t, resp.List, 2)
	assert.Equal(t, int32(2), resp.Count)
	assert.Equal(t, "word-count-guardrail", resp.List[0].Name)
	assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled, resp.List[0].Status)
	assert.Equal(t, "pii-masking", resp.List[1].Name)
	assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, resp.List[1].Status)
}

func TestListAvailableLLMPolicies_HubUnavailable(t *testing.T) {
	svc := undeployedProviderFixture(map[string]interface{}{"name": "word-count-guardrail", "version": "v1.0.0"})
	svc.policyHub = fakePolicyHubClient{ok: false}

	resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", uuid.New().String())

	require.NoError(t, err)
	assert.False(t, resp.HubAvailable)
	require.Len(t, resp.List, 1)
	assert.Equal(t, "word-count-guardrail", resp.List[0].Name)
	assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled, resp.List[0].Status)
}

// -----------------------------------------------------------------------------
// ListAvailableLLMPolicies — surfaces full gateway-reported guardrail definitions
// for the console, replacing the external policy-hub catalog for LLM guardrails.
// -----------------------------------------------------------------------------

func TestLLMProviderService_ListAvailableLLMPolicies_NilGatewayRepoReturnsEmpty(t *testing.T) {
	svc := &LLMProviderService{}

	resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", "")

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, int32(0), resp.Count)
	assert.NotNil(t, resp.List)
	assert.Empty(t, resp.List)
}

func TestLLMProviderService_ListAvailableLLMPolicies_SurfacesFullDefinitions(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(map[string]interface{}{
					"name":        "word-count-guardrail",
					"version":     "v1.0.0",
					"displayName": "Word Count Guardrail",
					"description": "Validates word count.",
					"parameters": map[string]interface{}{
						"type": "object",
					},
				}),
			}, nil
		},
	}
	svc := &LLMProviderService{gatewayRepo: repo}

	resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", "")

	require.NoError(t, err)
	require.Equal(t, int32(1), resp.Count)
	require.Len(t, resp.List, 1)

	def := resp.List[0]
	assert.Equal(t, "word-count-guardrail", def.Name)
	assert.Equal(t, "v1.0.0", def.Version)
	assert.Equal(t, "Word Count Guardrail", def.DisplayName)
	assert.Equal(t, "Validates word count.", def.Description)
	require.NotNil(t, def.Parameters)
	assert.Equal(t, "object", def.Parameters["type"])
}

func TestLLMProviderService_ListAvailableLLMPolicies_IntersectsAcrossActiveGateways(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "shared-guardrail", "version": "v1"},
					map[string]interface{}{"name": "only-on-first-gateway", "version": "v1"},
				),
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "shared-guardrail", "version": "v1"},
				),
			}, nil
		},
	}
	svc := &LLMProviderService{gatewayRepo: repo}

	resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", "")

	require.NoError(t, err)
	// Only the shared policy is installed; the one on a single gateway is listed as a disabled row.
	var installed, notInstalled []string
	for _, item := range resp.List {
		if item.Status == gwmodels.PolicyCatalogStatusInstalled {
			installed = append(installed, item.Name)
		} else {
			notInstalled = append(notInstalled, item.Name)
		}
	}
	assert.Equal(t, []string{"shared-guardrail"}, installed)
	assert.Equal(t, []string{"only-on-first-gateway"}, notInstalled)
}

func TestLLMProviderService_ListAvailableLLMPolicies_ScopesToProviderDeployment(t *testing.T) {
	providerUUID := uuid.New()
	provider := &gwmodels.LLMProvider{UUID: providerUUID}
	deployed := gatewayWithLLMPolicyManifest(map[string]interface{}{"name": "deployed-policy", "version": "v1"})
	deployed.UUID, deployed.OUID = uuid.New(), "org-uuid"

	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, _ string, _ string) (*gwmodels.LLMProvider, error) {
			return provider, nil
		},
	}
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, orgUUID string, artifactUUID uuid.UUID) ([]string, error) {
			assert.Equal(t, providerUUID, artifactUUID)
			return []string{deployed.UUID.String()}, nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{deployed}, nil
		},
	}
	svc := &LLMProviderService{providerRepo: providerRepo, gatewayRepo: gatewayRepo, deploymentRepo: deploymentRepo}

	resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", providerUUID.String())

	require.NoError(t, err)
	require.Len(t, resp.List, 1)
	assert.Equal(t, "deployed-policy", resp.List[0].Name)
}

func TestLLMProviderService_ListAvailableLLMPolicies_UnknownProviderReturnsNotFound(t *testing.T) {
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, _ string, _ string) (*gwmodels.LLMProvider, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := &LLMProviderService{providerRepo: providerRepo}

	_, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", uuid.New().String())

	assert.ErrorIs(t, err, gwerr.ErrLLMProviderNotFound)
}

// -----------------------------------------------------------------------------
// UpdateAndSync — egress placement is validated before anything is deployed, with a sharp failure mode: the
// deploy/undeploy loops derive removals from the requested gateway set, so silently
// dropping a placement-invalid gateway (instead of hard-failing) would shrink that set
// and undeploy every currently-working gateway not re-named in the request. This test
// pins down that naming only a placement-invalid gateway B, while the provider is
// already deployed on gateway A, must fail the whole call and never touch A.
// -----------------------------------------------------------------------------

func TestLLMProviderService_UpdateAndSync_RejectsPlacementInvalidGatewayWithoutUndeployingExisting(t *testing.T) {
	gatewayA := uuid.New()
	gatewayB := newGateway(t, gwmodels.GatewayRoleIngress, true) // fails the role check
	providerUUID := uuid.New()

	outerProviderRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: uuid.MustParse(id)}, nil
		},
		SaveGatewayConfigFunc: func(context.Context, *gwmodels.LLMProvider) error {
			return nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			require.Equal(t, gatewayB.UUID.String(), id)
			return gatewayB, nil
		},
	}
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) {
			return []string{gatewayA.String()}, nil
		},
	}
	// If the undeploy (or deploy) path is reached at all, it resolves the provider again
	// through the deploymentService's own providerRepo — fatal here proves the hard-fail
	// short-circuits before that loop runs, i.e. gateway A is never touched.
	undeployPathReached := false
	deploymentProviderRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) {
			undeployPathReached = true
			return nil, errors.New("deploy/undeploy path should not be reached")
		},
	}
	deploymentSvc := &LLMProviderDeploymentService{
		deploymentRepo: deploymentRepo,
		providerRepo:   deploymentProviderRepo,
		gatewayRepo:    gatewayRepo,
	}
	svc := &LLMProviderService{providerRepo: outerProviderRepo, gatewayRepo: gatewayRepo}

	_, err := svc.UpdateAndSync(context.Background(), providerUUID.String(), "org",
		&gwmodels.LLMProvider{}, []string{gatewayB.UUID.String()}, deploymentSvc)

	require.Error(t, err)
	assert.True(t, errors.Is(err, httpx.ErrInvalidInput), "expected error to wrap httpx.ErrInvalidInput, got: %v", err)
	assert.False(t, undeployPathReached, "UpdateAndSync must not attempt to deploy/undeploy any gateway once placement validation hard-fails")
}

// A guardrail save re-sends the gateways the provider is already on. When every redeploy fails, the provider update is
// already saved, so the error says so through ErrAllGatewayDeploymentsFailed for callers to report it as saved.
func TestLLMProviderService_UpdateAndSync_AllRedeploysFailedAfterSave(t *testing.T) {
	gatewayA := uuid.New()
	providerUUID := uuid.New()

	updated := false
	outerProviderRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: uuid.MustParse(id)}, nil
		},
		SaveGatewayConfigFunc: func(context.Context, *gwmodels.LLMProvider) error {
			updated = true
			return nil
		},
	}
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) {
			return []string{gatewayA.String()}, nil
		},
	}
	deploymentSvc := &LLMProviderDeploymentService{
		deploymentRepo: deploymentRepo,
		gatewayRepo: &gwrepomocks.GatewayRepositoryMock{
			GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return nil, errors.New("gateway unreachable") },
		},
	}
	svc := &LLMProviderService{providerRepo: outerProviderRepo, gatewayRepo: &gwrepomocks.GatewayRepositoryMock{}}

	_, err := svc.UpdateAndSync(context.Background(), providerUUID.String(), "org",
		&gwmodels.LLMProvider{}, []string{gatewayA.String()}, deploymentSvc)

	require.ErrorIs(t, err, ErrAllGatewayDeploymentsFailed)
	assert.True(t, updated, "the provider is saved before the redeploys run")
}

func TestUniqueGatewayIDs(t *testing.T) {
	id := uuid.NewString()
	other := uuid.NewString()
	assert.Nil(t, uniqueGatewayIDs(nil), "an omitted list stays omitted")
	assert.Equal(t, []string{}, uniqueGatewayIDs([]string{}))
	assert.Equal(t, []string{id, other, "not-a-uuid"},
		uniqueGatewayIDs([]string{strings.ToUpper(id), other, id, "not-a-uuid", id, "not-a-uuid"}),
		"valid UUIDs are kept in canonical form and repeats dropped, in first-seen order")
}

// The gateways report auth, routing, transformer and MCP policies beside the
// guardrails; the list leaves them out, for the console and MCP tools alike.
func TestLLMProviderService_ListAvailableLLMPolicies_LeavesOutNonGuardrails(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "word-count-guardrail", "version": "v1"},
					map[string]interface{}{"name": "cors", "version": "v1"},
					map[string]interface{}{"name": "aws-authentication", "version": "v1"},
					map[string]interface{}{"name": "openai-to-gemini-transformer", "version": "v1"},
					map[string]interface{}{"name": "typesafe-jev-tool-filtering", "version": "v1"},
				),
			}, nil
		},
	}
	svc := &LLMProviderService{gatewayRepo: repo}

	resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", "")

	require.NoError(t, err)
	require.Len(t, resp.List, 1)
	assert.Equal(t, "word-count-guardrail", resp.List[0].Name)
	assert.Equal(t, int32(1), resp.Count)
}

func TestIsGuardrailPolicy(t *testing.T) {
	assert.True(t, IsGuardrailPolicy("word-count-guardrail"))
	assert.True(t, IsGuardrailPolicy("a-custom-policy"), "an unknown policy, such as a user-authored one, is a guardrail")
	assert.False(t, IsGuardrailPolicy("jwt-auth"))
	assert.False(t, IsGuardrailPolicy("model-round-robin"))
}

// The Model catalog is the guardrails plus the Model rate limits, even when the hub files a rate limit under another
// category; the guardrail catalog leaves the limits out.
func TestModelPolicyCatalog(t *testing.T) {
	installed := installedPolicies{ByName: map[string][]llmPolicyManifestItem{}}
	for _, name := range []string{"token-based-ratelimit", "basic-ratelimit", "llm-cost-based-ratelimit", "word-count-guardrail", "jwt-auth"} {
		installed.ByName[name] = []llmPolicyManifestItem{{Name: name, Version: "v1.0.0"}}
	}
	hub := []HubPolicy{
		{Name: "basic-ratelimit", Version: "v1.0.0", Categories: []string{"Traffic Control"}},
		{Name: "token-based-ratelimit", Version: "v1.0.0", Categories: []string{"Traffic Control"}},
		{Name: "word-count-guardrail", Version: "v1.0.0", Categories: []string{hubCategoryGuardrails}},
	}
	names := func(kind gwmodels.PolicyCatalogKind, hubOK bool) []string {
		var out []string
		for _, p := range keepCatalogKind(kind, buildPolicyCatalog(kind, installed, hub, hubOK)) {
			out = append(out, p.Name)
		}
		return out
	}
	for _, hubOK := range []bool{true, false} {
		assert.ElementsMatch(t, []string{"basic-ratelimit", "token-based-ratelimit", "word-count-guardrail"},
			names(gwmodels.PolicyCatalogKindModel, hubOK), "hub available: %v", hubOK)
		assert.Equal(t, []string{"word-count-guardrail"}, names(gwmodels.PolicyCatalogKindLLM, hubOK), "hub available: %v", hubOK)
	}
}

// The routing catalog is the policies the hub files under Routing plus the Model routers the gateways ship, each
// carrying the Routing category, so a picker can filter by it. Guardrails, rate limits and other non-routing policies,
// custom ones included, stay out of it; routers stay out of the guardrail and Model catalogs.
func TestRoutingPolicyCatalog(t *testing.T) {
	installed := installedPolicies{ByName: map[string][]llmPolicyManifestItem{}}
	for _, name := range []string{"model-round-robin", "model-weighted-round-robin", "model-failover", "word-count-guardrail", "basic-ratelimit"} {
		installed.ByName[name] = []llmPolicyManifestItem{{Name: name, Version: "v1.0.0"}}
	}
	hub := []HubPolicy{
		{Name: "model-weighted-round-robin", Version: "v1.0.0", Categories: []string{"AI"}},
		{Name: "model-failover", Version: "v1.0.0", Categories: []string{HubCategoryRouting}},
		{Name: "model-latency-router", Version: "v1.0.0", Categories: []string{HubCategoryRouting, "AI"}},
		{Name: "word-count-guardrail", Version: "v1.0.0", Categories: []string{hubCategoryGuardrails}},
	}
	catalog := func(kind gwmodels.PolicyCatalogKind, hubOK bool) map[string]gwmodels.PolicyCatalogItem {
		out := map[string]gwmodels.PolicyCatalogItem{}
		for _, p := range keepCatalogKind(kind, buildPolicyCatalog(kind, installed, hub, hubOK)) {
			out[p.Name] = p
		}
		return out
	}

	routing := catalog(gwmodels.PolicyCatalogKindRouting, true)
	assert.ElementsMatch(t, []string{"model-round-robin", "model-weighted-round-robin", "model-failover", "model-latency-router"},
		slices.Collect(maps.Keys(routing)))
	for name, p := range routing {
		assert.Contains(t, p.Categories, HubCategoryRouting, "%s carries the Routing category", name)
	}
	assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, routing["model-latency-router"].Status, "a hub router no gateway has")

	// A Model may only name a Model router at v1, so a gateway's other versions of one stay out.
	installed.ByName["model-round-robin"] = append(installed.ByName["model-round-robin"],
		llmPolicyManifestItem{Name: "model-round-robin", Version: "v0.1.0"})
	var rr []string
	for _, p := range keepCatalogKind(gwmodels.PolicyCatalogKindRouting,
		buildPolicyCatalog(gwmodels.PolicyCatalogKindRouting, installed, hub, true)) {
		if p.Name == "model-round-robin" {
			rr = append(rr, normalizePolicyVersionToMajor(p.Version))
		}
	}
	assert.Equal(t, []string{"v1"}, rr)

	// Without the hub nothing says what routes, except the Model routers the gateways ship.
	assert.ElementsMatch(t, []string{"model-round-robin", "model-weighted-round-robin"},
		slices.Collect(maps.Keys(catalog(gwmodels.PolicyCatalogKindRouting, false))))

	for _, hubOK := range []bool{true, false} {
		for _, kind := range []gwmodels.PolicyCatalogKind{gwmodels.PolicyCatalogKindLLM, gwmodels.PolicyCatalogKindModel} {
			for name := range catalog(kind, hubOK) {
				assert.False(t, modelRoutingPolicies[name], "%s lists the router %s (hub available: %v)", kind, name, hubOK)
			}
		}
	}
}

// ListAvailableLLMPolicies with a provider: the catalog a provider's guardrails
// are checked against, chosen by placement, not by whether the provider's list
// is empty.
func TestLLMProviderService_ListAvailableLLMPolicies_ByPlacement(t *testing.T) {
	providerUUID := uuid.New()
	providerGateway := gatewayWithLLMPolicyManifest(map[string]interface{}{"name": "cors", "version": "v1"})
	providerGateway.UUID, providerGateway.OUID = uuid.New(), "org-uuid"
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, _ string, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: providerUUID}, nil
		},
	}
	orgGateways := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{gatewayWithLLMPolicyManifest(map[string]interface{}{"name": "word-count", "version": "v1"})}, nil
		},
		// The provider's own gateway reports only a policy that is not a guardrail.
		GetByOrganizationIDFunc: func(_ context.Context, _ string) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{providerGateway}, nil
		},
	}
	placedOn := func(gateways ...string) *gwrepomocks.DeploymentRepositoryMock {
		return &gwrepomocks.DeploymentRepositoryMock{
			PlacedGatewaysFunc: func(_ context.Context, _ string, artifactUUID uuid.UUID) ([]string, error) {
				assert.Equal(t, providerUUID, artifactUUID)
				return gateways, nil
			},
		}
	}

	t.Run("placed on no gateway: the org's catalog", func(t *testing.T) {
		svc := &LLMProviderService{providerRepo: providerRepo, gatewayRepo: orgGateways, deploymentRepo: placedOn()}
		resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", providerUUID.String())
		require.NoError(t, err)
		assert.Equal(t, gwmodels.PolicyAvailabilityScopeOrgManaged, resp.AvailabilityScope)
		require.Len(t, resp.List, 1)
		assert.Equal(t, "word-count", resp.List[0].Name)
	})

	t.Run("placed on gateways reporting no guardrails: empty, not the org's", func(t *testing.T) {
		svc := &LLMProviderService{providerRepo: providerRepo, gatewayRepo: orgGateways, deploymentRepo: placedOn(providerGateway.UUID.String())}
		resp, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", providerUUID.String())
		require.NoError(t, err)
		assert.Equal(t, gwmodels.PolicyAvailabilityScopeDeployed, resp.AvailabilityScope)
		assert.True(t, resp.AvailabilityKnown)
		assert.Empty(t, resp.List, "cors is left out and the org's word-count is not borrowed")
	})

	t.Run("placement lookup fails", func(t *testing.T) {
		deployments := &gwrepomocks.DeploymentRepositoryMock{
			PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) {
				return nil, errors.New("db down")
			},
		}
		svc := &LLMProviderService{providerRepo: providerRepo, gatewayRepo: orgGateways, deploymentRepo: deployments}
		_, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", providerUUID.String())
		require.Error(t, err)
	})

	t.Run("unknown provider", func(t *testing.T) {
		missing := &gwrepomocks.LLMProviderRepositoryMock{
			GetByUUIDFunc: func(_ context.Context, _ string, _ string) (*gwmodels.LLMProvider, error) {
				return nil, gorm.ErrRecordNotFound
			},
		}
		svc := &LLMProviderService{providerRepo: missing, gatewayRepo: orgGateways, deploymentRepo: placedOn()}
		_, err := svc.ListAvailableLLMPolicies(context.Background(), "org-uuid", providerUUID.String())
		require.ErrorIs(t, err, gwerr.ErrLLMProviderNotFound)
	})
}
