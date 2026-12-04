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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// endpointWith builds a single-environment endpoint DTO targeting testMCPEnvUUID with the
// given upstream URL and security.
func endpointWith(url string, security *gwmodels.SecurityConfig) gwmodels.MCPProxyEndpointDTO {
	var upstream gwmodels.UpstreamConfig
	if url != "" {
		upstream.Main = &gwmodels.UpstreamEndpoint{URL: url}
	}
	return gwmodels.MCPProxyEndpointDTO{
		ID:           "primary",
		Upstream:     upstream,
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
		endpointWith("https://93.184.216.34", &gwmodels.SecurityConfig{
			Enabled:  boolPtr(true),
			APIKey:   &gwmodels.APIKeySecurity{Enabled: boolPtr(true)},
			Identity: &gwmodels.IdentitySecurity{Enabled: boolPtr(true)},
		}),
	}
	err := validateMCPEndpoints(endpoints, false)
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

func TestValidateMCPEndpoints_RejectsDuplicateEnvironmentAcrossEndpoints(t *testing.T) {
	first := endpointWith("https://93.184.216.34", nil)
	first.ID = "primary"
	second := endpointWith("https://93.184.216.35", nil)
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
	}
	assert.NoError(t, svc.validateMCPEndpointSecurity(context.Background(), "org1", endpoints, nil))
}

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
		DeleteFunc:      func(_ context.Context, _ *gorm.DB, _, _ string) error { return nil },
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
		DeleteFunc:      func(_ context.Context, _ *gorm.DB, _, _ string) error { return nil },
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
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
	endpoint := endpointWith("https://93.184.216.34", identityEnabledSecurity())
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
	endpoint := endpointWith("http://10.0.0.5/mcp", nil)
	endpoint.Environments = nil

	exempt, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.New(),
		[]gwmodels.MCPProxyEndpointDTO{endpoint}, nil)

	require.NoError(t, err)
	assert.Empty(t, exempt)

	endpoint.Environments = []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: testMCPEnvUUID}}
	_, err = svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.New(),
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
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
		endpointWith("https://93.184.216.34", identityEnabledSecurity()),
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
	endpoint := endpointWith("https://93.184.216.34", nil)
	if gatewayID != "" {
		endpoint.Environments[0].GatewayID = &gatewayID
	}
	return endpoint
}

// endpointOnGateways is an endpoint as a request names it: by its gateways, no environment.
func endpointOnGateways(gatewayIDs ...string) gwmodels.MCPProxyEndpointDTO {
	endpoint := endpointWith("https://93.184.216.34", nil)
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
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(ingress.UUID.String())}, nil)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorIs(t, err, errInvalidEgressGateway)
	})

	t.Run("two egress candidates and no gatewayId is ambiguous", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorIs(t, err, errAmbiguousEgressGateway)
	})

	t.Run("naming a valid candidate passes", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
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
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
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
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(both.UUID.String())},
			map[string]uuid.UUID{testMCPEnvUUID: artifactUUID})
		assert.NoError(t, err)
	})

	t.Run("no gateway mapped to the environment is tolerated", func(t *testing.T) {
		// Timing condition, not misconfiguration: the deploy step skips and retries later.
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, nil), nil)
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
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
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")},
			map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})
		assert.NoError(t, err)
	})

	t.Run("a malformed environment UUID is left to endpoint validation", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		endpoint := endpointBoundToGateway("")
		endpoint.Environments[0].EnvironmentUUID = "not-a-uuid"
		_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, []gwmodels.MCPProxyEndpointDTO{endpoint}, nil)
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

// TestSanitizeMCPUpstreamAuthForResponse_StripsSecretRef pins the sanitizer to the
// contract its caller documents. SecretRef holds the AES-256-GCM ciphertext of the
// upstream credential and is not declared on the spec's UpstreamAuth, so leaving it
// populated shipped that ciphertext to every caller with MCP proxy read permission.
func TestSanitizeMCPUpstreamAuthForResponse_StripsSecretRef(t *testing.T) {
	sanitized := sanitizeMCPUpstreamAuthForResponse(&gwmodels.UpstreamAuth{
		Type:      strPtr("api-key"),
		Header:    strPtr("Authorization"),
		Value:     strPtr("plaintext-upstream-key"),
		SecretRef: strPtr("BASE64-AES-GCM-CIPHERTEXT"),
	})

	assert.Nil(t, sanitized.Value)
	assert.Nil(t, sanitized.SecretRef)
	assert.Equal(t, "api-key", *sanitized.Type)
	assert.Equal(t, "Authorization", *sanitized.Header)
}

