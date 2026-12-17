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
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// agentPlacementFixture is a proxy with one environment (testMCPEnvUUID) that has a managed and a
// self-hosted egress gateway, and the agents using it the test sets. The agent-type lookup answers
// from agentIsExternal; an agent missing from it is unknown to OpenChoreo.
type agentPlacementFixture struct {
	proxy           *gwmodels.MCPProxy
	managed         *gwmodels.Gateway
	selfHosted      *gwmodels.Gateway
	mappings        []gwmodels.EnvAgentMCPMapping
	configs         []gwmodels.AgentConfiguration
	agentIsExternal map[string]bool
	lookups         []string
	svc             *MCPProxyService
}

func newAgentPlacementFixture(t *testing.T) *agentPlacementFixture {
	t.Helper()
	serverID := uuid.NewString()
	f := &agentPlacementFixture{
		proxy:           &gwmodels.MCPProxy{UUID: uuid.New(), Handle: "weather", MCPServerID: &serverID},
		managed:         newGateway(t, gwmodels.GatewayRoleBoth, true),
		selfHosted:      selfHostedGateway(t),
		agentIsExternal: map[string]bool{},
	}
	f.managed.OUID, f.selfHosted.OUID = "org1", "org1"
	f.svc = &MCPProxyService{
		coreAPI:     mcpServerCore(modkit.MCPServer{ID: serverID, Handle: "weather", Upstream: modkit.Upstream{URL: publicMCPUpstream}}),
		gatewayRepo: gatewayFixtureRepo(t, testMCPEnvUUID, []*gwmodels.Gateway{f.managed, f.selfHosted}),
		repo: &gwrepomocks.MCPProxyRepositoryMock{
			GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return f.proxy, nil },
		},
		envMCPMappingRepo: &gwrepomocks.EnvAgentMCPMappingRepositoryMock{
			ListByMCPProxyFunc: func(_ context.Context, proxyUUID uuid.UUID) ([]gwmodels.EnvAgentMCPMapping, error) {
				assert.Equal(t, f.proxy.UUID, proxyUUID)
				return f.mappings, nil
			},
		},
		agentConfigRepo: &gwrepomocks.AgentConfigurationRepositoryMock{
			ListMCPConfigsByProxyFunc: func(_ context.Context, _ string, proxyUUID uuid.UUID) ([]gwmodels.AgentConfiguration, error) {
				assert.Equal(t, f.proxy.UUID, proxyUUID)
				return f.configs, nil
			},
		},
		isExternalAgent: func(_ context.Context, ouID, agentName string) (bool, error) {
			assert.Equal(t, "org1", ouID)
			f.lookups = append(f.lookups, agentName)
			external, known := f.agentIsExternal[agentName]
			if !known {
				return false, fmt.Errorf("component %s: %w", agentName, httpx.ErrNotFound)
			}
			return external, nil
		},
		logger: discardLogger(),
	}
	return f
}

// agentUses records an MCP configuration of agentName that references the proxy.
func (f *agentPlacementFixture) agentUses(agentName string) gwmodels.AgentConfiguration {
	config := gwmodels.AgentConfiguration{UUID: uuid.New(), OUID: "org1", ProjectName: "default", AgentID: agentName}
	f.configs = append(f.configs, config)
	return config
}

func (f *agentPlacementFixture) internalAgentUses(agentName string) gwmodels.AgentConfiguration {
	f.agentIsExternal[agentName] = false
	return f.agentUses(agentName)
}

func (f *agentPlacementFixture) externalAgentUses(agentName string) gwmodels.AgentConfiguration {
	f.agentIsExternal[agentName] = true
	return f.agentUses(agentName)
}

func (f *agentPlacementFixture) bind(config gwmodels.AgentConfiguration, envUUID string) {
	f.mappings = append(f.mappings, gwmodels.EnvAgentMCPMapping{
		ConfigUUID: config.UUID, EnvironmentUUID: uuid.MustParse(envUUID), MCPProxyUUID: f.proxy.UUID, ArtifactUUID: uuid.New(),
	})
}

func (f *agentPlacementFixture) agentBoundIn(envUUID string) {
	f.bind(f.internalAgentUses("bound-agent"), envUUID)
}

