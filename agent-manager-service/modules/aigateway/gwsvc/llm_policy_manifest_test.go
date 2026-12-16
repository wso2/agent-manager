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
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// gatewayWithLLMPolicyManifest builds a Gateway whose Manifest advertises the given
// policies, in the shape the gateway-controller actually pushes ({"policies": [...]}).
func gatewayWithLLMPolicyManifest(policies ...map[string]interface{}) *gwmodels.Gateway {
	items := make([]interface{}, 0, len(policies))
	for _, p := range policies {
		items = append(items, p)
	}
	return &gwmodels.Gateway{Manifest: map[string]interface{}{"policies": items}}
}

// -----------------------------------------------------------------------------
// extractLLMPolicyManifestItems — the manifest walk itself.
// -----------------------------------------------------------------------------

func TestExtractLLMPolicyManifestItems_FullFieldExtraction(t *testing.T) {
	manifest := map[string]interface{}{
		"policies": []interface{}{
			map[string]interface{}{
				"name":        "word-count-guardrail",
				"version":     "v1.0.0",
				"displayName": "Word Count Guardrail",
				"description": "Validates word count.",
				"parameters": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"min": map[string]interface{}{"type": "integer"},
					},
				},
				"systemParameters": map[string]interface{}{
					"type": "object",
				},
			},
		},
	}

	items := extractLLMPolicyManifestItems(manifest)

	require.Len(t, items, 1)
	item := items[0]
	assert.Equal(t, "word-count-guardrail", item.Name)
	assert.Equal(t, "v1.0.0", item.Version)
	assert.Equal(t, "Word Count Guardrail", item.DisplayName)
	assert.Equal(t, "Validates word count.", item.Description)
	require.NotNil(t, item.Parameters)
	assert.Equal(t, "object", item.Parameters["type"])
	require.NotNil(t, item.SystemParameters)
	assert.Equal(t, "object", item.SystemParameters["type"])
}

func TestExtractLLMPolicyManifestItems_ToleratesKeyAliases(t *testing.T) {
	manifest := map[string]interface{}{
		"policies": []interface{}{
			map[string]interface{}{"policyName": "aliased-by-policyname", "version": "v1"},
			map[string]interface{}{"id": "aliased-by-id", "version": "v1"},
			map[string]interface{}{"name": "aliased-version", "policyVersion": "v2"},
		},
	}

	items := extractLLMPolicyManifestItems(manifest)

	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	assert.ElementsMatch(t, []string{"aliased-by-policyname", "aliased-by-id", "aliased-version"}, names)
}

func TestExtractLLMPolicyManifestItems_ExpandsVersionsArray(t *testing.T) {
	manifest := map[string]interface{}{
		"policies": []interface{}{
			map[string]interface{}{
				"name":     "multi-version-policy",
				"versions": []interface{}{"v1", "v2"},
			},
		},
	}

	items := extractLLMPolicyManifestItems(manifest)

	versions := make([]string, 0, len(items))
	for _, item := range items {
		assert.Equal(t, "multi-version-policy", item.Name)
		versions = append(versions, item.Version)
	}
	assert.ElementsMatch(t, []string{"v1", "v2"}, versions)
}

func TestExtractLLMPolicyManifestItems_IgnoresCoincidentalNameVersionInSchema(t *testing.T) {
	// A real policy whose parameter/system schemas embed nested objects that happen
	// to carry their own name+version string pairs (e.g. a default/example model).
	// Only the top-level policy must surface — the schema leaves must not.
	manifest := map[string]interface{}{
		"policies": []interface{}{
			map[string]interface{}{
				"name":    "model-round-robin",
				"version": "v1.0.2",
				"parameters": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"defaultModel": map[string]interface{}{
							"name":    "gpt-4",
							"version": "1.0",
						},
					},
				},
				"systemParameters": map[string]interface{}{
					"example": map[string]interface{}{
						"name":    "nested-example",
						"version": "9.9",
					},
				},
			},
		},
	}

	items := extractLLMPolicyManifestItems(manifest)

	require.Len(t, items, 1)
	assert.Equal(t, "model-round-robin", items[0].Name)
	assert.Equal(t, "v1.0.2", items[0].Version)
}