// TestSanitizeMCPUpstreamAuthForResponse_LeavesCallerIntact guards the copy: the
// sanitizer runs on the persisted configuration, which the write path still needs.
func TestSanitizeMCPUpstreamAuthForResponse_LeavesCallerIntact(t *testing.T) {
	auth := &gwmodels.UpstreamAuth{
		Type:      strPtr("api-key"),
		SecretRef: strPtr("BASE64-AES-GCM-CIPHERTEXT"),
	}

	sanitizeMCPUpstreamAuthForResponse(auth)

	assert.NotNil(t, auth.SecretRef)
	assert.Equal(t, "BASE64-AES-GCM-CIPHERTEXT", *auth.SecretRef)
}

// TestBuildMCPEndpointDTOsForResponse_StripsUpstreamCredentials exercises the path
// the proxy handlers actually serialize, not just the sanitizer in isolation.
func TestBuildMCPEndpointDTOsForResponse_StripsUpstreamCredentials(t *testing.T) {
	dtos := buildMCPEndpointDTOsForResponse([]gwmodels.MCPProxyEndpoint{
		{
			Handle: "primary",
			Name:   "Primary",
			Configuration: gwmodels.MCPEndpointConfig{
				Upstream: &gwmodels.UpstreamEndpoint{
					URL: "https://upstream.example",
					Auth: &gwmodels.UpstreamAuth{
						Type:      strPtr("api-key"),
						SecretRef: strPtr("BASE64-AES-GCM-CIPHERTEXT"),
					},
				},
			},
		},
	})

	assert.Len(t, dtos, 1)
	assert.Nil(t, dtos[0].Upstream.Main.Auth.Value)
	assert.Nil(t, dtos[0].Upstream.Main.Auth.SecretRef)
}

// mcpTestRequest is the part of a JSON-RPC request the fake MCP servers look at.
type mcpTestRequest struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params struct {
		Meta map[string]interface{} `json:"_meta"`
	} `json:"params"`
}

func decodeMCPTestRequest(r *http.Request) mcpTestRequest {
	var req mcpTestRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	return req
}

// fetchFromTestMCPServer runs fetch-server-info against a fake MCP server.
func fetchFromTestMCPServer(t *testing.T, server http.Handler) (*gwmodels.MCPServerInfoFetchResponse, error) {
	t.Helper()
	srv := httptest.NewServer(server)
	t.Cleanup(srv.Close)
	// The real client refuses localhost (SSRF guard), so use the test server's own client.
	svc := &MCPProxyService{client: srv.Client(), logger: discardLogger()}
	return svc.fetchMCPServerInfo(context.Background(), srv.URL, "", "")
}

// oldMCPServerForTest is a fake old MCP server (2025-xx). It refuses server/discover the way the
// Go SDK v1.5 does, and answers initialize and tools/list. It records what it received.
type oldMCPServerForTest struct {
	// refuseDiscoverInJSONRPC makes it refuse server/discover with HTTP 200 and a JSON-RPC
	// "Method not found" error, the other way an old server can refuse.
	refuseDiscoverInJSONRPC bool
	// discoverStatus and discoverBody, when set, make it answer server/discover with that HTTP
	// status and body instead.
	discoverStatus int
	discoverBody   string

	methods        []string // the JSON-RPC method of each request, in order
	discoverHeader http.Header
	discoverMeta   map[string]interface{}
}

