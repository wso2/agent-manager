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
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1/identitymocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// testMCPEnvUUID is a valid environment UUID used as an endpoint's target environment.
const testMCPEnvUUID = "3fa85f64-5717-4562-b3fc-2c963f66afa6"

// identityEnabledSecurity returns a SecurityConfig selecting the Agent Identity variant.
func identityEnabledSecurity() *gwmodels.SecurityConfig {
	return &gwmodels.SecurityConfig{
		Enabled:  boolPtr(true),
		Identity: &gwmodels.IdentitySecurity{Enabled: boolPtr(true)},
	}
}

// publicMCPUpstream is a public address the URL checks accept without a DNS lookup.
const publicMCPUpstream = "https://93.184.216.34"

// endpointWith builds a single-environment endpoint DTO targeting testMCPEnvUUID with the given security.
func endpointWith(security *gwmodels.SecurityConfig) gwmodels.MCPProxyEndpointDTO {
	return gwmodels.MCPProxyEndpointDTO{
		ID:           "primary",
		Security:     security,
		Environments: []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: testMCPEnvUUID}},
	}
}

// gatewayWithPolicyManifest builds a Gateway whose Manifest advertises the given
// name/version policy pairs, in the shape extractGatewayPolicyManifestItems walks.
func gatewayWithPolicyManifest(nameVersionPairs ...string) *gwmodels.Gateway {
	items := make([]interface{}, 0, len(nameVersionPairs)/2)
	for i := 0; i+1 < len(nameVersionPairs); i += 2 {
		items = append(items, map[string]interface{}{
			"name":    nameVersionPairs[i],
			"version": nameVersionPairs[i+1],
		})
	}
	return &gwmodels.Gateway{
		Manifest:                 map[string]interface{}{"policies": items},
		GatewayFunctionalityType: gwmodels.GatewayRoleBoth,
	}
}

func TestDefaultMCPProxySecurity_IdentityVariantSkipsAPIKeyDefaults(t *testing.T) {
	out := defaultMCPProxySecurity(&gwmodels.SecurityConfig{
		Enabled:  boolPtr(true),
		Identity: &gwmodels.IdentitySecurity{Enabled: boolPtr(true)},
	})
	assert.Nil(t, out.APIKey, "identity mode must not default an API key on")
	assert.NotNil(t, out.Identity)
	assert.True(t, isBoolTrue(out.Identity.Enabled))
}

func TestMCPProxyCreate_RejectsNonKebabHandle(t *testing.T) {
	svc := &MCPProxyService{}
	for _, id := range []string{"Bad_Handle", "UPPER", "has space", "trail-", "-lead", "a--b", strings.Repeat("a", 101)} {
		_, err := svc.Create(context.Background(), "org-uuid", "system",
			&gwmodels.MCPProxyDTO{ID: id, Name: "x", Version: "v1"})
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, "handle %q must be rejected", id)
		assert.Contains(t, err.Error(), "kebab-case", "handle %q must be rejected by the kebab check, not a later validation", id)
	}
}

func TestValidateMCPEndpoints_RejectsBothVariantsEnabled(t *testing.T) {
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(&gwmodels.SecurityConfig{
			Enabled:  boolPtr(true),
			APIKey:   &gwmodels.APIKeySecurity{Enabled: boolPtr(true)},
			Identity: &gwmodels.IdentitySecurity{Enabled: boolPtr(true)},
		}),
	}
	err := validateMCPEndpoints(endpoints, false)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// The renderer's own issuer policies are recognized by their display names, so a user policy cannot take them.
func TestValidateMCPEndpoints_RejectsReservedPolicyDisplayName(t *testing.T) {
	for _, name := range []string{mcpSystemIssuerAuthz, " amp ISSUER authorization ", mcpSystemBackendAuth} {
		endpoint := endpointWith(nil)
		endpoint.Policies = &[]gwmodels.MCPPolicy{{Name: mcpAuthzPolicyName, Version: mcpAuthzPolicyVersion, DisplayName: name}}
		err := validateMCPEndpoints([]gwmodels.MCPProxyEndpointDTO{endpoint}, false)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, name)
	}
	endpoint := endpointWith(nil)
	endpoint.Policies = &[]gwmodels.MCPPolicy{{Name: mcpAuthzPolicyName, Version: mcpAuthzPolicyVersion, DisplayName: "Ledger authorization"}}
	assert.NoError(t, validateMCPEndpoints([]gwmodels.MCPProxyEndpointDTO{endpoint}, false))
}

func TestValidateMCPEndpoints_RejectsDuplicateEnvironmentAcrossEndpoints(t *testing.T) {
	first := endpointWith(nil)
	first.ID = "primary"
	second := endpointWith(nil)
	second.ID = "secondary"
	err := validateMCPEndpoints([]gwmodels.MCPProxyEndpointDTO{first, second}, false)
	assert.ErrorIs(t, err, gwerr.ErrMCPEnvAlreadyBound)
}

func TestValidateMCPEndpointSecurity_IdentityNeedsGatewayPolicies(t *testing.T) {
	// Gateway advertises mcp-auth but not mcp-authz.
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(_ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{gatewayWithPolicyManifest("mcp-auth", "v1")}, nil
		},
	}
	svc := &MCPProxyService{gatewayRepo: gwRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}
	err := svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

func TestValidateMCPEndpointSecurity_IdentityAcceptedWithGatewayPolicies(t *testing.T) {
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(_ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{gatewayWithPolicyManifest("mcp-auth", "v1", "mcp-authz", "v1")}, nil
		},
	}
	svc := &MCPProxyService{gatewayRepo: gwRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}
	assert.NoError(t, svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil))
}