func TestExtractLLMPolicyManifestItems_EmptyOrMalformedManifest(t *testing.T) {
	assert.Empty(t, extractLLMPolicyManifestItems(nil))
	assert.Empty(t, extractLLMPolicyManifestItems(map[string]interface{}{}))
	assert.Empty(t, extractLLMPolicyManifestItems("not a map"))
}

// activeGatewayPolicies is the installed (available) policies of the org's catalog gateways when no artifact scopes it.
func activeGatewayPolicies(repo gwrepo.GatewayRepository, orgUUID string) (map[string]llmPolicyManifestItem, error) {
	gateways, _, err := resolveCatalogGateways(context.Background(), repo, nil, orgUUID, nil)
	if err != nil {
		return nil, err
	}
	return intersectLLMPolicies(gateways), nil
}

// deployedGatewayPolicies is the installed (available) policies of the gateways one artifact is placed on.
func deployedGatewayPolicies(ctx context.Context, gatewayRepo gwrepo.GatewayRepository, deploymentRepo gwrepo.DeploymentRepository, artifactUUID uuid.UUID, orgUUID string) (map[string]llmPolicyManifestItem, error) {
	gateways, _, err := resolveCatalogGateways(ctx, gatewayRepo, deploymentRepo, orgUUID, []uuid.UUID{artifactUUID})
	if err != nil {
		return nil, err
	}
	return intersectLLMPolicies(gateways), nil
}

// -----------------------------------------------------------------------------
// Org-wide (no artifact) catalog — active-gateway intersection semantics.
// -----------------------------------------------------------------------------

func TestActiveGatewayPolicies_NilRepoReturnsEmpty(t *testing.T) {
	available, err := activeGatewayPolicies(nil, "org-uuid")

	require.NoError(t, err)
	assert.NotNil(t, available)
	assert.Empty(t, available)
}

func TestActiveGatewayPolicies_SingleGateway(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(map[string]interface{}{"name": "word-count-guardrail", "version": "v1"}),
			}, nil
		},
	}

	available, err := activeGatewayPolicies(repo, "org-uuid")

	require.NoError(t, err)
	require.Len(t, available, 1)
	assert.Contains(t, available, "word-count-guardrail\x00v1")
}

// A gateway that has not reported a manifest yet (no push, empty row) must not empty the
// org's guardrail picker: it is left out until it reports.
func TestActiveGatewayPolicies_SkipsGatewayThatHasNotReported(t *testing.T) {
	clearGatewayManifestCache(t)
	reported := newGateway(t, gwmodels.GatewayRoleBoth, true)
	require.NoError(t, gatewayManifestCache.Set(context.Background(), reported.UUID.String(),
		policyManifest("word-count-guardrail", "v1")))
	silent := newGateway(t, gwmodels.GatewayRoleBoth, true)
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{reported, silent}, nil
		},
	}

	available, err := activeGatewayPolicies(repo, "org-uuid")

	require.NoError(t, err)
	require.Len(t, available, 1)
	assert.Contains(t, available, "word-count-guardrail\x00v1")
}

// When no gateway has reported, nothing is available (the cold-start behaviour).
func TestActiveGatewayPolicies_NothingReportedIsEmpty(t *testing.T) {
	clearGatewayManifestCache(t)
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{newGateway(t, gwmodels.GatewayRoleBoth, true)}, nil
		},
	}

	available, err := activeGatewayPolicies(repo, "org-uuid")

	require.NoError(t, err)
	assert.Empty(t, available)
}

func TestActiveGatewayPolicies_OverlappingPoliciesSurvive(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "shared-policy", "version": "v1"},
					map[string]interface{}{"name": "only-on-first", "version": "v1"},
				),
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "shared-policy", "version": "v1"},
				),
			}, nil
		},
	}

	available, err := activeGatewayPolicies(repo, "org-uuid")

	require.NoError(t, err)
	// Only the policy reported by EVERY active gateway survives the intersection.
	require.Len(t, available, 1)
	assert.Contains(t, available, "shared-policy\x00v1")
	assert.NotContains(t, available, "only-on-first\x00v1")
}

func TestActiveGatewayPolicies_VersionMismatchFallsBackToLowest(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				// Old gateway, not yet upgraded.
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "pii-filter", "version": "1.0.0"},
				),
				// New gateway, already upgraded — same policy, newer version.
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "pii-filter", "version": "1.1.0"},
				),
			}, nil
		},
	}

	available, err := activeGatewayPolicies(repo, "org-uuid")

	require.NoError(t, err)
	// Every gateway has the policy, just at different versions — treated as
	// backward-compatible: falls back to the lowest version instead of vanishing.
	require.Len(t, available, 1)
	assert.Contains(t, available, "pii-filter\x00"+"1.0.0")
	assert.NotContains(t, available, "pii-filter\x00"+"1.1.0")
}

