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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// gatewaysInEnvs is a gateway repository where each gateway belongs to the environments given for it.
func gatewaysInEnvs(envsOf map[*gwmodels.Gateway][]string) *gwrepomocks.GatewayRepositoryMock {
	byUUID := map[string]*gwmodels.Gateway{}
	for gw := range envsOf {
		byUUID[gw.UUID.String()] = gw
	}
	return &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
			for _, gw := range byUUID {
				if gw.Name == name && gw.OUID == ouID {
					return gw, nil
				}
			}
			return nil, gwerr.ErrGatewayNotFound
		},
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			if gw, ok := byUUID[id]; ok {
				return gw, nil
			}
			return nil, gorm.ErrRecordNotFound
		},
		GetEnvironmentMappingsByGatewayIDFunc: func(id string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			gw, ok := byUUID[id]
			if !ok {
				return nil, nil
			}
			out := []gwmodels.GatewayEnvironmentMapping{}
			for _, env := range envsOf[gw] {
				out = append(out, gwmodels.GatewayEnvironmentMapping{GatewayUUID: gw.UUID, EnvironmentUUID: uuid.MustParse(env)})
			}
			return out, nil
		},
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			out := []*gwmodels.Gateway{}
			for _, gw := range byUUID {
				out = append(out, gw)
			}
			return out, nil
		},
	}
}

func orgGateway(t *testing.T, role string) *gwmodels.Gateway {
	t.Helper()
	gw := newGateway(t, role, true)
	gw.OUID = "org1"
	return gw
}

func TestResolveMCPEndpointGateways_DerivesTheEnvironmentFromTheGateway(t *testing.T) {
	devEnv, prodEnv := uuid.NewString(), uuid.NewString()
	dev := orgGateway(t, gwmodels.GatewayRoleEgress)
	prod := orgGateway(t, gwmodels.GatewayRoleBoth)
	svc := &MCPProxyService{gatewayRepo: gatewaysInEnvs(map[*gwmodels.Gateway][]string{dev: {devEnv}, prod: {prodEnv}})}

	first := endpointOnGateways(dev.Name)
	second := endpointOnGateways(prod.Name)
	second.ID = "secondary"
	endpoints := []gwmodels.MCPProxyEndpointDTO{first, second}

	require.NoError(t, svc.resolveMCPEndpointGateways("org1", endpoints, false))

	require.Len(t, endpoints[0].Environments, 1)
	assert.Equal(t, devEnv, endpoints[0].Environments[0].EnvironmentUUID)
	require.NotNil(t, endpoints[0].Environments[0].GatewayID)
	assert.Equal(t, dev.UUID.String(), *endpoints[0].Environments[0].GatewayID, "the named gateway is pinned")
	require.Len(t, endpoints[1].Environments, 1)
	assert.Equal(t, prodEnv, endpoints[1].Environments[0].EnvironmentUUID)
}

// Every refusal is a 400 raised before anything is written.
func TestResolveMCPEndpointGateways_Refusals(t *testing.T) {
	env, otherEnv := uuid.NewString(), uuid.NewString()
	egress := orgGateway(t, gwmodels.GatewayRoleEgress)
	sibling := orgGateway(t, gwmodels.GatewayRoleEgress)
	ingress := orgGateway(t, gwmodels.GatewayRoleIngress)
	unassigned := orgGateway(t, gwmodels.GatewayRoleEgress)
	shared := orgGateway(t, gwmodels.GatewayRoleEgress)
	foreign := newGateway(t, gwmodels.GatewayRoleEgress, true)
	foreign.OUID = "another-org"
	svc := &MCPProxyService{gatewayRepo: gatewaysInEnvs(map[*gwmodels.Gateway][]string{
		egress: {env}, sibling: {env}, ingress: {env}, unassigned: nil, shared: {env, otherEnv}, foreign: {env},
	})}

	named := func(ids ...string) gwmodels.MCPProxyEndpointDTO { return endpointOnGateways(ids...) }
	secondary := func(ids ...string) gwmodels.MCPProxyEndpointDTO {
		e := endpointOnGateways(ids...)
		e.ID = "secondary"
		return e
	}
	withEnvironment := named(egress.Name)
	withEnvironment.Environments = []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: env}}

	tests := []struct {
		name      string
		endpoints []gwmodels.MCPProxyEndpointDTO
		contains  string
	}{
		{"no gateway", []gwmodels.MCPProxyEndpointDTO{named()}, "must list at least one gateway"},
		{"a uuid instead of the handle", []gwmodels.MCPProxyEndpointDTO{named(egress.UUID.String())}, "not its UUID"},
		{"an empty handle", []gwmodels.MCPProxyEndpointDTO{named(" ")}, "handle is empty"},
		{"unknown", []gwmodels.MCPProxyEndpointDTO{named("no-such-gw")}, "not found"},
		{"another organization's", []gwmodels.MCPProxyEndpointDTO{named(foreign.Name)}, "not found"},
		{"ingress only", []gwmodels.MCPProxyEndpointDTO{named(ingress.Name)}, "ingress only"},
		{"in no environment", []gwmodels.MCPProxyEndpointDTO{named(unassigned.Name)}, "not assigned to an environment"},
		{"in two environments", []gwmodels.MCPProxyEndpointDTO{named(shared.Name)}, "more than one environment"},
		{"twice in one endpoint", []gwmodels.MCPProxyEndpointDTO{named(egress.Name, egress.Name)}, "more than once"},
		{"under two endpoints", []gwmodels.MCPProxyEndpointDTO{named(egress.Name), secondary(egress.Name)}, "carries one endpoint"},
		{"two of one environment", []gwmodels.MCPProxyEndpointDTO{named(egress.Name), secondary(sibling.Name)}, "same environment"},
		{"an environment named", []gwmodels.MCPProxyEndpointDTO{withEnvironment}, "environments are not accepted"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.resolveMCPEndpointGateways("org1", tc.endpoints, false)
			require.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.ErrorContains(t, err, tc.contains)
		})
	}
}