func (f *oldMCPServerForTest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := decodeMCPTestRequest(r)
	f.methods = append(f.methods, req.Method)

	switch req.Method {
	case "server/discover":
		f.discoverHeader = r.Header.Clone()
		f.discoverMeta = req.Params.Meta
		if f.discoverStatus != 0 {
			w.WriteHeader(f.discoverStatus)
			_, _ = w.Write([]byte(f.discoverBody))
			return
		}
		if f.refuseDiscoverInJSONRPC {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32601,"message":"Method not found"}}`, req.ID)
			return
		}
		http.Error(w, "Bad Request: Unsupported protocol version", http.StatusBadRequest)
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "session-1")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"old-server"}}}`, req.ID)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"greet_old"}]}}`, req.ID)
	default:
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID)
	}
}

// Agent Manager asks server/discover first, in the MCP 2026-07-28 format. A server before
// 2026-07-28 refuses it with an HTTP error, and the fetch carries on with initialize.
func TestFetchMCPServerInfo_AsksServerDiscoverFirst(t *testing.T) {
	fake := &oldMCPServerForTest{}
	resp, err := fetchFromTestMCPServer(t, fake)

	// The old server refused server/discover, but the fetch still works the old way.
	assert.NoError(t, err)
	if assert.NotNil(t, resp.Tools) {
		assert.Equal(t, "greet_old", (*resp.Tools)[0]["name"])
	}

	// server/discover is sent first, then the old flow.
	wantOrder := []string{
		"server/discover",
		"initialize", "notifications/initialized",
		"tools/list", "prompts/list", "resources/list",
	}
	assert.Equal(t, wantOrder, fake.methods)

	// server/discover uses the new format: headers and params._meta.
	assert.Equal(t, "2026-07-28", fake.discoverHeader.Get("MCP-Protocol-Version"))
	assert.Equal(t, "server/discover", fake.discoverHeader.Get("Mcp-Method"))
	assert.Equal(t, "2026-07-28", fake.discoverMeta["io.modelcontextprotocol/protocolVersion"])
	assert.NotNil(t, fake.discoverMeta["io.modelcontextprotocol/clientInfo"])
	assert.NotNil(t, fake.discoverMeta["io.modelcontextprotocol/clientCapabilities"])
}

// A server before MCP 2026-07-28 can also refuse server/discover with HTTP 200 and a JSON-RPC
// error. That still counts as a refusal, so Agent Manager connects with initialize.
func TestFetchMCPServerInfo_OldServerRefusesDiscoverInJSONRPC(t *testing.T) {
	fake := &oldMCPServerForTest{refuseDiscoverInJSONRPC: true}
	resp, err := fetchFromTestMCPServer(t, fake)

	assert.NoError(t, err)
	if assert.NotNil(t, resp.Tools) {
		assert.Equal(t, "greet_old", (*resp.Tools)[0]["name"])
	}
	assert.Equal(t, []string{"server/discover", "initialize"}, fake.methods[:2])
}

// newMCPServerForTest is a fake new MCP server (2026-07-28 only). It answers server/discover,
// refuses initialize (new servers don't have it), and is strict: it refuses any request that
// lacks the new format (params._meta and the MCP-Protocol-Version and Mcp-Method headers).
// It records what it received.
type newMCPServerForTest struct {
	methods    []string // the JSON-RPC method of each request, in order
	sessionIDs []string // the Mcp-Session-Id header of each request, in order
}

func (f *newMCPServerForTest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := decodeMCPTestRequest(r)
	f.methods = append(f.methods, req.Method)
	f.sessionIDs = append(f.sessionIDs, r.Header.Get("Mcp-Session-Id"))

	hasNewFormat := r.Header.Get("MCP-Protocol-Version") == "2026-07-28" &&
		r.Header.Get("Mcp-Method") == req.Method &&
		req.Params.Meta["io.modelcontextprotocol/protocolVersion"] == "2026-07-28"
	if !hasNewFormat {
		http.Error(w, "Bad Request: missing MCP 2026-07-28 headers or _meta", http.StatusBadRequest)
		return
	}

	switch req.Method {
	case "server/discover":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"supportedVersions":["2026-07-28"],"capabilities":{"tools":{}},`+
			`"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"new-server","version":"1.0.0"}}}}`, req.ID)
	case "tools/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete","tools":[{"name":"greet_new"}]}}`, req.ID)
	case "prompts/list", "resources/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete"}}`, req.ID)
	default:
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32601,"message":"Method not found"}}`, req.ID)
	}
}

// A server that answers server/discover speaks MCP 2026-07-28. Agent Manager never sends it
// initialize, and lists its tools, prompts and resources in the 2026-07-28 format: params._meta
// and the MCP-Protocol-Version and Mcp-Method headers on every request, and no session.
func TestFetchMCPServerInfo_NewServerListsToolsTheNewWay(t *testing.T) {
	fake := &newMCPServerForTest{}
	resp, err := fetchFromTestMCPServer(t, fake)

	assert.NoError(t, err)
	if assert.NotNil(t, resp.Tools) {
		assert.Equal(t, "greet_new", (*resp.Tools)[0]["name"])
	}
	// The server's name comes from the server/discover answer.
	if assert.NotNil(t, resp.ServerInfo) {
		assert.Equal(t, "new-server", (*resp.ServerInfo)["name"])
	}
	// No initialize, and no notifications/initialized: straight from discover to the lists.
	assert.Equal(t, []string{"server/discover", "tools/list", "prompts/list", "resources/list"}, fake.methods)
	// No session on any request.
	assert.Equal(t, []string{"", "", "", ""}, fake.sessionIDs)
}

// MCP versions are dates, so the check compares dates. An empty version counts as old.
func TestMCPVersionNeedsInitialize(t *testing.T) {
	assert.True(t, mcpVersionNeedsInitialize("2025-06-18"))
	assert.True(t, mcpVersionNeedsInitialize("2025-11-25"))
	assert.False(t, mcpVersionNeedsInitialize("2026-07-28"))
	assert.False(t, mcpVersionNeedsInitialize("2027-01-01"))
	assert.True(t, mcpVersionNeedsInitialize(""))
}

// When server/discover fails, Agent Manager tries initialize only if the server refused the
// method. Credential, rate-limit and server problems are reported instead: initialize would
// fail the same way and hide the real error.
func TestFetchMCPServerInfo_WhenToFallBackToInitialize(t *testing.T) {
	jsonRPCError := `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`
	tests := []struct {
		name           string
		discoverStatus int
		discoverBody   string
		wantFallBack   bool
		wantErrorIs    error // checked only when not falling back; nil means any error
	}{
		{name: "404 refuses the method", discoverStatus: 404, discoverBody: "not found", wantFallBack: true},
		{name: "405 refuses the method", discoverStatus: 405, discoverBody: "method not allowed", wantFallBack: true},
		{name: "500 with a JSON-RPC error refuses the method", discoverStatus: 500, discoverBody: jsonRPCError, wantFallBack: true},
		{name: "400 with an old server's own JSON-RPC error refuses the method", discoverStatus: 400, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Bad Request: Server not initialized"}}`, wantFallBack: true},
		{name: "400 unsupported protocol version (-32022) is reported", discoverStatus: 400, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"supported":["2027-03-01"],"requested":"2026-07-28"}}}`},
		{name: "400 header mismatch (-32020) is reported", discoverStatus: 400, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"Header mismatch"}}`},
		{name: "401 is reported", discoverStatus: 401, discoverBody: "unauthorized", wantErrorIs: gwerr.ErrMCPServerUnauthorized},
		{name: "403 is reported", discoverStatus: 403, discoverBody: "forbidden"},
		{name: "429 is reported", discoverStatus: 429, discoverBody: "slow down"},
		{name: "500 without JSON-RPC is reported", discoverStatus: 500, discoverBody: "internal error"},
		{name: "200 that is not JSON-RPC is reported", discoverStatus: 200, discoverBody: "<html>sign in</html>"},
		{name: "200 with Method not found (-32601) refuses the method", discoverStatus: 200, discoverBody: jsonRPCError, wantFallBack: true},
		{name: "200 unsupported protocol version (-32022) is reported", discoverStatus: 200, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"supported":["2027-03-01"],"requested":"2026-07-28"}}}`},
		{name: "200 header mismatch (-32020) is reported", discoverStatus: 200, discoverBody: `{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"Header mismatch"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &oldMCPServerForTest{discoverStatus: tt.discoverStatus, discoverBody: tt.discoverBody}
			resp, err := fetchFromTestMCPServer(t, fake)

			if tt.wantFallBack {
				assert.NoError(t, err)
				assert.Equal(t, []string{"server/discover", "initialize"}, fake.methods[:2])
				if assert.NotNil(t, resp.Tools) {
					assert.Equal(t, "greet_old", (*resp.Tools)[0]["name"])
				}
				return
			}
			assert.Error(t, err)
			if tt.wantErrorIs != nil {
				assert.ErrorIs(t, err, tt.wantErrorIs)
			}
			assert.Equal(t, []string{"server/discover"}, fake.methods, "initialize must not be sent")
		})
	}
}