// A candidate gateway that has not reported its manifest yet (e.g. a self-hosted gateway
// registered but never connected) is treated like no gateway: it doesn't block Agent
// Identity; its policies are checked once it reports.
func TestValidateMCPEndpointSecurity_IdentitySkipsGatewayThatHasNotReported(t *testing.T) {
	clearGatewayManifestCache(t)
	silent := newGateway(t, gwmodels.GatewayRoleEgress, true)
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(_ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{gatewayWithPolicyManifest("mcp-auth", "v1", "mcp-authz", "v1"), silent}, nil
		},
	}
	svc := &MCPProxyService{gatewayRepo: gwRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}
	assert.NoError(t, svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil))
}

// A gateway that has reported but lacks mcp-authz still refuses Agent Identity, even
// alongside one that has not reported.
func TestValidateMCPEndpointSecurity_IdentityRefusedByReportedGatewayDespiteSilentOne(t *testing.T) {
	clearGatewayManifestCache(t)
	silent := newGateway(t, gwmodels.GatewayRoleEgress, true)
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(_ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{silent, gatewayWithPolicyManifest("mcp-auth", "v1")}, nil
		},
	}
	svc := &MCPProxyService{gatewayRepo: gwRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}
	err := svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// A gateway that has not reported its manifest must not empty the org's MCP policy list.
func TestListAvailableMCPPolicies_SkipsGatewayThatHasNotReported(t *testing.T) {
	clearGatewayManifestCache(t)
	reported := newGateway(t, gwmodels.GatewayRoleEgress, true)
	assert.NoError(t, gatewayManifestCache.Set(context.Background(), reported.UUID.String(),
		policyManifest("mcp-auth", "v1")))
	silent := newGateway(t, gwmodels.GatewayRoleEgress, true)
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(_ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{silent, reported}, nil
		},
	}

	resp, err := (&MCPProxyService{gatewayRepo: gwRepo}).ListAvailableMCPPolicies(context.Background(), "org1")

	assert.NoError(t, err)
	if assert.Len(t, resp.List, 1) {
		assert.Equal(t, "mcp-auth", resp.List[0].Name)
	}
}

// Gateways part way through an upgrade run different minor versions of a policy; it stays available, at the
// lowest minor version every gateway runs. A policy only some gateways run is still left out.
func TestListAvailableMCPPolicies_IntersectsByMajorVersion(t *testing.T) {
	clearGatewayManifestCache(t)
	older := newGateway(t, gwmodels.GatewayRoleEgress, true)
	newer := newGateway(t, gwmodels.GatewayRoleEgress, true)
	assert.NoError(t, gatewayManifestCache.Set(context.Background(), older.UUID.String(),
		policyManifest("subscription-tool-ratelimit", "v1.2.0", "mcp-auth", "v1.0.0")))
	assert.NoError(t, gatewayManifestCache.Set(context.Background(), newer.UUID.String(),
		policyManifest("subscription-tool-ratelimit", "v1.4.0", "subscription-validation", "v2.0.0")))
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(_ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{newer, older}, nil
		},
	}

	resp, err := (&MCPProxyService{gatewayRepo: gwRepo}).ListAvailableMCPPolicies(context.Background(), "org1")

	assert.NoError(t, err)
	if assert.Len(t, resp.List, 1) {
		assert.Equal(t, "subscription-tool-ratelimit", resp.List[0].Name)
		assert.Equal(t, "v1.2.0", resp.List[0].Version)
	}
}

func TestComparePolicyVersions(t *testing.T) {
	assert.Equal(t, -1, comparePolicyVersions("v1.2.0", "v1.10.0"))
	assert.Equal(t, 1, comparePolicyVersions("1.4", "v1.2.9"))
	assert.Equal(t, 0, comparePolicyVersions("v1.2", "1.2.0"))
	assert.Equal(t, 0, comparePolicyVersions("v2.0.0-rc1", "v2.0.0"))
}

// A self-hosted gateway runs its operator's bundle; it must not narrow the org's MCP policy list.
func TestListAvailableMCPPolicies_ListsOnlyManagedGateways(t *testing.T) {
	var captured gwrepo.GatewayFilterOptions
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(filters gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			captured = filters
			return nil, nil
		},
	}

	_, err := (&MCPProxyService{gatewayRepo: gwRepo}).ListAvailableMCPPolicies(context.Background(), "org1")

	assert.NoError(t, err)
	assert.Equal(t, gwmodels.GatewayHostingManaged, captured.Hosting)
}

func TestValidateMCPEndpointSecurity_IdentityAllowedWhenNoGatewayYet(t *testing.T) {
	// No active gateway for the environment yet: identity mode is allowed; policies
	// are re-checked once a gateway exists.
	gwRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(_ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{}, nil
		},
	}
	svc := &MCPProxyService{gatewayRepo: gwRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}
	assert.NoError(t, svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil))
}

// inlineTx runs a transaction's work with no database, for services whose repositories are mocks.
func inlineTx(_ context.Context, fn func(*gorm.DB) error) error { return fn(nil) }

// newDeleteTestProxy builds a proxy with one identity-enabled endpoint bound to envUUID,
// ready for MCPProxyService.Delete's Thunder cleanup.
func newDeleteTestProxy(handle string, envUUID uuid.UUID) *gwmodels.MCPProxy {
	return &gwmodels.MCPProxy{
		UUID:      uuid.New(),
		Artifact:  &gwmodels.Artifact{Handle: handle},
		Endpoints: []gwmodels.MCPProxyEndpoint{identityEnabledEndpoint("primary", envUUID, uuid.Nil, true)},
	}
}