func TestActiveGatewayPolicies_MissingFromOneGatewayStaysExcluded(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "pii-filter", "version": "1.0.0"},
				),
				// Second gateway doesn't have this policy at all — not a version
				// mismatch, genuinely unsupported here. Must NOT be rescued by the
				// lowest-version fallback.
				gatewayWithLLMPolicyManifest(),
			}, nil
		},
	}

	available, err := activeGatewayPolicies(repo, "org-uuid")

	require.NoError(t, err)
	assert.Empty(t, available)
}

func TestCatalogGateways_VersionMismatchUsesSemverComparison(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "pii-filter", "version": "1.9.0"},
				),
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "pii-filter", "version": "1.10.0"},
				),
			}, nil
		},
	}

	gateways, scope, err := resolveCatalogGateways(context.Background(), repo, nil, "org-uuid", nil)
	require.NoError(t, err)
	require.Len(t, gateways, 2)
	assert.Equal(t, gwmodels.PolicyAvailabilityScopeOrgManaged, scope)

	got := collectInstalledPolicies(context.Background(), gateways)

	// A plain string compare would wrongly treat "1.10.0" < "1.9.0". Numeric
	// per-segment comparison must pick 1.9.0, which both gateways still serve.
	require.Len(t, got.ByName["pii-filter"], 1)
	assert.Equal(t, "1.9.0", got.ByName["pii-filter"][0].Version)
	assert.Empty(t, got.Partial)
}

func TestCatalogGateways_VersionMismatchStripsVPrefixForSemverComparison(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "pii-filter", "version": "v2"},
				),
				gatewayWithLLMPolicyManifest(
					map[string]interface{}{"name": "pii-filter", "version": "v10"},
				),
			}, nil
		},
	}

	gateways, _, err := resolveCatalogGateways(context.Background(), repo, nil, "org-uuid", nil)
	require.NoError(t, err)
	require.Len(t, gateways, 2)

	got := collectInstalledPolicies(context.Background(), gateways)

	// v2 and v10 are different majors, so neither is on every gateway. A plain string
	// compare of "v10" vs "v2" would wrongly rank "v10" lower; stripping the leading
	// "v" before numeric comparison must order v2 first.
	assert.NotContains(t, got.ByName, "pii-filter")
	require.Len(t, got.Partial["pii-filter"], 2)
	assert.Equal(t, "v2", got.Partial["pii-filter"][0].Item.Version)
	assert.Equal(t, "v10", got.Partial["pii-filter"][1].Item.Version)
}

func TestActiveGatewayPolicies_OnlyActiveGatewaysQueried(t *testing.T) {
	var capturedFilters gwrepo.GatewayFilterOptions
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, filters gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			capturedFilters = filters
			return []*gwmodels.Gateway{}, nil
		},
	}

	_, err := activeGatewayPolicies(repo, "org-uuid")

	require.NoError(t, err)
	assert.Equal(t, "org-uuid", capturedFilters.OrganizationID)
	require.NotNil(t, capturedFilters.Status)
	assert.True(t, *capturedFilters.Status)
	assert.Equal(t, gwmodels.GatewayHostingManaged, capturedFilters.Hosting)
}

func TestActiveGatewayPolicies_RepoErrorIsWrapped(t *testing.T) {
	boom := errors.New("db unreachable")
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return nil, boom
		},
	}

	_, err := activeGatewayPolicies(repo, "org-uuid")

	require.Error(t, err)
	assert.ErrorIs(t, err, boom)
}

// -----------------------------------------------------------------------------
// Artifact-scoped catalog — provider-scoped intersection, restricted to
// the gateways a specific provider is actually deployed to.
// -----------------------------------------------------------------------------

func TestDeployedGatewayPolicies_NilRepoReturnsEmpty(t *testing.T) {
	available, err := deployedGatewayPolicies(context.Background(), nil, nil, uuid.New(), "org-uuid")

	require.NoError(t, err)
	assert.Empty(t, available)
}