func (f *agentPlacementFixture) agentReferences() {
	f.internalAgentUses("referencing-agent")
}

func (f *agentPlacementFixture) place(gatewayID string, existing map[string]uuid.UUID) error {
	_, err := f.svc.validateMCPEndpointPlacement(context.Background(), "org1", f.proxy.UUID, publicMCPUpstream,
		[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(gatewayID)}, existing)
	return err
}

func (f *agentPlacementFixture) update(gatewayID string) error {
	_, err := f.svc.Update(context.Background(), "org1", f.proxy.Handle, &gwmodels.MCPProxyDTO{
		Name: "Weather", Version: "v1.0", McpServer: strPtr("weather"), Gateways: []string{gatewayID},
	})
	return err
}

// The proxy owner removed the environment (tearing down its artifact) while an agent stayed bound
// there, and now re-adds it on a self-hosted gateway. The new artifact has no anchor, so nothing
// else stops it: the agent's next deploy would point at the customer gateway. The service has no
// database, so reaching the write would panic: the refusal comes before any mutation.
func TestMCPProxyUpdate_ReAddingAnAgentBoundEnvironmentOnSelfHostedIsRefused(t *testing.T) {
	f := newAgentPlacementFixture(t)
	f.agentBoundIn(testMCPEnvUUID)
	f.agentReferences()

	err := f.update(f.selfHosted.Name)

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, testMCPEnvUUID)
	assert.ErrorContains(t, err, "platform-hosted agents use this MCP proxy")
}

// An agent connection that records the proxy but has no mapping row yet would be bound by the binding
// reconcile or a promotion later, so it blocks a self-hosted placement in any environment.
func TestMCPProxyUpdate_AgentReferenceWithoutMappingsRefusesSelfHosted(t *testing.T) {
	f := newAgentPlacementFixture(t)
	f.agentReferences()

	err := f.update(f.selfHosted.Name)

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, testMCPEnvUUID)
}

func TestValidateMCPEndpointPlacement_AgentReferences(t *testing.T) {
	place := func(f *agentPlacementFixture, gatewayID string, existing map[string]uuid.UUID) error {
		return f.place(gatewayID, existing)
	}

	t.Run("an agent bound in another environment refuses through its proxy reference", func(t *testing.T) {
		f := newAgentPlacementFixture(t)
		f.agentBoundIn("7b1f2f0e-0d0c-4e9a-9a53-6a0c5f1d2b11")
		f.agentReferences()
		require.ErrorIs(t, place(f, f.selfHosted.UUID.String(), nil), httpx.ErrInvalidInput)
	})

	t.Run("no agent references allow a self-hosted placement", func(t *testing.T) {
		f := newAgentPlacementFixture(t)
		require.NoError(t, place(f, f.selfHosted.UUID.String(), nil))
	})

	t.Run("agent references allow a managed placement", func(t *testing.T) {
		f := newAgentPlacementFixture(t)
		f.agentBoundIn(testMCPEnvUUID)
		f.agentReferences()
		require.NoError(t, place(f, f.managed.UUID.String(), nil))
	})

	t.Run("an environment already on the self-hosted gateway keeps its placement", func(t *testing.T) {
		// Not a re-homing: the artifact is already there, and agents are refused that environment
		// on their side. Editing the proxy must stay possible.
		f := newAgentPlacementFixture(t)
		f.agentReferences()
		f.svc.deploymentRepo = deployedTo(f.selfHosted.UUID.String())
		require.NoError(t, place(f, f.selfHosted.UUID.String(), map[string]uuid.UUID{testMCPEnvUUID: uuid.New()}))
	})

	t.Run("create has no agent references to check", func(t *testing.T) {
		f := newAgentPlacementFixture(t)
		f.svc.envMCPMappingRepo = nil
		f.svc.agentConfigRepo = nil
		_, err := f.svc.validateMCPEndpointPlacement(context.Background(), "org1", uuid.Nil, publicMCPUpstream,
			[]gwmodels.MCPProxyEndpointDTO{endpointBoundToGateway(f.selfHosted.UUID.String())}, nil)
		require.NoError(t, err)
	})
}