func TestMCPProxyDelete_CleansThunderResourceServers(t *testing.T) {
	envUUID := uuid.New()
	proxy := newDeleteTestProxy("gh-proxy", envUUID)

	proxyRepo := &gwrepomocks.MCPProxyRepositoryMock{
		GetByHandleFunc: func(_ context.Context, handle, _ string) (*gwmodels.MCPProxy, error) { return proxy, nil },
		DeleteTxFunc:    func(context.Context, *gorm.DB, uuid.UUID, string) error { return nil },
	}
	endpointRepo := &gwrepomocks.MCPProxyEndpointRepositoryMock{
		ListEndpointEnvironmentsByProxyFunc: func(_ context.Context, _ uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error) {
			return nil, nil
		},
	}
	scopeRepo := &gwrepomocks.MCPProxyScopeRepositoryMock{
		ListByProxyFunc: func(_ context.Context, _ uuid.UUID) ([]gwmodels.MCPProxyScope, error) {
			return []gwmodels.MCPProxyScope{{Action: "read"}, {Action: "write"}}, nil
		},
	}
	infra := &gwtest.Core{ListEnvironmentsFunc: func(_ context.Context, _ string) ([]*modkit.Environment, error) {
		return []*modkit.Environment{{Name: "env-a", ID: envUUID.String()}}, nil
	}}

	var deletedHandle string
	type removedPermission struct {
		roleID string
		req    identityv1.RolePermission
	}
	var removed []removedPermission
	envClient := &identitymocks.ClientMock{
		DeleteResourceServerFunc: func(_ context.Context, proxyHandle string) error {
			deletedHandle = proxyHandle
			return nil
		},
		ListRolesFunc: func(_ context.Context, ouID string, offset, _ int) ([]identityv1.Role, int, error) {
			assert.Equal(t, "", ouID, "role sweep must list every role in the env-Thunder, not filter by a platform OU")
			if offset > 0 {
				return nil, 1, nil
			}
			return []identityv1.Role{
				{ID: "role-1", Permissions: []identityv1.RolePermission{
					{ResourceServerID: "rs-1", Permissions: []string{"gh-proxy:read", "gh-proxy:write"}},
				}},
			}, 1, nil
		},
		RemoveRolePermissionsFunc: func(_ context.Context, roleID string, req identityv1.RolePermission) error {
			removed = append(removed, removedPermission{roleID: roleID, req: req})
			return nil
		},
	}
	resolver := &identitymocks.DirectoryMock{
		ForFunc: func(_ context.Context, ouID, envName string) (identityv1.Client, error) {
			assert.Equal(t, "org-uuid", ouID, "cleanup must resolve by ouID (orgUUID), not orgName")
			assert.Equal(t, "env-a", envName)
			return envClient, nil
		},
	}

	svc := &MCPProxyService{
		repo:              proxyRepo,
		endpointRepo:      endpointRepo,
		mcpProxyScopeRepo: scopeRepo,
		coreAPI:           infra,
		resolver:          resolver,
		logger:            discardLogger(),
		tx:                inlineTx,
	}

	err := svc.Delete(context.Background(), "org-uuid", "gh-proxy")

	assert.NoError(t, err)
	assert.Equal(t, "gh-proxy", deletedHandle)
	if assert.Len(t, removed, 2) {
		assert.Equal(t, identityv1.RolePermission{ResourceServerID: "rs-1", Permissions: []string{"gh-proxy:read"}}, removed[0].req)
		assert.Equal(t, identityv1.RolePermission{ResourceServerID: "rs-1", Permissions: []string{"gh-proxy:write"}}, removed[1].req)
	}
}

func TestMCPProxyDelete_CleanupSurvivesResolverError(t *testing.T) {
	envUUID := uuid.New()
	proxy := newDeleteTestProxy("gh-proxy", envUUID)

	proxyRepo := &gwrepomocks.MCPProxyRepositoryMock{
		GetByHandleFunc: func(_ context.Context, _, _ string) (*gwmodels.MCPProxy, error) { return proxy, nil },
		DeleteTxFunc:    func(context.Context, *gorm.DB, uuid.UUID, string) error { return nil },
	}
	endpointRepo := &gwrepomocks.MCPProxyEndpointRepositoryMock{
		ListEndpointEnvironmentsByProxyFunc: func(_ context.Context, _ uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error) {
			return nil, nil
		},
	}
	scopeRepo := &gwrepomocks.MCPProxyScopeRepositoryMock{
		ListByProxyFunc: func(_ context.Context, _ uuid.UUID) ([]gwmodels.MCPProxyScope, error) {
			return []gwmodels.MCPProxyScope{{Action: "read"}}, nil
		},
	}
	infra := &gwtest.Core{ListEnvironmentsFunc: func(_ context.Context, _ string) ([]*modkit.Environment, error) {
		return []*modkit.Environment{{Name: "env-a", ID: envUUID.String()}}, nil
	}}
	resolver := &identitymocks.DirectoryMock{
		ForFunc: func(_ context.Context, _, _ string) (identityv1.Client, error) {
			return nil, assert.AnError
		},
	}

	svc := &MCPProxyService{
		repo:              proxyRepo,
		endpointRepo:      endpointRepo,
		mcpProxyScopeRepo: scopeRepo,
		coreAPI:           infra,
		resolver:          resolver,
		logger:            discardLogger(),
		tx:                inlineTx,
	}

	err := svc.Delete(context.Background(), "org-uuid", "gh-proxy")

	assert.NoError(t, err, "Thunder cleanup is best-effort and must never fail the delete")
}

// gatewayWithPolicyManifestAndRole is gatewayWithPolicyManifest with a distinct UUID/Name
// and an explicit functionality role, so two-egress-gateway scenarios can tell the
// candidates apart (by UUID for anchoring, by Name for error messages).
func gatewayWithPolicyManifestAndRole(role string, nameVersionPairs ...string) *gwmodels.Gateway {
	gw := gatewayWithPolicyManifest(nameVersionPairs...)
	gw.UUID = uuid.New()
	gw.Name = "gateway-" + gw.UUID.String()
	gw.GatewayFunctionalityType = role
	return gw
}