func TestDeployedGatewayPolicies_ScopesToDeployedGatewaysOnly(t *testing.T) {
	providerUUID := uuid.New()
	deployedGateway := gatewayWithLLMPolicyManifest(
		map[string]interface{}{"name": "deployed-policy", "version": "v1"},
	)
	deployedGateway.UUID, deployedGateway.OUID = uuid.New(), "org-uuid"
	undeployedGateway := gatewayWithLLMPolicyManifest(
		map[string]interface{}{"name": "only-on-undeployed-gateway", "version": "v1"},
	)
	undeployedGateway.UUID, undeployedGateway.OUID = uuid.New(), "org-uuid"

	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, orgUUID string, artifactUUID uuid.UUID) ([]string, error) {
			assert.Equal(t, providerUUID, artifactUUID)
			assert.Equal(t, "org-uuid", orgUUID)
			return []string{deployedGateway.UUID.String()}, nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(_ context.Context, ouID string) ([]*gwmodels.Gateway, error) {
			assert.Equal(t, "org-uuid", ouID)
			return []*gwmodels.Gateway{undeployedGateway, deployedGateway}, nil
		},
	}

	available, err := deployedGatewayPolicies(context.Background(), gatewayRepo, deploymentRepo, providerUUID, "org-uuid")

	require.NoError(t, err)
	require.Len(t, available, 1)
	assert.Contains(t, available, "deployed-policy\x00v1")
}

func TestDeployedGatewayPolicies_SkipsGatewayFromAnotherOrg(t *testing.T) {
	crossOrg := gatewayWithLLMPolicyManifest(map[string]interface{}{"name": "cross-org-policy", "version": "v1"})
	crossOrg.UUID, crossOrg.OUID = uuid.New(), "another-org"
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) {
			return []string{crossOrg.UUID.String()}, nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		// Defense in depth: a row from another org is skipped even if the org-scoped read returned it.
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{crossOrg}, nil
		},
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{}, nil
		},
	}

	available, err := deployedGatewayPolicies(context.Background(), gatewayRepo, deploymentRepo, uuid.New(), "org-uuid")

	require.NoError(t, err)
	assert.Empty(t, available)
}

func TestDeployedGatewayPolicies_SkipsStaleGatewayReference(t *testing.T) {
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) {
			return []string{"gw-deleted"}, nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{}, nil
		},
		ListWithFiltersCtxFunc: func(_ context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{}, nil
		},
	}

	available, err := deployedGatewayPolicies(context.Background(), gatewayRepo, deploymentRepo, uuid.New(), "org-uuid")

	require.NoError(t, err)
	assert.Empty(t, available)
}

func TestDeployedGatewayPolicies_DeploymentRepoErrorIsWrapped(t *testing.T) {
	boom := errors.New("db unreachable")
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) {
			return nil, boom
		},
	}

	_, err := deployedGatewayPolicies(context.Background(), &gwrepomocks.GatewayRepositoryMock{}, deploymentRepo, uuid.New(), "org-uuid")

	require.Error(t, err)
	assert.ErrorIs(t, err, boom)
}

// -----------------------------------------------------------------------------
// managedBy, per-gateway presence and catalog gateway resolution.
// -----------------------------------------------------------------------------

func TestExtractLLMPolicyManifestItems_ReadsManagedBy(t *testing.T) {
	manifest := map[string]interface{}{"policies": []interface{}{
		map[string]interface{}{"name": "my-guard", "version": "v1.0.0", "managedBy": "organization"},
		map[string]interface{}{"name": "hub-one", "version": "v1.0.0", "managedBy": "wso2"},
	}}

	items := extractLLMPolicyManifestItems(manifest)

	require.Len(t, items, 2)
	byName := map[string]llmPolicyManifestItem{}
	for _, item := range items {
		byName[item.Name] = item
	}
	assert.Equal(t, "organization", byName["my-guard"].ManagedBy)
	assert.Equal(t, "wso2", byName["hub-one"].ManagedBy)
}

func catalogGateway(name string, policies ...map[string]interface{}) *gwmodels.Gateway {
	gw := gatewayWithLLMPolicyManifest(policies...)
	gw.UUID = uuid.New()
	gw.Name = name
	gw.DisplayName = name + " display"
	return gw
}