// A server that can't be reached is reported as unreachable, without trying initialize.
func TestFetchMCPServerInfo_UnreachableServerIsReported(t *testing.T) {
	srv := httptest.NewServer(&oldMCPServerForTest{})
	client := srv.Client()
	srv.Close() // nothing listens on the URL any more

	svc := &MCPProxyService{client: client, logger: discardLogger()}
	_, err := svc.fetchMCPServerInfo(context.Background(), srv.URL, "", "")

	assert.ErrorIs(t, err, gwerr.ErrURLUnreachable)
}

// slowListsMCPServerForTest answers server/discover like a new server, then holds every list
// request until the client gives up (or two seconds pass, so the test server can always close).
type slowListsMCPServerForTest struct{ newMCPServerForTest }

func (f *slowListsMCPServerForTest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Mcp-Method") != "server/discover" {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
		return
	}
	f.newMCPServerForTest.ServeHTTP(w, r)
}

// A probe cut off by its deadline while listing is an error, not a partial success.
func TestFetchMCPServerInfo_DeadlineDuringListsIsAnError(t *testing.T) {
	srv := httptest.NewServer(&slowListsMCPServerForTest{})
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	svc := &MCPProxyService{client: srv.Client(), logger: discardLogger()}
	resp, err := svc.fetchMCPServerInfo(ctx, srv.URL, "", "")

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, gwerr.ErrURLUnreachable)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