func TestValidateMCPEndpointSecurity_TwoEgressGateways_AnchorsOnExistingDeployment(t *testing.T) {
	// The deployed gateway has full policy support; the other egress candidate lacks
	// mcp-authz. Environment-based selection requires every candidate to comply and
	// would therefore fail, so NoError here proves the probe anchored on the deployment.
	deployed := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	other := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1")
	gwRepo := gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{deployed, other})

	artifactUUID := uuid.New()
	depRepo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, gotArtifactUUID uuid.UUID) ([]string, error) {
			assert.Equal(t, artifactUUID, gotArtifactUUID)
			return []string{deployed.UUID.String()}, nil
		},
	}
	svc := &MCPProxyService{gatewayRepo: gwRepo, deploymentRepo: depRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}
	existingArtifactByEnv := map[string]uuid.UUID{testMCPEnvUUID: artifactUUID}

	assert.NoError(t, svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, existingArtifactByEnv))
}

// The request spells the environment UUID in upper case; the stored anchor is keyed canonically.
func TestValidateMCPEndpointSecurity_AnchorsWhateverTheEnvironmentUUIDSpelling(t *testing.T) {
	deployed := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	other := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1")
	artifactUUID := uuid.New()
	svc := &MCPProxyService{
		gatewayRepo:    gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{deployed, other}),
		deploymentRepo: deployedTo(deployed.UUID.String()),
	}
	endpoint := endpointWith(identityEnabledSecurity())
	endpoint.Environments[0].EnvironmentUUID = strings.ToUpper(testMCPEnvUUID)

	err := svc.validateMCPEndpointSecurity(context.Background(), "org1", []gwmodels.MCPProxyEndpointDTO{endpoint},
		map[string]uuid.UUID{testMCPEnvUUID: artifactUUID})

	assert.NoError(t, err, "the probe anchors on the deployed gateway, not every candidate")
}

// A stored binding that is deployed nowhere yet is settled by the gateway it names, as it is at
// deploy time, so the environment's second gateway does not make it ambiguous.
func TestValidateMCPEndpointSecurity_UndeployedBindingUsesTheNamedGateway(t *testing.T) {
	named := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	other := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1")
	svc := &MCPProxyService{
		gatewayRepo:    gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{named, other}),
		deploymentRepo: deployedTo(),
	}
	endpoint := endpointBoundToGateway(named.UUID.String())
	endpoint.Security = identityEnabledSecurity()

	err := svc.validateMCPEndpointSecurity(context.Background(), "org1", []gwmodels.MCPProxyEndpointDTO{endpoint},
		map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})

	assert.NoError(t, err)
}

// Naming another gateway than the one a deployed identity endpoint is on is the caller's error (a
// 400), as the placement check reports it, not a failure of the server.
func TestValidateMCPEndpointSecurity_MovingADeployedEndpointIsInvalidInput(t *testing.T) {
	deployed := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	other := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1", "mcp-authz", "v1")
	svc := &MCPProxyService{
		gatewayRepo:    gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{deployed, other}),
		deploymentRepo: deployedTo(deployed.UUID.String()),
	}
	endpoint := endpointBoundToGateway(other.UUID.String())
	endpoint.Security = identityEnabledSecurity()

	err := svc.validateMCPEndpointSecurity(context.Background(), "org1", []gwmodels.MCPProxyEndpointDTO{endpoint},
		map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})

	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorIs(t, err, errPlacementFixed)
}

// An endpoint an update leaves on no gateway is deployed nowhere, so its private upstream is not
// refused: the address is judged when a later update places it.
func TestValidateMCPEndpointPlacement_UnplacedEndpointKeepsAPrivateUpstream(t *testing.T) {
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, nil), nil)
	endpoint := endpointWith(nil)
	endpoint.Environments = nil

	exempt, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.New(), privateMCPUpstream,
		[]gwmodels.MCPProxyEndpointDTO{endpoint}, nil)

	require.NoError(t, err)
	assert.Empty(t, exempt)

	endpoint.Environments = []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: testMCPEnvUUID}}
	_, err = svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.New(), privateMCPUpstream,
		[]gwmodels.MCPProxyEndpointDTO{endpoint}, nil)
	assert.ErrorIs(t, err, ssrf.ErrInvalidURL, "a placed endpoint's private upstream is still checked")
}

func TestValidateMCPEndpointSecurity_TwoEgressGateways_NoDeployment_AllCandidatesCompliant(t *testing.T) {
	// No existing deployment to anchor on (create, or a genuinely new binding): this is a
	// read-only policy probe, so two egress-capable candidates must not be ambiguous —
	// both support the required policies, so validation passes.
	gwA := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	gwB := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1", "mcp-authz", "v1")
	gwRepo := gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{gwA, gwB})
	svc := &MCPProxyService{gatewayRepo: gwRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}

	assert.NoError(t, svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil))
}

func TestValidateMCPEndpointSecurity_TwoEgressGateways_NoDeployment_OneNonCompliantFails(t *testing.T) {
	// Same no-anchor situation, but one of the two candidates lacks mcp-authz. The probe
	// must fail (not silently pick the compliant one) and name the offending gateway.
	compliant := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	nonCompliant := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1")
	gwRepo := gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{compliant, nonCompliant})
	svc := &MCPProxyService{gatewayRepo: gwRepo}
	endpoints := []gwmodels.MCPProxyEndpointDTO{
		endpointWith(identityEnabledSecurity()),
	}

	err := svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), nonCompliant.Name)
}

// A binding that names its gateway is deployed only there, so a sibling gateway lacking the
// policies does not refuse Agent Identity.
func TestValidateMCPEndpointSecurity_NamedGatewayIsTheOnlyOneChecked(t *testing.T) {
	compliant := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	nonCompliant := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1")
	svc := &MCPProxyService{gatewayRepo: gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{compliant, nonCompliant})}
	endpoint := endpointBoundToGateway(compliant.UUID.String())
	endpoint.Security = identityEnabledSecurity()

	assert.NoError(t, svc.validateMCPEndpointSecurity(context.Background(), "org1", []gwmodels.MCPProxyEndpointDTO{endpoint}, nil))
}