func TestCollectInstalledPolicies_CustomFlag(t *testing.T) {
	a := catalogGateway("a",
		map[string]interface{}{"name": "my-guard", "version": "v1.0.0", "managedBy": "organization"},
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
	)
	b := catalogGateway("b",
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
	)

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	assert.True(t, got.customAt("my-guard", "v1.0.0"))
	assert.False(t, got.customAt("my-guard", "v2.0.0"))
	assert.False(t, got.customAt("p1", "v1.0.0"))
	assert.Len(t, got.Reporting, 2)
}

func TestCollectInstalledPolicies_MissingOn(t *testing.T) {
	a := catalogGateway("a",
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
		map[string]interface{}{"name": "p2", "version": "v1.0.0"},
	)
	b := catalogGateway("b",
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
	)

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	require.Len(t, got.Partial["p2"], 1)
	assert.Equal(t, []gatewayRef{{ID: b.UUID.String(), Name: b.DisplayName}}, got.Partial["p2"][0].MissingOn)
	assert.NotContains(t, got.ByName, "p2")
	assert.Contains(t, got.ByName, "p1")
	assert.NotContains(t, got.Partial, "p1")
}

// Three versions of one major on every gateway: the highest must win every time.
func TestCollectInstalledPolicies_PicksHighestVersionDeterministically(t *testing.T) {
	policies := []map[string]interface{}{
		{"name": "p1", "version": "v1.2.0"},
		{"name": "p1", "version": "v1.10.0"},
		{"name": "p1", "version": "v1.9.0"},
	}
	a := catalogGateway("a", policies...)
	b := catalogGateway("b", policies...)

	for i := 0; i < 50; i++ {
		got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})
		require.Len(t, got.ByName["p1"], 1)
		assert.Equal(t, "v1.10.0", got.ByName["p1"][0].Version)
	}
}

func TestCollectInstalledPolicies_NameFallsBackToGatewayName(t *testing.T) {
	a := catalogGateway("a", map[string]interface{}{"name": "p1", "version": "v1.0.0"})
	b := catalogGateway("b")
	b.DisplayName = ""
	b.Manifest = map[string]interface{}{"policies": []interface{}{}, "x": "y"}

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	require.Len(t, got.Partial["p1"], 1)
	assert.Equal(t, []gatewayRef{{ID: b.UUID.String(), Name: "b"}}, got.Partial["p1"][0].MissingOn)
}

func TestCollectInstalledPolicies_UnreportedGatewayExcluded(t *testing.T) {
	a := catalogGateway("a", map[string]interface{}{"name": "p1", "version": "v1.0.0"})
	silent := &gwmodels.Gateway{UUID: uuid.New(), Name: "silent"}

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, silent})

	assert.Equal(t, []gatewayRef{{ID: a.UUID.String(), Name: a.DisplayName}}, got.Reporting)
	assert.Empty(t, got.Partial)
	assert.False(t, got.ReadFailed)
	assert.Contains(t, got.ByName, "p1")
}

func TestCollectInstalledPolicies_RollingUpgradeStaysInstalled(t *testing.T) {
	a := catalogGateway("a", map[string]interface{}{"name": "p1", "version": "v1.0.1"})
	b := catalogGateway("b", map[string]interface{}{"name": "p1", "version": "v1.0.2"})

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	require.Len(t, got.ByName["p1"], 1)
	assert.Equal(t, "v1.0.1", got.ByName["p1"][0].Version)
	assert.NotContains(t, got.Partial, "p1")
}

// Every gateway reports both majors: each is installed, and the lower one is not hidden by the higher.
func TestCollectInstalledPolicies_ListsEveryInstalledMajor(t *testing.T) {
	policies := []map[string]interface{}{
		{"name": "p1", "version": "v1.0.0"},
		{"name": "p1", "version": "v2.0.0"},
	}
	a := catalogGateway("a", policies...)
	b := catalogGateway("b", policies...)

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	require.Len(t, got.ByName["p1"], 2)
	assert.Equal(t, "v1.0.0", got.ByName["p1"][0].Version)
	assert.Equal(t, "v2.0.0", got.ByName["p1"][1].Version)
	assert.NotContains(t, got.Partial, "p1")
}