// A probe the caller cancels is not reported as an unreachable server.
func TestFetchMCPServerInfo_CancelDuringListsIsNotUnreachable(t *testing.T) {
	srv := httptest.NewServer(&slowListsMCPServerForTest{})
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	svc := &MCPProxyService{client: srv.Client(), logger: discardLogger()}
	resp, err := svc.fetchMCPServerInfo(ctx, srv.URL, "", "")

	assert.Nil(t, resp)
	assert.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, gwerr.ErrURLUnreachable)
}

// The status error keeps the text it had before it became a type.
func TestMCPHTTPStatusError_KeepsOldText(t *testing.T) {
	err := &mcpHTTPStatusError{StatusCode: 403, Body: "forbidden"}
	assert.Equal(t, "request failed with status 403: forbidden", err.Error())
}

func TestChooseMCPVersion(t *testing.T) {
	tests := []struct {
		name           string
		serverVersions []string
		want           string
	}{
		{name: "highest shared version", serverVersions: []string{"2025-11-25", "2026-07-28"}, want: "2026-07-28"},
		{name: "only versions before 2026-07-28", serverVersions: []string{"2025-06-18", "2025-11-25"}, want: "2025-11-25"},
		{name: "versions Agent Manager doesn't support are skipped", serverVersions: []string{"2027-03-01", "2026-07-28"}, want: "2026-07-28"},
		{name: "empty list: none", serverVersions: []string{}, want: ""},
		{name: "no version in common: none", serverVersions: []string{"2027-03-01"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, chooseMCPVersion(tt.serverVersions))
		})
	}
}

// A server can answer server/discover yet give no 2026-07-28 or later version Agent Manager
// supports. Like the Go MCP SDK's client, Agent Manager then connects with initialize.
func TestFetchMCPServerInfo_DiscoverAnsweredButInitializeStillNeeded(t *testing.T) {
	tests := []struct {
		name              string
		supportedVersions string
	}{
		{name: "only versions before 2026-07-28", supportedVersions: `["2025-11-25","2025-06-18"]`},
		{name: "empty list", supportedVersions: `[]`},
		{name: "no version in common", supportedVersions: `["2027-03-01"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &oldMCPServerForTest{
				discoverStatus: 200,
				discoverBody:   `{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":` + tt.supportedVersions + `}}`,
			}
			resp, err := fetchFromTestMCPServer(t, fake)

			assert.NoError(t, err)
			if assert.NotNil(t, resp.Tools) {
				assert.Equal(t, "greet_old", (*resp.Tools)[0]["name"])
			}
			assert.Equal(t, []string{"server/discover", "initialize"}, fake.methods[:2])
		})
	}
}