// A named gateway that lacks the policies still refuses Agent Identity.
func TestValidateMCPEndpointSecurity_NamedNonCompliantGatewayFails(t *testing.T) {
	compliant := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleBoth, "mcp-auth", "v1", "mcp-authz", "v1")
	nonCompliant := gatewayWithPolicyManifestAndRole(gwmodels.GatewayRoleEgress, "mcp-auth", "v1")
	svc := &MCPProxyService{gatewayRepo: gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{compliant, nonCompliant})}
	endpoint := endpointBoundToGateway(nonCompliant.UUID.String())
	endpoint.Security = identityEnabledSecurity()

	err := svc.validateMCPEndpointSecurity(context.Background(), "org1", []gwmodels.MCPProxyEndpointDTO{endpoint}, nil)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Contains(t, err.Error(), nonCompliant.Name)
}

// endpointBoundToGateway builds a single-environment endpoint DTO targeting testMCPEnvUUID
// with the caller's gatewayId set (empty string leaves it unset).
func endpointBoundToGateway(gatewayID string) gwmodels.MCPProxyEndpointDTO {
	endpoint := endpointWith(nil)
	if gatewayID != "" {
		endpoint.Environments[0].GatewayID = &gatewayID
	}
	return endpoint
}

// endpointOnGateways is an endpoint as a request names it: by its gateways, no environment.
func endpointOnGateways(gatewayIDs ...string) gwmodels.MCPProxyEndpointDTO {
	endpoint := endpointWith(nil)
	endpoint.Environments = nil
	endpoint.Gateways = gatewayIDs
	return endpoint
}

// placementService wires only what validateMCPEndpointPlacement reads.
func placementService(gwRepo gwrepo.GatewayRepository, depRepo gwrepo.DeploymentRepository) *MCPProxyService {
	return &MCPProxyService{gatewayRepo: gwRepo, deploymentRepo: depRepo, logger: discardLogger()}
}

// deployedTo stubs the artifact's deployed-gateway set.
func deployedTo(gatewayIDs ...string) *gwrepomocks.DeploymentRepositoryMock {
	return &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
			return gatewayIDs, nil
		},
	}
}

// These cover the create/update pre-check that moves the four fatal placement errors ahead
// of the write. Before it, Create committed the proxy and then 400'd from the deploy step,
// so a client correcting its gatewayId and retrying the same POST hit 409 instead.
func TestValidateMCPEndpointPlacement(t *testing.T) {
	both := newGateway(t, gwmodels.GatewayRoleBoth, true)
	egress := newGateway(t, gwmodels.GatewayRoleEgress, true)
	ingress := newGateway(t, gwmodels.GatewayRoleIngress, true)

	t.Run("naming an ingress-only gateway fails before any write", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{ingress, egress}), nil)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(ingress.UUID.String())}, nil)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorIs(t, err, errInvalidEgressGateway)
	})

	t.Run("two egress candidates and no gatewayId is ambiguous", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorIs(t, err, errAmbiguousEgressGateway)
	})

	t.Run("naming a valid candidate passes", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(egress.UUID.String())}, nil)
		assert.NoError(t, err)
	})

	t.Run("moving an already-deployed binding is placement-fixed", func(t *testing.T) {
		// The update path's anchor: the environment's artifact is deployed to `both`, and the
		// caller names `egress`. Surfacing this pre-write is what the anchor argument buys.
		artifactUUID := uuid.New()
		svc := placementService(
			gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}),
			deployedTo(both.UUID.String()),
		)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(egress.UUID.String())},
			map[string]uuid.UUID{testMCPEnvUUID: artifactUUID})
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorIs(t, err, errPlacementFixed)
	})

	t.Run("redeploying to the environment's current gateway passes", func(t *testing.T) {
		artifactUUID := uuid.New()
		svc := placementService(
			gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}),
			deployedTo(both.UUID.String()),
		)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(both.UUID.String())},
			map[string]uuid.UUID{testMCPEnvUUID: artifactUUID})
		assert.NoError(t, err)
	})

	t.Run("no gateway mapped to the environment is tolerated", func(t *testing.T) {
		// Timing condition, not misconfiguration: the deploy step skips and retries later.
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, nil), nil)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.NoError(t, err)
	})

	t.Run("an unresolvable anchor skips the pre-check rather than guessing", func(t *testing.T) {
		// The anchor lookup fails, so the requested gateway cannot be judged against it.
		// Resolving without the anchor would report ambiguity for a binding the anchor may
		// well have resolved cleanly, so this must defer to the deploy step, not 400.
		depRepo := &gwrepomocks.DeploymentRepositoryMock{
			PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
				return nil, errors.New("connection refused")
			},
		}
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), depRepo)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")},
			map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})
		assert.NoError(t, err)
	})

	t.Run("a malformed environment UUID is left to endpoint validation", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		endpoint := endpointBoundToGateway("")
		endpoint.Environments[0].EnvironmentUUID = "not-a-uuid"
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream, []gwmodels.MCPProxyEndpointDTO{endpoint}, nil)
		assert.NoError(t, err)
	})
}

func TestMCPDeployErrorIsFatal_NilError(t *testing.T) {
	assert.False(t, mcpDeployErrorIsFatal(nil))
}

func TestMCPDeployErrorIsFatal_ToleratedError(t *testing.T) {
	// Only errNoGatewayForEnvironment is tolerated.
	assert.False(t, mcpDeployErrorIsFatal(errNoGatewayForEnvironment))
}

func TestMCPDeployErrorIsFatal_FatalErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"errNoEgressGatewayForEnvironment", errNoEgressGatewayForEnvironment},
		{"errAmbiguousEgressGateway", errAmbiguousEgressGateway},
		{"errInvalidEgressGateway", errInvalidEgressGateway},
		{"errPlacementFixed", errPlacementFixed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.True(t, mcpDeployErrorIsFatal(tt.err), "error %q must be fatal", tt.name)
		})
	}
}