// Each gateway has the name at a different major: neither major is on every gateway, so the policy is not installed,
// and each major names the gateway that lacks it.
func TestCollectInstalledPolicies_CrossMajorDisagreementIsNotInstalled(t *testing.T) {
	a := catalogGateway("a", map[string]interface{}{"name": "p1", "version": "v1.0.0", "managedBy": "organization"})
	b := catalogGateway("b", map[string]interface{}{"name": "p1", "version": "v2.0.0", "managedBy": "organization"})

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	assert.NotContains(t, got.ByName, "p1")
	require.Len(t, got.Partial["p1"], 2)
	assert.Equal(t, "v1.0.0", got.Partial["p1"][0].Item.Version)
	assert.Equal(t, []gatewayRef{{ID: b.UUID.String(), Name: b.DisplayName}}, got.Partial["p1"][0].MissingOn)
	assert.Equal(t, "v2.0.0", got.Partial["p1"][1].Item.Version)
	assert.Equal(t, []gatewayRef{{ID: a.UUID.String(), Name: a.DisplayName}}, got.Partial["p1"][1].MissingOn)
}

// A major on every gateway is installed even when some gateway also has another major of the name; that other major
// is partial, naming the gateway that lacks it.
func TestCollectInstalledPolicies_ExtraMajorOnOneGatewayIsPartial(t *testing.T) {
	a := catalogGateway("a",
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
		map[string]interface{}{"name": "p1", "version": "v2.0.0"},
	)
	b := catalogGateway("b", map[string]interface{}{"name": "p1", "version": "v1.0.0"})

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	require.Len(t, got.ByName["p1"], 1)
	assert.Equal(t, "v1.0.0", got.ByName["p1"][0].Version)
	require.Len(t, got.Partial["p1"], 1)
	assert.Equal(t, "v2.0.0", got.Partial["p1"][0].Item.Version)
	assert.Equal(t, []gatewayRef{{ID: b.UUID.String(), Name: b.DisplayName}}, got.Partial["p1"][0].MissingOn)
}

func TestResolveCatalogGateways_DeployedScope(t *testing.T) {
	artifactUUID := uuid.New()
	selfHosted := catalogGateway("sh")
	selfHosted.OUID = "org-uuid"
	selfHosted.Hosting = gwmodels.GatewayHostingSelfHosted
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, id uuid.UUID) ([]string, error) {
			assert.Equal(t, artifactUUID, id)
			return []string{selfHosted.UUID.String()}, nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(_ context.Context, ouID string) ([]*gwmodels.Gateway, error) {
			assert.Equal(t, "org-uuid", ouID)
			return []*gwmodels.Gateway{selfHosted}, nil
		},
	}

	gateways, scope, err := resolveCatalogGateways(context.Background(), gatewayRepo, deploymentRepo, "org-uuid", []uuid.UUID{artifactUUID})

	require.NoError(t, err)
	assert.Equal(t, gwmodels.PolicyAvailabilityScopeDeployed, scope)
	assert.Equal(t, []*gwmodels.Gateway{selfHosted}, gateways)
}

func TestResolveCatalogGateways_UndeployedFallsBackToOrgManaged(t *testing.T) {
	artifactUUID := uuid.New()
	managed := catalogGateway("m")
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]string, error) {
			return []string{}, nil
		},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, f gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			assert.Equal(t, gwmodels.GatewayHostingManaged, f.Hosting)
			assert.Equal(t, "org-uuid", f.OrganizationID)
			return []*gwmodels.Gateway{managed}, nil
		},
	}

	for name, id := range map[string][]uuid.UUID{"placed but empty": {artifactUUID}, "no artifact": nil} {
		t.Run(name, func(t *testing.T) {
			gateways, scope, err := resolveCatalogGateways(context.Background(), gatewayRepo, deploymentRepo, "org-uuid", id)

			require.NoError(t, err)
			assert.Equal(t, gwmodels.PolicyAvailabilityScopeOrgManaged, scope)
			assert.Equal(t, []*gwmodels.Gateway{managed}, gateways)
		})
	}
}

// A policy seen on only some gateways keeps the definition those gateways reported, highest version first, so a
// row for it can show its real name and version.
func TestCollectInstalledPolicies_PartialKeepsHighestDefinition(t *testing.T) {
	a := catalogGateway("a",
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
		map[string]interface{}{"name": "my-guard", "version": "v1.0.0", "displayName": "My Guard", "description": "old", "managedBy": "organization"},
	)
	b := catalogGateway("b",
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
		map[string]interface{}{"name": "my-guard", "version": "v1.2.0", "displayName": "My Guard", "description": "new", "managedBy": "organization"},
	)
	c := catalogGateway("c",
		map[string]interface{}{"name": "p1", "version": "v1.0.0"},
	)

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b, c})

	assert.NotContains(t, got.ByName, "my-guard")
	require.Len(t, got.Partial["my-guard"], 1)
	assert.Equal(t, "v1.2.0", got.Partial["my-guard"][0].Item.Version)
	assert.Equal(t, "My Guard", got.Partial["my-guard"][0].Item.DisplayName)
	assert.Equal(t, "new", got.Partial["my-guard"][0].Item.Description)
}