// The fetch response reports which MCP versions the server supports, so the proxy can be
// configured with them.
func TestFetchMCPServerInfo_ReportsSupportedVersions(t *testing.T) {
	tests := []struct {
		name   string
		server http.Handler
		want   *[]string
	}{
		{
			name:   "server before 2026-07-28: the version initialize agreed on",
			server: &oldMCPServerForTest{},
			want:   &[]string{"2025-06-18"},
		},
		{
			name:   "server on 2026-07-28: the versions server/discover reported",
			server: &newMCPServerForTest{},
			want:   &[]string{"2026-07-28"},
		},
		{
			name: "server/discover answered with only earlier versions: that list, not just initialize's one",
			server: &oldMCPServerForTest{
				discoverStatus: 200,
				discoverBody:   `{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":["2025-11-25","2025-06-18"]}}`,
			},
			want: &[]string{"2025-11-25", "2025-06-18"},
		},
		{
			name: "server/discover answered with an empty list: the version initialize agreed on",
			server: &oldMCPServerForTest{
				discoverStatus: 200,
				discoverBody:   `{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":[]}}`,
			},
			want: &[]string{"2025-06-18"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := fetchFromTestMCPServer(t, tt.server)

			assert.NoError(t, err)
			assert.Equal(t, tt.want, resp.SupportedVersions)
		})
	}
}

// Only values shaped like an MCP version (a date) are reported; none left means no field.
func TestObtainValidMCPVersionsFromServer(t *testing.T) {
	assert.Equal(t, &[]string{"2026-07-28", "2025-06-18"},
		obtainValidMCPVersionsFromServer([]string{"2026-07-28", "latest", "", "2025-06-18", "2026-7-28", "2025-13-45", "2025-06-31"}))
	assert.Nil(t, obtainValidMCPVersionsFromServer([]string{"latest"}))
	assert.Nil(t, obtainValidMCPVersionsFromServer(nil))
}

func TestValidateMCPSpecVersionsInRequest(t *testing.T) {
	endpointWith := func(versions *[]string) []gwmodels.MCPProxyEndpointDTO {
		return []gwmodels.MCPProxyEndpointDTO{{ID: "dev", McpSpecVersions: versions}}
	}
	tests := []struct {
		name           string
		mcpSpecVersion *string
		endpoints      []gwmodels.MCPProxyEndpointDTO
		wantErr        bool
	}{
		{name: "nothing set"},
		{name: "only the proxy's version", mcpSpecVersion: strPtr("2025-06-18")},
		{name: "an endpoint's list", endpoints: endpointWith(&[]string{"2026-07-28", "2025-11-25"})},
		{name: "the proxy's version and an endpoint's list", mcpSpecVersion: strPtr("2025-06-18"), endpoints: endpointWith(&[]string{"2026-07-28"})},
		{name: "an endpoint's empty list", endpoints: endpointWith(&[]string{}), wantErr: true},
		{name: "an endpoint value that isn't a date", endpoints: endpointWith(&[]string{"2026-07-28", "latest"}), wantErr: true},
		{name: "an endpoint value that isn't a real date", endpoints: endpointWith(&[]string{"2025-06-31"}), wantErr: true},
		{name: "a proxy version that isn't a real date", mcpSpecVersion: strPtr("2025-13-45"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMCPSpecVersionsInRequest(tt.mcpSpecVersion, tt.endpoints)
			if tt.wantErr {
				assert.ErrorIs(t, err, httpx.ErrInvalidInput)
				return
			}
			assert.NoError(t, err)
		})
	}
}

// A gateway artifact deploys its endpoint's own list; an endpoint without one (saved before
// endpoints had lists, or a project proxy's) deploys the proxy's single version.
func TestObtainStoredMCPSpecVersions(t *testing.T) {
	assert.Equal(t, &[]string{"2026-07-28", "2025-11-25"},
		obtainStoredMCPSpecVersions(gwmodels.MCPProxyConfig{SpecVersion: "2025-06-18", SpecVersions: []string{"2026-07-28", "2025-11-25"}}))
	assert.Equal(t, &[]string{"2025-06-18"},
		obtainStoredMCPSpecVersions(gwmodels.MCPProxyConfig{SpecVersion: "2025-06-18"}))
	assert.Nil(t, obtainStoredMCPSpecVersions(gwmodels.MCPProxyConfig{}))
}