// An update may leave an endpoint on no gateway; it is kept with no binding, undeployed.
func TestResolveMCPEndpointGateways_UpdateMayUnplaceAnEndpoint(t *testing.T) {
	svc := &MCPProxyService{gatewayRepo: gatewaysInEnvs(map[*gwmodels.Gateway][]string{})}
	endpoints := []gwmodels.MCPProxyEndpointDTO{endpointOnGateways()}

	require.NoError(t, svc.resolveMCPEndpointGateways("org1", endpoints, true))
	assert.Empty(t, endpoints[0].Environments)
	require.NoError(t, validateMCPEndpoints(endpoints, true))

	err := validateMCPEndpoints(endpoints, false)
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "a create places every endpoint")
}

// The response names each endpoint's gateways and reports one placement per gateway; a binding that
// is being undeployed is not placed anywhere.
func TestReportMCPPlacement(t *testing.T) {
	devEnv, prodEnv := uuid.NewString(), uuid.NewString()
	dev := orgGateway(t, gwmodels.GatewayRoleEgress)
	prod := orgGateway(t, gwmodels.GatewayRoleEgress)
	devArtifact, prodArtifact := uuid.New(), uuid.New()
	updated := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), Endpoints: []gwmodels.MCPProxyEndpoint{
		{Handle: "primary", Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: uuid.MustParse(devEnv), ArtifactUUID: devArtifact}}},
		{Handle: "secondary", Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: uuid.MustParse(prodEnv), ArtifactUUID: prodArtifact}}},
	}}
	dto := &gwmodels.MCPProxyDTO{Endpoints: []gwmodels.MCPProxyEndpointDTO{
		{ID: "primary", Environments: []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: devEnv}}},
		{ID: "secondary", Environments: []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: prodEnv}}},
	}}
	svc := &MCPProxyService{
		logger:      discardLogger(),
		gatewayRepo: gatewaysInEnvs(map[*gwmodels.Gateway][]string{dev: {devEnv}, prod: {prodEnv}}),
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(_ context.Context, _ string, artifacts []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				assert.ElementsMatch(t, []uuid.UUID{devArtifact, prodArtifact}, artifacts)
				return []gwmodels.DeploymentStatusRecord{
					{
						ArtifactUUID:  devArtifact,
						GatewayUUID:   dev.UUID,
						Status:        gwmodels.DeploymentStatusDeployed,
						StatusDesired: gwmodels.DeploymentStatusDeployed,
						UpdatedAt:     updated,
					},
					{
						ArtifactUUID:  prodArtifact,
						GatewayUUID:   prod.UUID,
						Status:        gwmodels.DeploymentStatusUndeploying,
						StatusDesired: gwmodels.DeploymentStatusUndeployed,
						UpdatedAt:     updated,
					},
				}, nil
			},
		},
	}

	require.NoError(t, svc.reportMCPPlacement(context.Background(), "org1", proxy, dto))

	assert.Equal(t, []string{dev.Name}, dto.Endpoints[0].Gateways, "spec.endpoints[].gateways reads back as handles")
	assert.Empty(t, dto.Endpoints[1].Gateways, "an endpoint being undeployed is placed nowhere")
	assert.Equal(t, gwmodels.MCPDeploymentStatusDeployed, dto.Endpoints[0].Environments[0].DeploymentStatus)
	assert.Equal(t, gwmodels.MCPDeploymentStatusUndeploying, dto.Endpoints[1].Environments[0].DeploymentStatus)

	require.Len(t, dto.Placement, 1)
	placed := dto.Placement[0]
	assert.Equal(t, "primary", placed.Endpoint)
	assert.Equal(t, dev.UUID, placed.GatewayID)
	assert.Equal(t, dev.Name, placed.GatewayName)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
	assert.Equal(t, dev.Vhost, placed.VHost)
}