func TestMCPDeployErrorIsFatal_JoinedErrorsMixed(t *testing.T) {
	// errors.Join of tolerated + fatal: the fatal takes precedence, returns true.
	joinedMixedErrors := errors.Join(errNoGatewayForEnvironment, errInvalidEgressGateway)
	assert.True(t, mcpDeployErrorIsFatal(joinedMixedErrors),
		"joined error with both tolerated and fatal must return true (fatal wins)")
}

func TestMCPDeployErrorIsFatal_JoinedErrorsToleratedOnly(t *testing.T) {
	// errors.Join of only tolerated errors: returns false.
	joinedToleratedOnly := errors.Join(errNoGatewayForEnvironment, errNoGatewayForEnvironment)
	assert.False(t, mcpDeployErrorIsFatal(joinedToleratedOnly),
		"joined error with only tolerated errors must return false")
}

func TestMCPDeployErrorIsFatal_UnrelatedError(t *testing.T) {
	// An error unrelated to any sentinel: returns false (not a fatal placement error).
	unrelatedErr := errors.New("some other error")
	assert.False(t, mcpDeployErrorIsFatal(unrelatedErr),
		"unrelated error must not be fatal")
}

// -----------------------------------------------------------------------------
// mapMCPProxyWriteError — maps Postgres unique-violation constraints from the
// proxy write path to friendly sentinels.
// -----------------------------------------------------------------------------

func TestMapMCPProxyWriteError_ProxyEnvSingleViolation(t *testing.T) {
	svc := &MCPProxyService{}
	err := &pgconn.PgError{Code: "23505", ConstraintName: "uq_proxy_env_single"}

	mapped := svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid")

	assert.ErrorIs(t, mapped, gwerr.ErrMCPEnvAlreadyBound)
}

func TestMapMCPProxyWriteError_EndpointEnvViolation(t *testing.T) {
	svc := &MCPProxyService{}
	err := &pgconn.PgError{Code: "23505", ConstraintName: "uq_endpoint_env"}

	mapped := svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid")

	assert.ErrorIs(t, mapped, gwerr.ErrMCPEnvAlreadyBound)
}

func TestMapMCPProxyWriteError_HandleConflictWithMCPProxy(t *testing.T) {
	svc := &MCPProxyService{
		artifactRepo: &gwrepomocks.ArtifactRepositoryMock{
			GetByHandleFunc: func(_, _ string) (*gwmodels.Artifact, error) {
				return &gwmodels.Artifact{Kind: gwmodels.KindMCPProxy}, nil
			},
		},
	}
	err := &pgconn.PgError{Code: "23505", ConstraintName: "uq_artifact_handle_ou_id"}

	mapped := svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid")

	assert.ErrorIs(t, mapped, gwerr.ErrMCPProxyExists)
}

func TestMapMCPProxyWriteError_HandleConflictWithNonMCPArtifact(t *testing.T) {
	svc := &MCPProxyService{
		artifactRepo: &gwrepomocks.ArtifactRepositoryMock{
			GetByHandleFunc: func(_, _ string) (*gwmodels.Artifact, error) {
				return &gwmodels.Artifact{Kind: gwmodels.KindLLMProvider}, nil
			},
		},
	}
	err := &pgconn.PgError{Code: "23505", ConstraintName: "uq_artifact_handle_ou_id"}

	mapped := svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid")

	// The conflicting artifact is an LLM provider, not an MCP proxy: must not
	// falsely report "MCP proxy already exists".
	assert.ErrorIs(t, mapped, gwerr.ErrArtifactExists)
	assert.NotErrorIs(t, mapped, gwerr.ErrMCPProxyExists)
}

func TestMapMCPProxyWriteError_HandleConflictLookupFailureFallsBackToMCPProxyExists(t *testing.T) {
	svc := &MCPProxyService{
		artifactRepo: &gwrepomocks.ArtifactRepositoryMock{
			GetByHandleFunc: func(_, _ string) (*gwmodels.Artifact, error) {
				return nil, gorm.ErrRecordNotFound
			},
		},
	}
	err := &pgconn.PgError{Code: "23505", ConstraintName: "uq_artifact_handle_ou_id"}

	mapped := svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid")

	assert.ErrorIs(t, mapped, gwerr.ErrMCPProxyExists)
}

func TestMapMCPProxyWriteError_NameVersionConflict(t *testing.T) {
	svc := &MCPProxyService{}
	err := &pgconn.PgError{Code: "23505", ConstraintName: "uq_artifact_name_version_ou_id"}

	mapped := svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid")

	assert.ErrorIs(t, mapped, httpx.ErrInvalidInput)
}

func TestMapMCPProxyWriteError_UnrecognizedConstraintReturnsNil(t *testing.T) {
	svc := &MCPProxyService{}
	err := &pgconn.PgError{Code: "23505", ConstraintName: "some_other_constraint"}

	assert.Nil(t, svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid"))
}

func TestMapMCPProxyWriteError_NonUniqueViolationReturnsNil(t *testing.T) {
	svc := &MCPProxyService{}
	err := &pgconn.PgError{Code: "23503", ConstraintName: "uq_proxy_env_single"}

	assert.Nil(t, svc.mapMCPProxyWriteError(err, "some-handle", "org-uuid"))
}

func TestMapMCPProxyWriteError_NonPgErrorReturnsNil(t *testing.T) {
	svc := &MCPProxyService{}
	assert.Nil(t, svc.mapMCPProxyWriteError(errors.New("plain error"), "some-handle", "org-uuid"))
}

const privateMCPUpstream = "http://10.0.0.5/mcp"

func selfHostedGateway(t *testing.T) *gwmodels.Gateway {
	t.Helper()
	gw := newGateway(t, gwmodels.GatewayRoleBoth, true)
	gw.Hosting = gwmodels.GatewayHostingSelfHosted
	return gw
}

func TestMCPPrivateUpstream_SelfHostedOnlyAccepted(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	endpoints := []gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(selfHosted.UUID.String())}
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)

	assert.NoError(t, validateMCPEndpoints(endpoints, false))
	_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, privateMCPUpstream, endpoints, nil)
	assert.NoError(t, err)
}