// countingManifestCache wraps a manifest cache backend and counts Get calls per gateway.
type countingManifestCache struct {
	GatewayManifestCacheBackend
	mu    sync.Mutex
	reads map[string]int
}

func (c *countingManifestCache) Get(ctx context.Context, gatewayID string) (map[string]interface{}, bool, error) {
	c.mu.Lock()
	c.reads[gatewayID]++
	c.mu.Unlock()
	return c.GatewayManifestCacheBackend.Get(ctx, gatewayID)
}

// A push between two reads of the same gateway's manifest could make the intersection and the per-gateway views
// disagree, so collectInstalledPolicies must read each manifest exactly once.
func TestCollectInstalledPolicies_ReadsEachManifestOnce(t *testing.T) {
	clearGatewayManifestCache(t)
	counter := &countingManifestCache{GatewayManifestCacheBackend: NewInMemoryGatewayManifestCache(), reads: map[string]int{}}
	SetGatewayManifestCacheBackend(counter)

	a := catalogGateway("a", map[string]interface{}{"name": "p1", "version": "v1.0.0"})
	b := catalogGateway("b", map[string]interface{}{"name": "p1", "version": "v1.0.0"}, map[string]interface{}{"name": "p2", "version": "v1.0.0"})

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})

	assert.Contains(t, got.ByName, "p1")
	assert.Equal(t, 1, counter.reads[a.UUID.String()])
	assert.Equal(t, 1, counter.reads[b.UUID.String()])
}

// failingManifestCache fails the reads of the gateways in failing; the others read through.
type failingManifestCache struct {
	GatewayManifestCacheBackend
	failing map[string]bool
}

func (c failingManifestCache) Get(ctx context.Context, gatewayID string) (map[string]interface{}, bool, error) {
	if c.failing[gatewayID] {
		return nil, false, errors.New("redis unreachable")
	}
	return c.GatewayManifestCacheBackend.Get(ctx, gatewayID)
}

// A gateway whose manifest cannot be read is not mistaken for one that has not reported: the gateway that did report
// must not alone establish what is installed, so availability is not known until the read succeeds.
func TestBuildCatalogResponse_ManifestReadErrorMakesAvailabilityUnknown(t *testing.T) {
	clearGatewayManifestCache(t)
	a := catalogGateway("a", map[string]interface{}{"name": "p1", "version": "v1.0.0"})
	b := catalogGateway("b", map[string]interface{}{"name": "p1", "version": "v1.0.0"})
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(context.Context, gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{a, b}, nil
		},
	}
	respond := func(failing map[string]bool) *gwmodels.PolicyCatalogResponse {
		SetGatewayManifestCacheBackend(failingManifestCache{NewInMemoryGatewayManifestCache(), failing})
		resp, err := buildCatalogResponse(context.Background(), gwmodels.PolicyCatalogKindLLM, repo, nil, nil, "org", nil)
		require.NoError(t, err)
		return resp
	}

	got := collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})
	assert.False(t, got.ReadFailed)

	SetGatewayManifestCacheBackend(failingManifestCache{NewInMemoryGatewayManifestCache(), map[string]bool{b.UUID.String(): true}})
	got = collectInstalledPolicies(context.Background(), []*gwmodels.Gateway{a, b})
	assert.True(t, got.ReadFailed)
	assert.Equal(t, []gatewayRef{{ID: a.UUID.String(), Name: a.DisplayName}}, got.Reporting)

	failed := respond(map[string]bool{b.UUID.String(): true})
	assert.False(t, failed.AvailabilityKnown, "a reads, b fails")
	assert.True(t, failed.ManifestReadFailed)

	recovered := respond(nil)
	assert.True(t, recovered.AvailabilityKnown, "both read")
	assert.False(t, recovered.ManifestReadFailed)
}