// A proxy with nothing deployed reports an empty placement, so the document says "placed nowhere".
func TestReportMCPPlacement_NothingDeployed(t *testing.T) {
	svc := &MCPProxyService{logger: discardLogger(), deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{}}
	dto := &gwmodels.MCPProxyDTO{}

	require.NoError(t, svc.reportMCPPlacement(context.Background(), "org1", &gwmodels.MCPProxy{}, dto))

	require.NotNil(t, dto.Placement)
	assert.Empty(t, dto.Placement)
}

// placedProxy is a proxy with one endpoint bound to env, and the DTO the service reports it from.
func placedProxy(env string) (*gwmodels.MCPProxy, *gwmodels.MCPProxyDTO) {
	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), Endpoints: []gwmodels.MCPProxyEndpoint{
		{Handle: "primary", Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: uuid.MustParse(env), ArtifactUUID: uuid.New()}}},
	}}
	dto := &gwmodels.MCPProxyDTO{Endpoints: []gwmodels.MCPProxyEndpointDTO{
		{ID: "primary", Environments: []gwmodels.MCPEndpointEnvironmentDTO{{EnvironmentUUID: env}}},
	}}
	return proxy, dto
}

// A placement that could not be read is an error, not "placed nowhere".
func TestReportMCPPlacement_ReadFailure(t *testing.T) {
	readFailed := errors.New("database unavailable")
	svc := &MCPProxyService{
		logger: discardLogger(),
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				return nil, readFailed
			},
		},
	}
	proxy, dto := placedProxy(uuid.NewString())

	err := svc.reportMCPPlacement(context.Background(), "org1", proxy, dto)

	require.ErrorIs(t, err, readFailed)
	assert.Nil(t, dto.Placement, "an unread placement is left unset, not reported as empty")
	assert.Nil(t, dto.Endpoints[0].Gateways)
}

// After a committed write, a failed read reports the gateways the request named and leaves the
// placement out of status.
func TestReportWrittenMCPPlacement_ReadFailureReportsTheRequestedGateways(t *testing.T) {
	gw := orgGateway(t, gwmodels.GatewayRoleEgress)
	svc := &MCPProxyService{
		logger: discardLogger(),
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				return nil, errors.New("database unavailable")
			},
		},
	}
	proxy, dto := placedProxy(uuid.NewString())

	svc.reportWrittenMCPPlacement(context.Background(), "org1", proxy, dto, []gwmodels.MCPProxyEndpointDTO{endpointOnGateways(gw.Name)})

	assert.Equal(t, []string{gw.Name}, dto.Endpoints[0].Gateways)
	assert.Equal(t, []string{gw.Name}, dto.Gateways)
	assert.Nil(t, dto.Placement, "status.gateways is left out, not reported as empty")
}

// listedProxy is a proxy whose endpoints are each bound to one environment, keyed by endpoint handle.
func listedProxy(bindings map[string]uuid.UUID) *gwmodels.MCPProxy {
	proxy := &gwmodels.MCPProxy{UUID: uuid.New()}
	for handle, artifact := range bindings {
		proxy.Endpoints = append(proxy.Endpoints, gwmodels.MCPProxyEndpoint{
			Handle:       handle,
			Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: uuid.New(), ArtifactUUID: artifact}},
		})
	}
	return proxy
}