// The proxy returns its single mcpSpecVersion, as before; each endpoint returns its own list.
func TestConvertModelMCPProxy_ReturnsMCPSpecVersions(t *testing.T) {
	proxy := &gwmodels.MCPProxy{
		Configuration: gwmodels.MCPProxyConfig{SpecVersion: "2025-06-18"},
		Endpoints: []gwmodels.MCPProxyEndpoint{
			{Handle: "dev", Configuration: gwmodels.MCPEndpointConfig{SpecVersions: []string{"2026-07-28"}}},
			{Handle: "prod"},
		},
	}

	got := convertModelMCPProxyToSpec(proxy)

	assert.Equal(t, strPtr("2025-06-18"), got.McpSpecVersion)
	assert.Equal(t, strPtr("2025-06-18"), convertModelMCPProxyToListItem(proxy).McpSpecVersion)
	assert.Equal(t, &[]string{"2026-07-28"}, got.Endpoints[0].McpSpecVersions)
	assert.Nil(t, got.Endpoints[1].McpSpecVersions, "an endpoint without its own list returns none")
}

// The console edits a proxy by sending back what GET returned, with its changes. That must pass
// the version check.
func TestConvertModelMCPProxy_ResponseSentBackPassesVersionCheck(t *testing.T) {
	got := convertModelMCPProxyToSpec(&gwmodels.MCPProxy{
		Configuration: gwmodels.MCPProxyConfig{SpecVersion: "2025-06-18"},
		Endpoints: []gwmodels.MCPProxyEndpoint{
			{Handle: "dev", Configuration: gwmodels.MCPEndpointConfig{SpecVersions: []string{"2026-07-28"}}},
		},
	})

	assert.NoError(t, validateMCPSpecVersionsInRequest(got.McpSpecVersion, got.Endpoints))
}

// Each endpoint's list is saved with that endpoint; an endpoint sent without one saves none.
func TestBuildMCPEndpointsForStorage_SavesEachEndpointsVersions(t *testing.T) {
	svc := &MCPProxyService{logger: discardLogger()}

	stored, err := svc.buildMCPEndpointsForStorage([]gwmodels.MCPProxyEndpointDTO{
		{ID: "dev", McpSpecVersions: &[]string{"2026-07-28"}},
		{ID: "prod"},
	}, nil)

	require.NoError(t, err)
	assert.Equal(t, []string{"2026-07-28"}, stored[0].config.SpecVersions)
	assert.Nil(t, stored[1].config.SpecVersions)
}

const privateMCPUpstream = "http://10.0.0.5/mcp"

func selfHostedGateway(t *testing.T) *gwmodels.Gateway {
	t.Helper()
	gw := newGateway(t, gwmodels.GatewayRoleBoth, true)
	gw.Hosting = gwmodels.GatewayHostingSelfHosted
	return gw
}

func privateUpstreamEndpoint(gatewayID string) gwmodels.MCPProxyEndpointDTO {
	endpoint := endpointBoundToGateway(gatewayID)
	endpoint.Upstream.Main.URL = privateMCPUpstream
	return endpoint
}

func TestMCPPrivateUpstream_SelfHostedOnlyAccepted(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	endpoints := []gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint(selfHosted.UUID.String())}
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)

	assert.NoError(t, validateMCPEndpoints(endpoints, false))
	_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, endpoints, nil)
	assert.NoError(t, err)
}

func TestMCPUpstream_ShapeCheckedOnSelfHosted(t *testing.T) {
	for _, upstream := range []string{"ftp://10.0.0.5/mcp", "http://user:pw@10.0.0.5/mcp", "http:///mcp", "not a url", "http://10.0.0.5:0/mcp", "http://10.0.0.5:70000/mcp"} {
		endpoint := privateUpstreamEndpoint("")
		endpoint.Upstream.Main.URL = upstream
		err := validateMCPEndpoints([]gwmodels.MCPProxyEndpointDTO{endpoint}, false)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL, "upstream %q", upstream)
	}
}