// External agents don't run on the platform, so they may reach the proxy through a self-hosted
// gateway. Two configurations of one agent cost one lookup.
func TestMCPProxySelfHostedPlacement_OnlyExternalAgentsIsAllowed(t *testing.T) {
	f := newAgentPlacementFixture(t)
	f.bind(f.externalAgentUses("support-bot"), testMCPEnvUUID)
	f.externalAgentUses("support-bot")
	f.externalAgentUses("triage-bot")

	require.NoError(t, f.place(f.selfHosted.UUID.String(), nil))
	assert.ElementsMatch(t, []string{"support-bot", "triage-bot"}, f.lookups)
}

func TestMCPProxySelfHostedPlacement_MixedInternalAndExternalIsRefused(t *testing.T) {
	f := newAgentPlacementFixture(t)
	f.bind(f.externalAgentUses("support-bot"), testMCPEnvUUID)
	f.internalAgentUses("billing-agent")

	err := f.place(f.selfHosted.UUID.String(), nil)

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, "use a separate MCP proxy for self-hosted gateways")
}

// A configuration whose agent OpenChoreo no longer knows is left over from a deleted agent: it
// runs nowhere, so it does not hold the proxy on managed gateways.
func TestMCPProxySelfHostedPlacement_OrphanConfigIsSkipped(t *testing.T) {
	f := newAgentPlacementFixture(t)
	f.bind(f.agentUses("deleted-agent"), testMCPEnvUUID)
	f.externalAgentUses("support-bot")

	require.NoError(t, f.place(f.selfHosted.UUID.String(), nil))
	assert.Contains(t, f.lookups, "deleted-agent")
}

func TestMCPProxySelfHostedPlacement_LookupErrorFailsClosed(t *testing.T) {
	f := newAgentPlacementFixture(t)
	f.externalAgentUses("support-bot")
	unavailable := errors.New("openchoreo unavailable")
	f.svc.isExternalAgent = func(context.Context, string, string) (bool, error) { return false, unavailable }

	err := f.place(f.selfHosted.UUID.String(), nil)

	require.ErrorIs(t, err, unavailable)
}

// A mapping row whose configuration no longer references the proxy names no agent to ask about,
// so it counts as an internal agent bound in its environment.
func TestMCPProxySelfHostedPlacement_UnmatchedMappingRowCountsAsInternal(t *testing.T) {
	const otherEnvUUID = "7b1f2f0e-0d0c-4e9a-9a53-6a0c5f1d2b11"

	t.Run("in its environment", func(t *testing.T) {
		f := newAgentPlacementFixture(t)
		f.externalAgentUses("support-bot")
		f.bind(gwmodels.AgentConfiguration{UUID: uuid.New()}, testMCPEnvUUID)

		err := f.place(f.selfHosted.UUID.String(), nil)

		require.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorContains(t, err, testMCPEnvUUID)
	})

	t.Run("not in another environment", func(t *testing.T) {
		f := newAgentPlacementFixture(t)
		f.externalAgentUses("support-bot")
		f.bind(gwmodels.AgentConfiguration{UUID: uuid.New()}, otherEnvUUID)

		require.NoError(t, f.place(f.selfHosted.UUID.String(), nil))
	})
}

// The lookup calls OpenChoreo, so it runs only when an environment newly lands on a self-hosted gateway.
func TestMCPProxySelfHostedPlacement_NoLookupWithoutSelfHostedPlacement(t *testing.T) {
	newFixture := func(t *testing.T) *agentPlacementFixture {
		f := newAgentPlacementFixture(t)
		f.bind(f.internalAgentUses("billing-agent"), testMCPEnvUUID)
		f.externalAgentUses("support-bot")
		f.svc.isExternalAgent = func(context.Context, string, string) (bool, error) {
			panic("agent type looked up without a new self-hosted placement")
		}
		return f
	}

	t.Run("managed placement", func(t *testing.T) {
		f := newFixture(t)
		require.NoError(t, f.place(f.managed.UUID.String(), nil))
	})

	t.Run("existing self-hosted placement", func(t *testing.T) {
		f := newFixture(t)
		f.svc.deploymentRepo = deployedTo(f.selfHosted.UUID.String())
		require.NoError(t, f.place(f.selfHosted.UUID.String(), map[string]uuid.UUID{testMCPEnvUUID: uuid.New()}))
	})
}