// A page of proxies reads its placement in one query: only bindings heading for DEPLOYED count, and a
// proxy placed nowhere reports an empty list.
func TestListMCPPlacement(t *testing.T) {
	dev := orgGateway(t, gwmodels.GatewayRoleEgress)
	prod := orgGateway(t, gwmodels.GatewayRoleEgress)
	devArtifact, prodArtifact := uuid.New(), uuid.New()
	updated := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a := listedProxy(map[string]uuid.UUID{"primary": devArtifact, "secondary": prodArtifact})
	b := listedProxy(nil)

	reads := 0
	svc := &MCPProxyService{
		logger:      discardLogger(),
		gatewayRepo: gatewaysInEnvs(map[*gwmodels.Gateway][]string{dev: nil, prod: nil}),
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(_ context.Context, _ string, artifacts []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				reads++
				assert.ElementsMatch(t, []uuid.UUID{devArtifact, prodArtifact}, artifacts)
				return []gwmodels.DeploymentStatusRecord{
					{
						ArtifactUUID: devArtifact, GatewayUUID: dev.UUID, Status: gwmodels.DeploymentStatusDeployed,
						StatusDesired: gwmodels.DeploymentStatusDeployed, UpdatedAt: updated,
					},
					{
						ArtifactUUID: prodArtifact, GatewayUUID: prod.UUID, Status: gwmodels.DeploymentStatusUndeploying,
						StatusDesired: gwmodels.DeploymentStatusUndeployed, UpdatedAt: updated,
					},
				}, nil
			},
		},
	}

	out, err := svc.listMCPPlacement(context.Background(), "org1", []*gwmodels.MCPProxy{a, b})

	require.NoError(t, err)
	assert.Equal(t, 1, reads, "one query for the whole page")
	require.Len(t, out[a.UUID], 1)
	placed := out[a.UUID][0]
	assert.Equal(t, "primary", placed.Endpoint)
	assert.Equal(t, dev.UUID, placed.GatewayID)
	assert.Equal(t, dev.Name, placed.GatewayName)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
	assert.Equal(t, dev.Vhost, placed.VHost)
	require.NotNil(t, placed.DeployedAt)
	assert.Equal(t, updated, *placed.DeployedAt)
	require.NotNil(t, out[b.UUID], "a proxy placed nowhere reports an empty list")
	assert.Empty(t, out[b.UUID])
}

// A row on a gateway that no longer exists places the proxy nowhere.
func TestListMCPPlacement_SkipsAGatewayThatIsGone(t *testing.T) {
	artifact := uuid.New()
	a := listedProxy(map[string]uuid.UUID{"primary": artifact})
	svc := &MCPProxyService{
		logger:      discardLogger(),
		gatewayRepo: gatewaysInEnvs(map[*gwmodels.Gateway][]string{}),
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				return []gwmodels.DeploymentStatusRecord{{
					ArtifactUUID: artifact, GatewayUUID: uuid.New(),
					Status: gwmodels.DeploymentStatusDeployed, StatusDesired: gwmodels.DeploymentStatusDeployed,
				}}, nil
			},
		},
	}

	out, err := svc.listMCPPlacement(context.Background(), "org1", []*gwmodels.MCPProxy{a})

	require.NoError(t, err)
	require.NotNil(t, out[a.UUID])
	assert.Empty(t, out[a.UUID])
}

// A placement that could not be read fails the list rather than reporting every proxy as placed nowhere.
func TestListMCPPlacement_ReadFailure(t *testing.T) {
	readFailed := errors.New("boom")
	svc := &MCPProxyService{
		logger:      discardLogger(),
		gatewayRepo: gatewaysInEnvs(map[*gwmodels.Gateway][]string{}),
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				return nil, readFailed
			},
		},
	}

	out, err := svc.listMCPPlacement(context.Background(), "org1", []*gwmodels.MCPProxy{listedProxy(map[string]uuid.UUID{"primary": uuid.New()})})

	require.ErrorIs(t, err, readFailed)
	assert.Nil(t, out)
}

// Proxies with no bindings need no reads at all.
func TestListMCPPlacement_NoBindingsReadsNothing(t *testing.T) {
	svc := &MCPProxyService{
		logger: discardLogger(),
		gatewayRepo: &gwrepomocks.GatewayRepositoryMock{
			GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
				t.Fatal("no gateways are read when nothing is bound")
				return nil, nil
			},
		},
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				t.Fatal("no status rows are read when nothing is bound")
				return nil, nil
			},
		},
	}
	a, b := listedProxy(nil), listedProxy(nil)

	out, err := svc.listMCPPlacement(context.Background(), "org1", []*gwmodels.MCPProxy{a, b})

	require.NoError(t, err)
	for _, p := range []*gwmodels.MCPProxy{a, b} {
		require.NotNil(t, out[p.UUID])
		assert.Empty(t, out[p.UUID])
	}
}