func TestMCPPrivateUpstream_ManagedTargetRefused(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted, managed}), nil)

	_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, privateMCPUpstream,
		[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
	assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
}

func TestMCPPrivateUpstream_UpdateAddingManagedRefused(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	otherEnv := "7b1f2f0e-0d0c-4e9a-9a53-6a0c5f1d2b11"
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(f gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			if *f.EnvironmentID == testMCPEnvUUID {
				return []*gwmodels.Gateway{selfHosted}, nil
			}
			return []*gwmodels.Gateway{managed}, nil
		},
	}
	selfHostedID := selfHosted.UUID.String()
	endpoint := endpointBoundToGateway(selfHostedID)
	endpoint.Environments = append(endpoint.Environments, gwmodels.MCPEndpointEnvironmentDTO{EnvironmentUUID: otherEnv})
	svc := placementService(repo, nil)

	_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, privateMCPUpstream, []gwmodels.MCPProxyEndpointDTO{endpoint},
		map[string]uuid.UUID{})
	assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
}

func TestMCPPrivateUpstream_UnresolvedTargetsFailClosed(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	egress := newGateway(t, gwmodels.GatewayRoleEgress, true)
	both := newGateway(t, gwmodels.GatewayRoleBoth, true)
	ctx := context.Background()

	t.Run("no gateway mapped yet", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, nil), nil)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream, []gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("anchor lookup fails", func(t *testing.T) {
		depRepo := &gwrepomocks.DeploymentRepositoryMock{
			PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
				return nil, errors.New("connection refused")
			},
		}
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), depRepo)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream, []gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(selfHosted.UUID.String())},
			map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("malformed environment id", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)
		endpoint := endpointBoundToGateway("")
		endpoint.Environments[0].EnvironmentUUID = "not-a-uuid"
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream, []gwmodels.MCPProxyEndpointDTO{endpoint}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("none named and inference is ambiguous", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream, []gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.Error(t, err)
	})

	t.Run("gateway listing fails", func(t *testing.T) {
		repo := &gwrepomocks.GatewayRepositoryMock{
			ListWithFiltersFunc: func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
				return nil, errors.New("db down")
			},
		}
		svc := placementService(repo, nil)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream, []gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(selfHosted.UUID.String())}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})
}

func TestValidateMCPEndpointPlacement_ReturnsExemptGateways(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	ctx := context.Background()

	t.Run("an endpoint only on a self-hosted gateway is exempt there", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(selfHosted.UUID.String())}, nil)
		assert.NoError(t, err)
		assert.Equal(t, map[string]uuid.UUID{testMCPEnvUUID: selfHosted.UUID}, exempt)
	})

	t.Run("an endpoint on a managed gateway is not exempt", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{managed}), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(managed.UUID.String())}, nil)
		assert.NoError(t, err)
		assert.Empty(t, exempt)

		_, err = svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(managed.UUID.String())}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("an endpoint with an unresolved environment is not exempt", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, nil), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.NoError(t, err)
		assert.Empty(t, exempt)

		_, err = svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})
}

func TestPinExemptGateways_FillsOnlyBlankGatewayIDs(t *testing.T) {
	const (
		blankEnv    = "11111111-1111-4111-8111-111111111111"
		explicitEnv = "22222222-2222-4222-8222-222222222222"
		otherEnv    = "33333333-3333-4333-8333-333333333333"
	)
	selfHosted := uuid.New()
	explicit := uuid.New().String()
	whitespace := "  "
	endpoints := []gwmodels.MCPProxyEndpointDTO{{
		ID: "primary",
		Environments: []gwmodels.MCPEndpointEnvironmentDTO{
			{EnvironmentUUID: blankEnv, GatewayID: &whitespace},
			{EnvironmentUUID: explicitEnv, GatewayID: &explicit},
			{EnvironmentUUID: otherEnv},
		},
	}}

	pinned := pinExemptGateways(endpoints, map[string]uuid.UUID{blankEnv: selfHosted, explicitEnv: selfHosted})

	envs := pinned[0].Environments
	assert.Equal(t, selfHosted.String(), *envs[0].GatewayID, "a blank gatewayId is pinned")
	assert.Equal(t, explicit, *envs[1].GatewayID, "an explicit gatewayId is kept")
	assert.Nil(t, envs[2].GatewayID, "a non-exempt environment is untouched")

	original := endpoints[0].Environments
	assert.Equal(t, "  ", *original[0].GatewayID, "the input is not mutated")
	assert.Same(t, &whitespace, original[0].GatewayID)
	assert.Nil(t, original[2].GatewayID)
}

// uuid.Parse accepts other spellings of an environment UUID, and the request body is not normalised before validation.
func TestValidateMCPEndpointPlacement_ExemptGatewaysWhateverTheEnvironmentUUIDSpelling(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	ctx := context.Background()
	upperCaseEnv := func(gatewayID string) gwmodels.MCPProxyEndpointDTO {
		endpoint := endpointBoundToGateway(gatewayID)
		endpoint.Environments[0].EnvironmentUUID = strings.ToUpper(testMCPEnvUUID)
		return endpoint
	}

	t.Run("a named self-hosted gateway is exempt under the canonical key", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{upperCaseEnv(selfHosted.UUID.String())}, nil)
		require.NoError(t, err)
		assert.Equal(t, map[string]uuid.UUID{testMCPEnvUUID: selfHosted.UUID}, exempt)
	})

	t.Run("an environment anchored on a self-hosted gateway is exempt and pinned", func(t *testing.T) {
		svc := placementService(
			gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{managed, selfHosted}),
			deployedTo(selfHosted.UUID.String()),
		)
		endpoints := []gwmodels.MCPProxyEndpointDTO{upperCaseEnv("")}

		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream, endpoints,
			map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})
		require.NoError(t, err)
		assert.Equal(t, map[string]uuid.UUID{testMCPEnvUUID: selfHosted.UUID}, exempt)

		pinned := pinExemptGateways(endpoints, exempt)
		require.NotNil(t, pinned[0].Environments[0].GatewayID)
		assert.Equal(t, selfHosted.UUID.String(), *pinned[0].Environments[0].GatewayID)
	})

	t.Run("the environment's deployed artifact still anchors it", func(t *testing.T) {
		svc := placementService(
			gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{managed, selfHosted}),
			deployedTo(managed.UUID.String()),
		)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, privateMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{upperCaseEnv(selfHosted.UUID.String())},
			map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})
		assert.ErrorIs(t, err, errPlacementFixed)
	})
}