func TestMCPPrivateUpstream_ManagedTargetRefused(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted, managed}), nil)

	_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil,
		[]gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint("")}, nil)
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
	endpoint := privateUpstreamEndpoint(selfHostedID)
	endpoint.Environments = append(endpoint.Environments, gwmodels.MCPEndpointEnvironmentDTO{EnvironmentUUID: otherEnv})
	svc := placementService(repo, nil)

	_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, []gwmodels.MCPProxyEndpointDTO{endpoint},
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
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, []gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint("")}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("anchor lookup fails", func(t *testing.T) {
		depRepo := &gwrepomocks.DeploymentRepositoryMock{
			PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
				return nil, errors.New("connection refused")
			},
		}
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), depRepo)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, []gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint(selfHosted.UUID.String())},
			map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("malformed environment id", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)
		endpoint := privateUpstreamEndpoint("")
		endpoint.Environments[0].EnvironmentUUID = "not-a-uuid"
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, []gwmodels.MCPProxyEndpointDTO{endpoint}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("none named and inference is ambiguous", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{both, egress}), nil)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, []gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint("")}, nil)
		assert.Error(t, err)
	})

	t.Run("gateway listing fails", func(t *testing.T) {
		repo := &gwrepomocks.GatewayRepositoryMock{
			ListWithFiltersFunc: func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
				return nil, errors.New("db down")
			},
		}
		svc := placementService(repo, nil)
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, []gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint(selfHosted.UUID.String())}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})
}

func TestValidateMCPEndpointPlacement_ReturnsExemptGateways(t *testing.T) {
	selfHosted := selfHostedGateway(t)
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	ctx := context.Background()

	t.Run("an endpoint only on a self-hosted gateway is exempt there", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint(selfHosted.UUID.String())}, nil)
		assert.NoError(t, err)
		assert.Equal(t, map[string]uuid.UUID{testMCPEnvUUID: selfHosted.UUID}, exempt)
	})

	t.Run("an endpoint on a managed gateway is not exempt", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{managed}), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(managed.UUID.String())}, nil)
		assert.NoError(t, err)
		assert.Empty(t, exempt)

		_, err = svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint(managed.UUID.String())}, nil)
		assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
	})

	t.Run("an endpoint with an unresolved environment is not exempt", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, nil), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway("")}, nil)
		assert.NoError(t, err)
		assert.Empty(t, exempt)

		_, err = svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{privateUpstreamEndpoint("")}, nil)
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
		endpoint := privateUpstreamEndpoint(gatewayID)
		endpoint.Environments[0].EnvironmentUUID = strings.ToUpper(testMCPEnvUUID)
		return endpoint
	}

	t.Run("a named self-hosted gateway is exempt under the canonical key", func(t *testing.T) {
		svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{selfHosted}), nil)
		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil,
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

		exempt, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil, endpoints,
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
		_, err := svc.validateMCPEndpointPlacement(ctx, "org1", uuid.Nil,
			[]gwmodels.MCPProxyEndpointDTO{upperCaseEnv(selfHosted.UUID.String())},
			map[string]uuid.UUID{testMCPEnvUUID: uuid.New()})
		assert.ErrorIs(t, err, errPlacementFixed)
	})
}

// Validation refuses before the transaction opens, so the service needs no database.
func TestMCPCreate_PrivateUpstreamOnManagedGatewayStillRejected(t *testing.T) {
	managed := newGateway(t, gwmodels.GatewayRoleBoth, true)
	managed.OUID = "org1"
	svc := placementService(gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{managed}), nil)
	endpoint := endpointOnGateways(managed.UUID.String())
	endpoint.Upstream.Main.URL = privateMCPUpstream

	_, err := svc.Create(context.Background(), "org1", "user", &gwmodels.MCPProxyDTO{
		ID: "weather", Name: "Weather", Version: "v1.0",
		Endpoints: []gwmodels.MCPProxyEndpointDTO{endpoint},
	})

	assert.ErrorIs(t, err, ssrf.ErrInvalidURL)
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

			_, err := svc.validateMCPEndpointPlacement(context.Background(), "org1", tt.proxyUUID,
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

func TestConvertModelMCPProxy_CarriesOrigin(t *testing.T) {
	imported := &gwmodels.MCPProxy{Artifact: &gwmodels.Artifact{Origin: gwmodels.OriginGatewayAPI}}
	assert.Equal(t, gwmodels.OriginGatewayAPI, convertModelMCPProxyToSpec(imported).Origin)
	assert.Equal(t, gwmodels.OriginGatewayAPI, convertModelMCPProxyToListItem(imported).Origin)

	// No joined artifact reads as Agent Manager's own.
	bare := &gwmodels.MCPProxy{}
	assert.Equal(t, gwmodels.OriginControlPlane, convertModelMCPProxyToSpec(bare).Origin)
	assert.Equal(t, gwmodels.OriginControlPlane, convertModelMCPProxyToListItem(bare).Origin)
}