// Validation refuses before the transaction opens, so the service needs no database: a proxy may not place an MCP
// server on a private address on a managed gateway.
func TestMCPCreate_PrivateUpstreamOnManagedGatewayStillRejected(t *testing.T) {
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	managed.OUID = "org1"
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{managed}), nil)
	svc.coreAPI = mcpServerCore(modkit.MCPServer{ID: uuid.NewString(), Handle: "weather", Upstream: modkit.Upstream{URL: privateMCPUpstream}})

	_, err := svc.Create(context.Background(), "org1", "user", &gwmodels.MCPProxyDTO{
		ID: "weather", Name: "Weather", Version: "v1.0", McpServer: strPtr("weather"),
		Endpoints: []gwmodels.MCPProxyEndpointDTO{endpointOnGateways(managed.Name)},
	})

	assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
}

// A proxy names the MCP server it fronts, which must exist.
func TestMCPCreate_NeedsAKnownMCPServer(t *testing.T) {
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	managed.OUID = "org1"
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{managed}), nil)
	svc.coreAPI = mcpServerCore()
	for name, server := range map[string]*string{"none": nil, "blank": strPtr(" "), "unknown": strPtr("ghost")} {
		_, err := svc.Create(context.Background(), "org1", "user", &gwmodels.MCPProxyDTO{
			ID: "weather", Name: "Weather", Version: "v1.0", McpServer: server,
			Endpoints: []gwmodels.MCPProxyEndpointDTO{endpointOnGateways(managed.Name)},
		})
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, name)
	}
}

// mcpServerCore is a core that has the MCP servers servers and no other resource.
func mcpServerCore(servers ...modkit.MCPServer) *gwtest.Core {
	core := &gwtest.Core{}
	for _, server := range servers {
		core.AddMCPServer("org1", server, "")
	}
	return core
}

// A stock self-hosted gateway has no ThunderKeyManager, so an identity-mode proxy there would
// mint tokens that every call 401s on. The save refuses it; apiKey and security off stay allowed.
func TestValidateMCPEndpointPlacement_RefusesIdentityOnSelfHosted(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	apiKeySecurity := &gwmodels.SecurityConfig{Enabled: boolPtr(true), APIKey: &gwmodels.APIKeySecurity{Enabled: boolPtr(true)}}
	securityOff := &gwmodels.SecurityConfig{Enabled: boolPtr(false)}
	existingProxy := uuid.New()

	tests := []struct {
		name        string
		gateways    []*gwmodels.Gateway
		gatewayID   string
		security    *gwmodels.SecurityConfig
		proxyUUID   uuid.UUID
		existing    map[string]uuid.UUID
		deployRepo  *gwrepomocks.DeploymentRepositoryMock
		wantRefusal bool
	}{
		{
			name: "identity on create naming a self-hosted gateway", gateways: []*gwmodels.Gateway{selfHosted, managed},
			gatewayID: selfHosted.UUID.String(), security: identityEnabledSecurity(), proxyUUID: uuid.Nil, wantRefusal: true,
		},
		{
			name: "identity on update adding an environment on a self-hosted gateway", gateways: []*gwmodels.Gateway{selfHosted, managed},
			gatewayID: selfHosted.UUID.String(), security: identityEnabledSecurity(), proxyUUID: existingProxy,
			existing: map[string]uuid.UUID{}, wantRefusal: true,
		},
		{
			name: "existing environment anchored on a self-hosted gateway switching to identity", gateways: []*gwmodels.Gateway{selfHosted, managed},
			security: identityEnabledSecurity(), proxyUUID: existingProxy,
			existing: map[string]uuid.UUID{testMCPEnvUUID: uuid.New()}, deployRepo: deployedTo(selfHosted.UUID.String()), wantRefusal: true,
		},
		{
			name: "identity on a managed gateway", gateways: []*gwmodels.Gateway{selfHosted, managed},
			gatewayID: managed.UUID.String(), security: identityEnabledSecurity(), proxyUUID: uuid.Nil,
		},
		{
			name: "apiKey on a self-hosted gateway", gateways: []*gwmodels.Gateway{selfHosted},
			gatewayID: selfHosted.UUID.String(), security: apiKeySecurity, proxyUUID: uuid.Nil,
		},
		{
			name: "security off on a self-hosted gateway", gateways: []*gwmodels.Gateway{selfHosted},
			gatewayID: selfHosted.UUID.String(), security: securityOff, proxyUUID: uuid.Nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoint := endpointBoundToGateway(tt.gatewayID)
			endpoint.Security = tt.security
			var depRepo gwrepo.DeploymentRepository
			if tt.deployRepo != nil {
				depRepo = tt.deployRepo
			}
			svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, tt.gateways), depRepo)

			_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", tt.proxyUUID, publicMCPUpstream,
				[]gwmodels.MCPProxyEndpointDTO{endpoint}, tt.existing)

			if !tt.wantRefusal {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.ErrorIs(t, err, errMCPIdentityOnSelfHostedGateway)
			assert.ErrorContains(t, err, "Agent Identity")
			assert.ErrorContains(t, err, selfHosted.Name)
		})
	}
}
