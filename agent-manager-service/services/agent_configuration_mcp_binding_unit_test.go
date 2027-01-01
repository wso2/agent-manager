// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// mcpVarRows builds the pair of env var rows (url + apikey) that configuring an MCP
// connection persists for an environment, whether or not that environment turned out
// to be deployable.
func mcpVarRows(configUUID uuid.UUID, envUUIDs ...uuid.UUID) []models.AgentEnvConfigVariable {
	rows := make([]models.AgentEnvConfigVariable, 0, len(envUUIDs)*2)
	for _, envUUID := range envUUIDs {
		rows = append(
			rows,
			models.AgentEnvConfigVariable{ConfigUUID: configUUID, EnvironmentUUID: envUUID, VariableKey: "url", VariableName: "BOOKING_URL"},
			models.AgentEnvConfigVariable{ConfigUUID: configUUID, EnvironmentUUID: envUUID, VariableKey: "apikey", VariableName: "BOOKING_API_KEY"},
		)
	}
	return rows
}

// mcpProxyRef builds the agent_mcp_config_proxy relation that records a configuration's
// environment-agnostic proxy. Its presence is the whole signal — there is no NULL state.
func mcpProxyRef(configUUID, proxyUUID uuid.UUID) *models.AgentMCPConfigProxy {
	return &models.AgentMCPConfigProxy{
		ConfigUUID:   configUUID,
		TypeID:       models.AgentConfigTypeIDMCP,
		MCPProxyUUID: proxyUUID,
	}
}

// mcpProxyServing builds an org-level MCP proxy with one endpoint bound to each of the
// given environments — the shape the reconcile reads to decide where a binding could go.
func mcpProxyServing(proxyUUID uuid.UUID, envUUIDs ...uuid.UUID) *models.MCPProxy {
	endpoints := make([]models.MCPProxyEndpoint, 0, len(envUUIDs))
	for _, envUUID := range envUUIDs {
		endpoints = append(endpoints, models.MCPProxyEndpoint{
			Environments: []models.MCPProxyEndpointEnvironment{
				{EnvironmentUUID: envUUID, ArtifactUUID: uuid.New()},
			},
		})
	}
	return &models.MCPProxy{UUID: proxyUUID, Endpoints: endpoints}
}

// An environment the proxy serves but the connection has no mapping row for must be
// reported: that row is what the URL resolves through, so without it the connection's
// variables are injected empty and every tool call through it fails.
func TestMCPEnvsNeedingActivation_ReportsProxyEnvWithNoMapping(t *testing.T) {
	configUUID, proxyUUID := uuid.New(), uuid.New()
	devEnv, prodEnv := uuid.New(), uuid.New()

	mappings := []models.EnvAgentMCPMapping{
		{ConfigUUID: configUUID, EnvironmentUUID: devEnv, MCPProxyUUID: proxyUUID},
	}

	got := mcpEnvsNeedingActivation(mappings, nil, mcpProxyServing(proxyUUID, devEnv, prodEnv))

	require.Equal(t, []uuid.UUID{prodEnv}, got,
		"prod is served by the proxy but has no mapping — it must be reported for backfill")
}

// An environment that joined the pipeline after the connection was attached has no env
// var rows and no mapping. It was never removed, so it is in scope and must be reported —
// the case that previously needed a detach and re-attach, because scope was inferred from
// rows and this environment had none.
func TestMCPEnvsNeedingActivation_ReportsEnvironmentAddedAfterAttach(t *testing.T) {
	configUUID, proxyUUID := uuid.New(), uuid.New()
	devEnv, envAddedLater := uuid.New(), uuid.New()

	mappings := []models.EnvAgentMCPMapping{
		{ConfigUUID: configUUID, EnvironmentUUID: devEnv, MCPProxyUUID: proxyUUID},
	}

	got := mcpEnvsNeedingActivation(mappings, nil, mcpProxyServing(proxyUUID, devEnv, envAddedLater))

	require.Equal(t, []uuid.UUID{envAddedLater}, got,
		"an environment added after attach, never excluded, must be reported")
}

// Each unmapped environment is reported once. A repeated environment would make the caller
// activate it twice and violate uq_env_mcp_mapping on the second pass. uq_proxy_env_single
// keeps a proxy to one endpoint per environment, but the scan must not depend on it.
func TestMCPEnvsNeedingActivation_ReportsEachUnmappedEnvOnce(t *testing.T) {
	configUUID, proxyUUID := uuid.New(), uuid.New()
	devEnv, prodEnv := uuid.New(), uuid.New()

	mappings := []models.EnvAgentMCPMapping{
		{ConfigUUID: configUUID, EnvironmentUUID: devEnv, MCPProxyUUID: proxyUUID},
	}
	proxy := mcpProxyServing(proxyUUID, devEnv, prodEnv, prodEnv)

	got := mcpEnvsNeedingActivation(mappings, nil, proxy)

	require.Equal(t, []uuid.UUID{prodEnv}, got)
}

// An environment that already has a mapping is fully bound; re-activating it would mint a
// duplicate API key and violate uq_env_mcp_mapping.
func TestMCPEnvsNeedingActivation_SkipsAlreadyMappedEnv(t *testing.T) {
	configUUID, proxyUUID := uuid.New(), uuid.New()
	devEnv := uuid.New()

	mappings := []models.EnvAgentMCPMapping{
		{ConfigUUID: configUUID, EnvironmentUUID: devEnv, MCPProxyUUID: proxyUUID},
	}

	got := mcpEnvsNeedingActivation(mappings, nil, mcpProxyServing(proxyUUID, devEnv))

	require.Empty(t, got)
}

// An environment the proxy does not serve cannot back a binding, so it is not a candidate
// however the connection is configured — activating there would deploy an agent pointing
// at a URL that resolves to nothing.
func TestMCPEnvsNeedingActivation_IgnoresEnvironmentProxyDoesNotServe(t *testing.T) {
	configUUID, proxyUUID := uuid.New(), uuid.New()
	devEnv, unservedEnv := uuid.New(), uuid.New()

	mappings := []models.EnvAgentMCPMapping{
		{ConfigUUID: configUUID, EnvironmentUUID: devEnv, MCPProxyUUID: proxyUUID},
	}

	got := mcpEnvsNeedingActivation(mappings, nil, mcpProxyServing(proxyUUID, devEnv))

	require.Empty(t, got)
	require.NotContains(t, got, unservedEnv)
}

// The configuration's own proxy column is what authorises binding an environment it has no
// mapping row for — and the only thing that can, for a connection with no mapping anywhere.
// That state is reachable: a proxy deployable in no environment when the connection was
// configured leaves exactly it, and it was previously unreachable from the proxy side.
func TestMCPConfigTargetsProxy_MatchesRecordedProxyWithNoMappings(t *testing.T) {
	proxyUUID := uuid.New()
	configUUID := uuid.New()
	config := &models.AgentConfiguration{UUID: configUUID, MCPProxyRef: mcpProxyRef(configUUID, proxyUUID)}

	require.True(t, mcpConfigTargetsProxy(config, proxyUUID))
}

func TestMCPConfigTargetsProxy_RejectsDifferentRecordedProxyWithNoMappings(t *testing.T) {
	proxyUUID, otherProxyUUID := uuid.New(), uuid.New()
	configUUID := uuid.New()
	config := &models.AgentConfiguration{UUID: configUUID, MCPProxyRef: mcpProxyRef(configUUID, otherProxyUUID)}

	require.False(t, mcpConfigTargetsProxy(config, proxyUUID),
		"with no mapping rows the reference is the only record of intent, and it names another proxy")
}

// Unanimous mapping rows outrank the stored reference, because they are the actual resource state
// while the reference only records an intent. This is the shape updateMCPConfig leaves when
// it re-points every environment and then fails to persist the reference: letting the stale
// reference win made the configuration unreachable from both proxies' reconciles at once.
func TestMCPConfigTargetsProxy_UnanimousMappingsOutrankStaleReference(t *testing.T) {
	newProxyUUID, staleRefUUID := uuid.New(), uuid.New()
	configUUID := uuid.New()
	config := &models.AgentConfiguration{
		UUID:        configUUID,
		MCPProxyRef: mcpProxyRef(configUUID, staleRefUUID),
		EnvMCPMappings: []models.EnvAgentMCPMapping{
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: newProxyUUID},
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: newProxyUUID},
		},
	}

	require.True(t, mcpConfigTargetsProxy(config, newProxyUUID),
		"the proxy its environments actually point at must own the configuration")
	require.False(t, mcpConfigTargetsProxy(config, staleRefUUID),
		"the proxy only the stale reference names must not also claim it")
}

// A configuration migration049 gave no reference — its environments named different proxies — falls back to
// the mapping rows, and is claimed only when they unanimously name this proxy.
func TestMCPConfigTargetsProxy_FallsBackToUnanimousMappings(t *testing.T) {
	proxyUUID := uuid.New()
	config := &models.AgentConfiguration{
		UUID: uuid.New(),
		EnvMCPMappings: []models.EnvAgentMCPMapping{
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: proxyUUID},
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: proxyUUID},
		},
	}

	require.True(t, mcpConfigTargetsProxy(config, proxyUUID))
}

// Genuinely divergent intent must not be guessed: binding the unmapped environment to
// either proxy would be as likely wrong as right.
func TestMCPConfigTargetsProxy_RejectsDivergentMappings(t *testing.T) {
	proxyUUID, otherProxyUUID := uuid.New(), uuid.New()
	config := &models.AgentConfiguration{
		UUID: uuid.New(),
		EnvMCPMappings: []models.EnvAgentMCPMapping{
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: proxyUUID},
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: otherProxyUUID},
		},
	}

	require.False(t, mcpConfigTargetsProxy(config, proxyUUID))
}

// With neither a recorded proxy nor a mapping row, nothing links the configuration to any
// proxy — this reconcile has no business claiming it.
func TestMCPConfigTargetsProxy_RejectsUnlinkedConfig(t *testing.T) {
	config := &models.AgentConfiguration{UUID: uuid.New()}

	require.False(t, mcpConfigTargetsProxy(config, uuid.New()))
}

// The console maps every pipeline environment to the same proxy, which is the intent the
// column records.
func TestSoleMCPProxyUUID_RecordsUnanimousProxy(t *testing.T) {
	proxyUUID := uuid.New()
	proxy := &models.MCPProxy{UUID: proxyUUID}

	got := soleMCPProxyUUID(map[string]*models.MCPProxy{"dev": proxy, "prod": proxy})

	require.NotNil(t, got)
	require.Equal(t, proxyUUID, *got)
}

// Divergent environments express no single environment-agnostic proxy, so no reference row is
// written rather than recording one of them.
func TestSoleMCPProxyUUID_NilWhenEnvironmentsDisagree(t *testing.T) {
	got := soleMCPProxyUUID(map[string]*models.MCPProxy{
		"dev":  {UUID: uuid.New()},
		"prod": {UUID: uuid.New()},
	})

	require.Nil(t, got)
}

func TestSoleMCPProxyUUID_NilWhenNoEnvironmentsRequested(t *testing.T) {
	require.Nil(t, soleMCPProxyUUID(nil))
}

// unresolvedBindingsFixture builds the service ListUnresolvedMCPBindings needs: an
// environment lookup, the agent's configurations, and their per-environment variable rows.
// No configuration has an MCP mapping in the environment — the dead state promotion must
// refuse — so the URL each one resolves to is empty.
func unresolvedBindingsFixture(
	envUUID uuid.UUID,
	configs []models.AgentConfiguration,
	varsByConfig map[uuid.UUID][]models.AgentEnvConfigVariable,
) *agentConfigurationService {
	return &agentConfigurationService{
		ocClient: &clientmocks.OpenChoreoClientMock{
			GetEnvironmentFunc: func(_ context.Context, _, envName string) (*models.EnvironmentResponse, error) {
				return &models.EnvironmentResponse{Name: envName, UUID: envUUID.String()}, nil
			},
		},
		agentConfigRepo: &repomocks.AgentConfigurationRepositoryMock{
			ListByAgentFunc: func(_ context.Context, _, _, _ string, _, _ int) ([]models.AgentConfiguration, error) {
				return configs, nil
			},
		},
		envVariableRepo: &repomocks.AgentEnvConfigVariableRepositoryMock{
			ListByConfigAndEnvFunc: func(_ context.Context, configUUID, _ uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
				return varsByConfig[configUUID], nil
			},
		},
		envMCPMappingRepo: &repomocks.EnvAgentMCPMappingRepositoryMock{
			ListByConfigFunc: func(_ context.Context, _ uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
				return []models.EnvAgentMCPMapping{}, nil
			},
		},
	}
}

// A connection configured for the environment — its variable rows are there, so its URL and
// API key are injected into the workload — but with no mapping backing them resolves to an
// empty URL. That is the connection promotion must refuse to carry over.
func TestListUnresolvedMCPBindings_ReportsConfiguredConnectionWithNoResolvableURL(t *testing.T) {
	envUUID := uuid.New()
	bookingUUID := uuid.New()
	configs := []models.AgentConfiguration{
		{UUID: bookingUUID, Name: "booking", TypeID: models.AgentConfigTypeIDMCP},
	}
	varsByConfig := map[uuid.UUID][]models.AgentEnvConfigVariable{
		bookingUUID: mcpVarRows(bookingUUID, envUUID),
	}

	svc := unresolvedBindingsFixture(envUUID, configs, varsByConfig)

	got, err := svc.ListUnresolvedMCPBindings(context.Background(), "my-agent", "acme", "proj1", "staging")

	require.NoError(t, err)
	require.Equal(t, map[string]struct{}{"booking": {}}, got)
}

// No variable rows in the environment means the connection was never offered there, so
// nothing is injected and nothing is broken. Reporting it would block promotions that are
// perfectly safe.
func TestListUnresolvedMCPBindings_SkipsConnectionNotConfiguredForEnvironment(t *testing.T) {
	envUUID := uuid.New()
	bookingUUID := uuid.New()
	configs := []models.AgentConfiguration{
		{UUID: bookingUUID, Name: "booking", TypeID: models.AgentConfigTypeIDMCP},
	}

	svc := unresolvedBindingsFixture(envUUID, configs, nil)

	got, err := svc.ListUnresolvedMCPBindings(context.Background(), "my-agent", "acme", "proj1", "staging")

	require.NoError(t, err)
	require.Empty(t, got)
}

// An LLM configuration also owns injected system-managed variables, but its URL comes from
// the provider rather than an MCP mapping. Scanning it here would report every LLM binding
// as a broken MCP connection.
func TestListUnresolvedMCPBindings_IgnoresNonMCPConfigurations(t *testing.T) {
	envUUID := uuid.New()
	llmUUID := uuid.New()
	configs := []models.AgentConfiguration{
		{UUID: llmUUID, Name: "openai", TypeID: models.AgentConfigTypeIDLLM},
	}
	varsByConfig := map[uuid.UUID][]models.AgentEnvConfigVariable{
		llmUUID: mcpVarRows(llmUUID, envUUID),
	}

	svc := unresolvedBindingsFixture(envUUID, configs, varsByConfig)

	got, err := svc.ListUnresolvedMCPBindings(context.Background(), "my-agent", "acme", "proj1", "staging")

	require.NoError(t, err)
	require.Empty(t, got)
}

// The environment-side trigger fans out over every proxy serving the environment whose
// gateway just arrived, and only those. A proxy with no endpoint there has nothing that
// assignment could have made bindable, and reconciling it would cost a config scan per
// proxy in the organization on every gateway assignment.
func TestMCPProxiesBoundToEnvironment_SelectsOnlyProxiesServingTheEnvironment(t *testing.T) {
	targetEnv, otherEnv := uuid.New(), uuid.New()
	serving := mcpProxyServing(uuid.New(), otherEnv, targetEnv)
	notServing := mcpProxyServing(uuid.New(), otherEnv)

	svc := &agentConfigurationService{
		mcpProxyRepo: &repomocks.MCPProxyRepositoryMock{
			ListFunc: func(_ context.Context, _ string, f repositories.MCPProxyListFilter) ([]*models.MCPProxy, int64, error) {
				if f.Offset > 0 {
					return []*models.MCPProxy{}, 0, nil
				}
				return []*models.MCPProxy{serving, notServing}, 0, nil
			},
		},
	}

	got, err := svc.mcpProxiesBoundToEnvironment(context.Background(), "acme", targetEnv)

	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, serving.UUID, got[0].UUID)
}

// The scan pages until a short page ends it. Stopping after the first page would silently
// skip every proxy past the page size, which reads as "no agents to reconcile" and is
// exactly the kind of silent partial pass this fix exists to remove.
func TestMCPProxiesBoundToEnvironment_PagesUntilExhausted(t *testing.T) {
	targetEnv := uuid.New()
	firstPage := make([]*models.MCPProxy, 0, mcpProxyScanPageSize)
	for i := 0; i < mcpProxyScanPageSize; i++ {
		firstPage = append(firstPage, mcpProxyServing(uuid.New(), targetEnv))
	}
	onSecondPage := mcpProxyServing(uuid.New(), targetEnv)

	pagesRequested := 0
	svc := &agentConfigurationService{
		mcpProxyRepo: &repomocks.MCPProxyRepositoryMock{
			ListFunc: func(_ context.Context, _ string, f repositories.MCPProxyListFilter) ([]*models.MCPProxy, int64, error) {
				pagesRequested++
				if f.Offset == 0 {
					return firstPage, 0, nil
				}
				return []*models.MCPProxy{onSecondPage}, 0, nil
			},
		},
	}

	got, err := svc.mcpProxiesBoundToEnvironment(context.Background(), "acme", targetEnv)

	require.NoError(t, err)
	require.Equal(t, 2, pagesRequested, "a full page must be followed by another request")
	require.Len(t, got, mcpProxyScanPageSize+1, "the proxy on the second page must not be skipped")
}

// mcpConfigUUIDsForProxy is the discovery step Change 3b turns on: it must reach a
// connection that references the proxy by its reference row even when no mapping row does, because
// that is the state a proxy deployable in no environment leaves behind — and the state the
// old mapping-row-only query could never see.
func TestMCPConfigUUIDsForProxy_FindsConfigReferencedOnlyByColumn(t *testing.T) {
	proxyUUID := uuid.New()
	configUUID := uuid.New()

	svc := &agentConfigurationService{
		agentConfigRepo: &repomocks.AgentConfigurationRepositoryMock{
			ListMCPConfigsByProxyFunc: func(_ context.Context, _ string, gotProxy uuid.UUID) ([]models.AgentConfiguration, error) {
				require.Equal(t, proxyUUID, gotProxy)
				return []models.AgentConfiguration{{UUID: configUUID, MCPProxyRef: mcpProxyRef(configUUID, proxyUUID)}}, nil
			},
		},
		envMCPMappingRepo: &repomocks.EnvAgentMCPMappingRepositoryMock{
			ListByMCPProxyFunc: func(_ context.Context, _ uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
				return []models.EnvAgentMCPMapping{}, nil // no mapping anywhere — the whole point of this case
			},
		},
	}

	got, err := svc.mcpConfigUUIDsForProxy(context.Background(), "acme", &models.MCPProxy{UUID: proxyUUID})

	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{configUUID}, got)
}

// The mapping-row side stays live for configurations migration049 gave no reference (divergent per-environment
// proxies). Dropping it would silently orphan every legacy connection the reference table cannot
// describe.
func TestMCPConfigUUIDsForProxy_FindsConfigReferencedOnlyByMappingRow(t *testing.T) {
	proxyUUID := uuid.New()
	legacyConfigUUID := uuid.New()

	svc := &agentConfigurationService{
		agentConfigRepo: &repomocks.AgentConfigurationRepositoryMock{
			ListMCPConfigsByProxyFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]models.AgentConfiguration, error) {
				return []models.AgentConfiguration{}, nil // no proxy reference row, so the reference query cannot see it
			},
		},
		envMCPMappingRepo: &repomocks.EnvAgentMCPMappingRepositoryMock{
			ListByMCPProxyFunc: func(_ context.Context, _ uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
				return []models.EnvAgentMCPMapping{{ConfigUUID: legacyConfigUUID, MCPProxyUUID: proxyUUID}}, nil
			},
		},
	}

	got, err := svc.mcpConfigUUIDsForProxy(context.Background(), "acme", &models.MCPProxy{UUID: proxyUUID})

	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{legacyConfigUUID}, got)
}

// The normal steady state hits BOTH sides — a bound connection has a column reference and a
// mapping row per environment. It must be visited once: reconcileConfigMCPBindings activates
// every unmapped environment it finds, so a duplicate visit would try to bind each of them
// twice and the second pass would collide with uq_env_mcp_mapping.
func TestMCPConfigUUIDsForProxy_DedupesConfigFoundOnBothSides(t *testing.T) {
	proxyUUID := uuid.New()
	configUUID := uuid.New()

	svc := &agentConfigurationService{
		agentConfigRepo: &repomocks.AgentConfigurationRepositoryMock{
			ListMCPConfigsByProxyFunc: func(_ context.Context, _ string, _ uuid.UUID) ([]models.AgentConfiguration, error) {
				return []models.AgentConfiguration{{UUID: configUUID, MCPProxyRef: mcpProxyRef(configUUID, proxyUUID)}}, nil
			},
		},
		envMCPMappingRepo: &repomocks.EnvAgentMCPMappingRepositoryMock{
			ListByMCPProxyFunc: func(_ context.Context, _ uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
				// Two environments of the same configuration, as a bound connection has.
				return []models.EnvAgentMCPMapping{
					{ConfigUUID: configUUID, MCPProxyUUID: proxyUUID, EnvironmentUUID: uuid.New()},
					{ConfigUUID: configUUID, MCPProxyUUID: proxyUUID, EnvironmentUUID: uuid.New()},
				}, nil
			},
		},
	}

	got, err := svc.mcpConfigUUIDsForProxy(context.Background(), "acme", &models.MCPProxy{UUID: proxyUUID})

	require.NoError(t, err)
	require.Len(t, got, 1, "a configuration on both sides must be visited exactly once")
	require.Equal(t, configUUID, got[0])
}

// The regression guard for `amctl agent mcp unset --env`. Removing an environment from a
// connection deletes its mapping row AND its env var rows, leaving a state identical to
// "never configured" except for the absent rows. The proxy still serves the environment,
// so a candidate scan that ignored scope would re-bind it on the next proxy update —
// re-minting an API key and re-injecting variables the user deliberately removed.
func TestMCPEnvsNeedingActivation_DoesNotResurrectRemovedEnvironment(t *testing.T) {
	configUUID, proxyUUID := uuid.New(), uuid.New()
	devEnv, unsetEnv := uuid.New(), uuid.New()

	mappings := []models.EnvAgentMCPMapping{
		{ConfigUUID: configUUID, EnvironmentUUID: devEnv, MCPProxyUUID: proxyUUID},
	}
	// The unset is recorded explicitly — that is what distinguishes it from an environment
	// that was simply never configured.
	exclusions := []models.AgentMCPConfigEnvExclusion{{ConfigUUID: configUUID, EnvironmentUUID: unsetEnv}}

	got := mcpEnvsNeedingActivation(mappings, exclusions, mcpProxyServing(proxyUUID, devEnv, unsetEnv))

	require.Empty(t, got, "an environment removed from the connection must stay removed")
}

// A connection with nothing bound and nothing excluded is in scope everywhere its proxy is
// served; the pipeline filter applied by the caller is what bounds it from there.
func TestMCPEnvsNeedingActivation_EmptyScopeRecordsMeanEveryServedEnvironment(t *testing.T) {
	proxyUUID := uuid.New()
	devEnv, prodEnv := uuid.New(), uuid.New()

	got := mcpEnvsNeedingActivation(nil, nil, mcpProxyServing(proxyUUID, devEnv, prodEnv))

	require.ElementsMatch(t, []uuid.UUID{devEnv, prodEnv}, got)
}

// configMCPProxyUUID must resolve the same proxy mcpConfigTargetsProxy would accept. With a
// stale reference and unanimous mappings on a new proxy, resolving the reference first loaded
// the old proxy, the gate rejected it, and the promotion self-heal bound nothing.
func TestConfigMCPProxyUUID_MatchesTargetsProxyPrecedence(t *testing.T) {
	newProxyUUID, staleRefUUID := uuid.New(), uuid.New()
	configUUID := uuid.New()
	config := &models.AgentConfiguration{
		UUID:        configUUID,
		MCPProxyRef: mcpProxyRef(configUUID, staleRefUUID),
		EnvMCPMappings: []models.EnvAgentMCPMapping{
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: newProxyUUID},
			{EnvironmentUUID: uuid.New(), MCPProxyUUID: newProxyUUID},
		},
	}

	got, ok := configMCPProxyUUID(config)

	require.True(t, ok)
	require.Equal(t, newProxyUUID, got, "unanimous mappings must win over a stale reference")
	require.True(t, mcpConfigTargetsProxy(config, got), "the resolved proxy must pass the gate")
}

// With no mappings the reference is the only record of intent; with neither, nothing is known.
func TestConfigMCPProxyUUID_FallsBackToReferenceThenNothing(t *testing.T) {
	proxyUUID, configUUID := uuid.New(), uuid.New()

	got, ok := configMCPProxyUUID(&models.AgentConfiguration{UUID: configUUID, MCPProxyRef: mcpProxyRef(configUUID, proxyUUID)})
	require.True(t, ok)
	require.Equal(t, proxyUUID, got)

	got, ok = configMCPProxyUUID(&models.AgentConfiguration{UUID: configUUID})
	require.False(t, ok)
	require.Equal(t, uuid.Nil, got)
}

// An update excludes a BOUND environment the request drops — the CLI's `unset --env prod`
// re-sends GET's set minus prod, and prod must stay removed.
func TestMCPScopeExclusions_UpdateExcludesDroppedBoundEnvironment(t *testing.T) {
	configUUID := uuid.New()
	devEnv, prodEnv := uuid.New(), uuid.New()
	bound := []models.EnvAgentMCPMapping{
		{ConfigUUID: configUUID, EnvironmentUUID: devEnv},
		{ConfigUUID: configUUID, EnvironmentUUID: prodEnv},
	}

	got := mcpScopeExclusions(bound, nil, map[uuid.UUID]struct{}{devEnv: {}})

	require.Equal(t, []uuid.UUID{prodEnv}, got)
}

// T8 regression: GET lists bound environments only, so a GET-then-PUT round trip (every CLI
// `set` and `unset`) never names an environment that is configured but not yet bound. Its
// absence is not a choice, and excluding it would stop it from ever being bound — the exact
// bug this design fixes.
func TestMCPScopeExclusions_UpdateKeepsConfiguredButUnboundEnvironments(t *testing.T) {
	configUUID := uuid.New()
	devEnv := uuid.New() // only dev is bound; stage and prod are var-rows-only and absent from GET

	got := mcpScopeExclusions(
		[]models.EnvAgentMCPMapping{{ConfigUUID: configUUID, EnvironmentUUID: devEnv}},
		nil, map[uuid.UUID]struct{}{devEnv: {}})

	require.Empty(t, got, "unbound environments the client never saw must stay in scope")
}

// A per-environment create (`amctl agent mcp set --env dev` on a new connection) must stay
// narrow: the rest of the pipeline is excluded, so the reconcile never binds the connection
// into stage or production behind the user's back.
func TestMCPScopeExclusions_SingleEnvCreateExcludesRestOfPipeline(t *testing.T) {
	devEnv, stageEnv, prodEnv := uuid.New(), uuid.New(), uuid.New()
	pipeline := map[uuid.UUID]struct{}{devEnv: {}, stageEnv: {}, prodEnv: {}}

	got := mcpScopeExclusions(nil, pipeline, map[uuid.UUID]struct{}{devEnv: {}})

	require.ElementsMatch(t, []uuid.UUID{stageEnv, prodEnv}, got)
}

// The case this design exists for: a connection attached while the pipeline held only its
// first environment. Environments added afterwards were never omitted by any request, so a
// later reconcile can bind them.
func TestMCPScopeExclusions_EnvironmentsAddedLaterAreNotExcluded(t *testing.T) {
	defaultEnv := uuid.New()

	got := mcpScopeExclusions(nil,
		map[uuid.UUID]struct{}{defaultEnv: {}},
		map[uuid.UUID]struct{}{defaultEnv: {}})

	require.Empty(t, got, "stage did not exist yet, so nothing may be recorded against it")
}

// One connection, one proxy. Mixed proxies across environments left nothing to record as
// the connection's reference, and the reconcile then bound the dissenting environment to
// whichever proxy the existing mapping rows named — overriding an explicit choice.
func TestRequireSingleMCPProxy_RejectsMixedProxies(t *testing.T) {
	p1 := &models.MCPProxy{UUID: uuid.New(), Configuration: models.MCPProxyConfig{Name: "kb-dev"}}
	p2 := &models.MCPProxy{UUID: uuid.New(), Configuration: models.MCPProxyConfig{Name: "kb-prod"}}

	err := requireSingleMCPProxy(map[string]*models.MCPProxy{"dev": p1, "prod": p2})

	require.ErrorIs(t, err, utils.ErrInvalidInput, "must surface as a 400, not a 500")
}

func TestRequireSingleMCPProxy_AcceptsOneProxyEverywhere(t *testing.T) {
	p1 := &models.MCPProxy{UUID: uuid.New()}

	require.NoError(t, requireSingleMCPProxy(map[string]*models.MCPProxy{"dev": p1, "stage": p1, "prod": p1}))
	require.NoError(t, requireSingleMCPProxy(map[string]*models.MCPProxy{"dev": p1}))
	require.NoError(t, requireSingleMCPProxy(nil))
}

// T9 regression: a connection from before exclusions existed has no scope marker. Its empty
// exclusion set must not read as "in scope everywhere", or the first reconcile after upgrade
// binds a deliberately dev-only connection into stage and production. It keeps the old rule.
func TestBoundMCPScope_UnrecordedConnectionKeepsVarRowRule(t *testing.T) {
	configUUID := uuid.New()
	devEnv, stageEnv, prodEnv := uuid.New(), uuid.New(), uuid.New()
	legacy := &models.AgentConfiguration{UUID: configUUID, EnvVariables: mcpVarRows(configUUID, devEnv)}
	pipeline := mcpPipelineEnvs{envs: map[uuid.UUID]struct{}{devEnv: {}, stageEnv: {}, prodEnv: {}}, restrict: true}

	got := boundMCPScope([]uuid.UUID{stageEnv, prodEnv}, legacy, pipeline)

	require.Empty(t, got, "an unmarked connection must not widen past where it has env var rows")
}

// Once the scope is recorded, the pipeline (minus exclusions, applied earlier) is the scope,
// so an environment added after attach is bindable even with no env var rows there.
func TestBoundMCPScope_RecordedConnectionUsesPipeline(t *testing.T) {
	configUUID := uuid.New()
	devEnv, stageEnv := uuid.New(), uuid.New()
	recorded := &models.AgentConfiguration{
		UUID:         configUUID,
		EnvVariables: mcpVarRows(configUUID, devEnv),
		MCPScope:     &models.AgentMCPConfigScope{ConfigUUID: configUUID},
	}
	pipeline := mcpPipelineEnvs{envs: map[uuid.UUID]struct{}{devEnv: {}, stageEnv: {}}, restrict: true}

	got := boundMCPScope([]uuid.UUID{stageEnv}, recorded, pipeline)

	require.Equal(t, []uuid.UUID{stageEnv}, got)
}

// CodeRabbit regression: the first update of a connection that predates migration050 sets its
// scope marker, so it must also write down the old var-row rule as exclusions. Without them a
// dev-only connection edited once (CLI set re-sends {dev}) would read as "whole pipeline" and
// be bound, with keys minted, into stage and production by the next reconcile.
func TestRecordScope_LegacyUpdateExcludesPipelineEnvsWithoutVarRows(t *testing.T) {
	configUUID := uuid.New()
	devEnv, stageEnv, prodEnv := uuid.New(), uuid.New(), uuid.New()
	legacy := &models.AgentConfiguration{
		UUID:           configUUID,
		EnvMCPMappings: []models.EnvAgentMCPMapping{{ConfigUUID: configUUID, EnvironmentUUID: devEnv}},
		EnvVariables:   mcpVarRows(configUUID, devEnv),
	}
	pipeline := map[uuid.UUID]struct{}{devEnv: {}, stageEnv: {}, prodEnv: {}}
	requested := map[uuid.UUID]struct{}{devEnv: {}}

	got := mcpScopeExclusions(legacy.EnvMCPMappings, envsOutsideVarRows(pipeline, legacy.EnvVariables), requested)

	require.ElementsMatch(t, []uuid.UUID{stageEnv, prodEnv}, got)
}

// An environment the legacy connection was configured for but never bound (var rows, no
// mapping) was in scope under the old rule, so recording the scope must keep it in — even
// though the GET-then-PUT request cannot name it.
func TestRecordScope_LegacyUpdateKeepsConfiguredButUnboundEnvs(t *testing.T) {
	configUUID := uuid.New()
	devEnv, stageEnv, prodEnv := uuid.New(), uuid.New(), uuid.New()
	legacy := &models.AgentConfiguration{
		UUID:           configUUID,
		EnvMCPMappings: []models.EnvAgentMCPMapping{{ConfigUUID: configUUID, EnvironmentUUID: devEnv}},
		EnvVariables:   mcpVarRows(configUUID, devEnv, stageEnv),
	}
	pipeline := map[uuid.UUID]struct{}{devEnv: {}, stageEnv: {}, prodEnv: {}}
	requested := map[uuid.UUID]struct{}{devEnv: {}}

	got := mcpScopeExclusions(legacy.EnvMCPMappings, envsOutsideVarRows(pipeline, legacy.EnvVariables), requested)

	require.Equal(t, []uuid.UUID{prodEnv}, got)
}

// mcpKeyAuditBroadcaster is a key broadcaster backed by mocks: one gateway, and a key
// store that accepts every write.
func mcpKeyAuditBroadcaster(storedKeys ...models.StoredAPIKey) (*apiKeyBroadcaster, *repomocks.APIKeyRepositoryMock) {
	repo := &repomocks.APIKeyRepositoryMock{}
	repo.TransactionFunc = func(_ context.Context, fn func(repositories.APIKeyRepository, *gorm.DB) error) error {
		return fn(repo, &gorm.DB{})
	}
	repo.UpsertFunc = func(*models.StoredAPIKey) error { return nil }
	repo.DeleteFunc = func(string, string) error { return nil }
	repo.ListByArtifactFunc = func(context.Context, string) ([]models.StoredAPIKey, error) { return storedKeys, nil }
	gatewayRepo := &repomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*models.Gateway, error) {
			return []*models.Gateway{{UUID: uuid.New()}}, nil
		},
	}
	return &apiKeyBroadcaster{
		gatewayRepo:    gatewayRepo,
		gatewayService: NewGatewayEventsService(&stubEventHub{}),
		apiKeyRepo:     repo,
	}, repo
}

// refusingRevokeRecorder accepts every record except the intent to revoke a key.
type refusingRevokeRecorder struct{}

func (refusingRevokeRecorder) Record(context.Context, audit.Event) {}

func (refusingRevokeRecorder) RecordSync(_ context.Context, e audit.Event) error {
	if e.Action == audit.ActionAPIKeyRevoke {
		return errors.New("audit store unavailable")
	}
	return nil
}

func (refusingRevokeRecorder) Close(context.Context) error { return nil }

func mcpKeyAuditEvents(events []audit.Event, action audit.Action) []audit.Event {
	var out []audit.Event
	for _, e := range events {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// requireMCPKeyRecord checks a record names the key and its MCP-config owner, and
// carries none of the key's value.
func requireMCPKeyRecord(t *testing.T, e audit.Event, config *models.AgentConfiguration, envName, keyName, keyValue string) {
	t.Helper()
	assert.Equal(t, audit.ResourceAPIKey, e.ResourceType)
	assert.Equal(t, config.UUID.String(), e.ResourceID)
	assert.Equal(t, keyName, e.ResourceName)
	assert.Equal(t, config.ProjectName, e.ProjectName)
	assert.Equal(t, envName, e.Environment)
	assert.Equal(t, audit.APIKeyOwnerMCPConfig, e.Details["ownerType"])
	assert.Equal(t, config.Name, e.Details["ownerName"])
	assert.Equal(t, keyName, e.Details["keyName"])
	if keyValue != "" {
		raw, err := json.Marshal(e)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), keyValue, "the record must not carry the key value")
	}
}

// mcpKeyAuditEnsureFixture is a service whose mapping has no key yet, so
// ensureMCPMappingCredentials mints one, then fails to bind it to the agent's AI
// application and revokes it.
func mcpKeyAuditEnsureFixture(t *testing.T, storedKeys ...models.StoredAPIKey) (
	*agentConfigurationService, *repomocks.APIKeyRepositoryMock, *models.AgentConfiguration, *models.EnvAgentMCPMapping,
) {
	t.Helper()
	f := newMCPURLTestFixture()
	broadcaster, keyRepo := mcpKeyAuditBroadcaster(storedKeys...)
	keyRepo.GetByArtifactAndNameFunc = func(string, string) (*models.StoredAPIKey, error) {
		return nil, gorm.ErrRecordNotFound
	}
	svc := &agentConfigurationService{
		apiKeyBroadcaster: broadcaster,
		envVariableRepo: &repomocks.AgentEnvConfigVariableRepositoryMock{
			ListByConfigAndEnvFunc: func(context.Context, uuid.UUID, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
				return []models.AgentEnvConfigVariable{}, nil
			},
		},
		aiApplicationService: &AIApplicationService{appRepo: &repomocks.AIApplicationRepositoryMock{
			CreateFunc: func(context.Context, *gorm.DB, *models.AIApplication) (bool, error) {
				return false, errors.New("application store unavailable")
			},
		}},
		logger: discardLogger(),
	}
	config := &models.AgentConfiguration{UUID: uuid.New(), OUID: f.ouID, ProjectName: "proj1", AgentID: "agent1", Name: "cfg1"}
	return svc, keyRepo, config, &f.mapping
}

// ensureMCPMappingCredentials mints a mapping's key when it is missing (environment
// activation, credential reconcile). That key, and the revoke undoing it, are recorded.
func TestEnsureMCPMappingCredentials_RecordsTheKeyItMints(t *testing.T) {
	svc, keyRepo, config, mapping := mcpKeyAuditEnsureFixture(t)
	ctx, sink, flush := capturingAuditCtx(t)

	_, err := svc.ensureMCPMappingCredentials(ctx, config, mapping, "dev", config.OUID)
	require.ErrorContains(t, err, "failed to ensure AI application")
	flush()

	keyName := mcpMappingAPIKeyName(config, "dev")
	require.Len(t, keyRepo.UpsertCalls(), 1)
	creates := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyCreate)
	require.Len(t, creates, 2)
	revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
	require.Len(t, revokes, 2)
	for _, e := range append(creates, revokes...) {
		requireMCPKeyRecord(t, e, config, "dev", keyName, "")
	}

	t.Run("a failed intent record stops the key being minted", func(t *testing.T) {
		svc, keyRepo, config, mapping := mcpKeyAuditEnsureFixture(t)
		_, err := svc.ensureMCPMappingCredentials(context.Background(), config, mapping, "dev", config.OUID)
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		assert.Empty(t, keyRepo.UpsertCalls(), "no key may be stored without its record")
	})
}

// A failure after the AI application was created must not leave it behind, even when the request was
// cancelled, and must not remove one that other configurations use.
func TestEnsureMCPMappingCredentials_RemovesOnlyAnUnusedApplicationItCreated(t *testing.T) {
	tests := []struct {
		name                          string
		created, usedByOthers, noEnv  bool
		cancelRequest, wantAppRemoved bool
	}{
		{name: "created, binding fails", created: true, noEnv: true, wantAppRemoved: true},
		{name: "created, secret creation fails", created: true, wantAppRemoved: true},
		{name: "created, request cancelled", created: true, cancelRequest: true, wantAppRemoved: true},
		{name: "created, then used by another configuration", created: true, usedByOthers: true},
		{name: "already existed, binding fails", noEnv: true},
		{name: "already existed, secret creation fails"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, keyRepo, config, mapping := mcpKeyAuditEnsureFixture(t)
			keyRepo.ListByAgentEnvironmentFunc = func(ctx context.Context, _, _, _ string, _ uuid.UUID) ([]models.StoredAPIKey, error) {
				if tc.usedByOthers {
					return []models.StoredAPIKey{{UUID: uuid.New()}}, ctx.Err()
				}
				return []models.StoredAPIKey{}, ctx.Err()
			}
			removed := false
			apps := &repomocks.AIApplicationRepositoryMock{
				CreateFunc: func(context.Context, *gorm.DB, *models.AIApplication) (bool, error) { return tc.created, nil },
				GetByAgentEnvFunc: func(ctx context.Context, _, _, _, _ string) (*models.AIApplication, error) {
					return &models.AIApplication{UUID: uuid.New()}, ctx.Err()
				},
				DeleteByAgentEnvFunc: func(ctx context.Context, _ *gorm.DB, _, _, _, _ string) error {
					removed = ctx.Err() == nil
					return ctx.Err()
				},
			}
			gateways := &repomocks.GatewayRepositoryMock{
				GetByOrganizationIDFunc: func(context.Context, string) ([]*models.Gateway, error) { return []*models.Gateway{}, nil },
			}
			envs := map[string]uuid.UUID{"dev": mapping.EnvironmentUUID}
			if tc.noEnv {
				envs = nil
			}
			svc.aiApplicationService = NewAIApplicationService(apps, keyRepo, gateways, nil, environments(envs), discardLogger())
			ctx, cancel := context.WithCancel(auditableCtx(t))
			defer cancel()
			svc.secretClient = &clientmocks.SecretManagementClientMock{
				CreateSecretFunc: func(context.Context, secretmanagersvc.SecretLocation, map[string]string) (string, error) {
					if tc.cancelRequest {
						cancel()
					}
					return "", errors.New("secret store unavailable")
				},
			}

			_, err := svc.ensureMCPMappingCredentials(ctx, config, mapping, "dev", config.OUID)

			require.Error(t, err)
			assert.Equal(t, tc.wantAppRemoved, removed)
		})
	}
}

// Deleting a config, or unbinding it from an environment, revokes every key stored for
// the mapping through cleanupMCPMappingCredentials. Each revoke is recorded.
func TestCleanupMCPMappingCredentials_RecordsEachRevoke(t *testing.T) {
	svc, _, config, mapping := mcpKeyAuditEnsureFixture(t,
		models.StoredAPIKey{Name: "key-a"}, models.StoredAPIKey{Name: "key-b"})
	svc.secretClient = &clientmocks.SecretManagementClientMock{
		DeleteSecretFunc: func(context.Context, secretmanagersvc.SecretLocation, string) error { return nil },
	}
	svc.ocClient = &clientmocks.OpenChoreoClientMock{}
	ctx, sink, flush := capturingAuditCtx(t)

	require.NoError(t, svc.cleanupMCPMappingCredentials(ctx, config, mapping, "dev", config.OUID))
	flush()

	revokes := mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke)
	require.Len(t, revokes, 4, "an intent and an outcome per key")
	assert.ElementsMatch(t, []string{"key-a", "key-a", "key-b", "key-b"},
		[]string{revokes[0].ResourceName, revokes[1].ResourceName, revokes[2].ResourceName, revokes[3].ResourceName})
	for _, e := range revokes {
		requireMCPKeyRecord(t, e, config, "dev", e.ResourceName, "")
	}
}

// mcpKeyAuditTeardownFixture is mcpKeyAuditEnsureFixture with what tearing a mapping down
// needs: a transaction, and repos and a secret client that count their deletes.
func mcpKeyAuditTeardownFixture(t *testing.T) (*agentConfigurationService, *repomocks.EnvAgentMCPMappingRepositoryMock,
	*clientmocks.SecretManagementClientMock, *models.AgentConfiguration, *models.EnvAgentMCPMapping,
) {
	t.Helper()
	svc, _, config, mapping := mcpKeyAuditEnsureFixture(t, models.StoredAPIKey{Name: "key-a"})
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	svc.db = database
	mappingRepo := &repomocks.EnvAgentMCPMappingRepositoryMock{
		DeleteFunc: func(context.Context, *gorm.DB, uint) error { return nil },
	}
	svc.envMCPMappingRepo = mappingRepo
	svc.envVariableRepo = &repomocks.AgentEnvConfigVariableRepositoryMock{
		ListByConfigAndEnvFunc: func(context.Context, uuid.UUID, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
			return []models.AgentEnvConfigVariable{}, nil
		},
		DeleteByConfigAndEnvFunc: func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error { return nil },
	}
	secrets := &clientmocks.SecretManagementClientMock{
		DeleteSecretFunc: func(context.Context, secretmanagersvc.SecretLocation, string) error { return nil },
	}
	svc.secretClient = secrets
	svc.ocClient = &clientmocks.OpenChoreoClientMock{}
	return svc, mappingRepo, secrets, config, mapping
}

// Removing a mapping deletes its artifact, and with it the mapping's stored key rows. So
// when a key revoke cannot be recorded, every teardown path must stop before that delete
// and keep the mapping, its artifact and its key secret, leaving the key stored and
// revocable rather than gone with no api-key:revoke record.
func TestMCPMappingTeardown_KeepsTheMappingWhenARevokeIsRefused(t *testing.T) {
	teardowns := map[string]func(*agentConfigurationService, context.Context, *models.AgentConfiguration, *models.EnvAgentMCPMapping) error{
		"environment removal": func(svc *agentConfigurationService, ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping) error {
			return svc.removeMCPMappingEnvironment(ctx, config, mapping, "dev", config.OUID, config.ProjectName, config.AgentID, nil, externalAgentPolicy, false)
		},
		"teardown keeping env vars": func(svc *agentConfigurationService, ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping) error {
			return svc.teardownMCPMappingKeepEnvVars(ctx, config, mapping, "dev", config.OUID)
		},
		"partial activation rollback": func(svc *agentConfigurationService, ctx context.Context, config *models.AgentConfiguration, mapping *models.EnvAgentMCPMapping) error {
			svc.cleanupNewMCPMapping(ctx, config, mapping, "dev", config.OUID, true)
			return nil
		},
	}
	for name, teardown := range teardowns {
		t.Run(name, func(t *testing.T) {
			svc, mappingRepo, secrets, config, mapping := mcpKeyAuditTeardownFixture(t)
			mapping.ID = 7

			err := teardown(svc, context.Background(), config, mapping)
			if name != "partial activation rollback" {
				require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
			}
			assert.Empty(t, mappingRepo.DeleteCalls(), "the mapping, and so its key rows, must be kept")
			assert.Empty(t, secrets.DeleteSecretCalls(), "the key's secret must be kept with it")

			ctx, sink, flush := capturingAuditCtx(t)
			require.NoError(t, teardown(svc, ctx, config, mapping))
			flush()
			assert.Len(t, mappingRepo.DeleteCalls(), 1, "a recorded revoke lets the teardown go on")
			assert.Len(t, mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke), 2)
		})
	}
}

// A create that fails in a later environment cleans up the mappings the earlier ones
// completed: every key is revoked, and once the rows are deleted every mapping's key secret
// goes too. When the rows cannot be deleted, the error is returned and the secrets are kept.
func TestCleanupMCPConfig_DeletesEveryEnvironmentsKeySecret(t *testing.T) {
	setup := func(t *testing.T, deleteErr error) (*agentConfigurationService, *clientmocks.SecretManagementClientMock,
		*models.AgentConfiguration, map[string]*models.EnvironmentResponse,
	) {
		t.Helper()
		svc, mappingRepo, secrets, config, mapping := mcpKeyAuditTeardownFixture(t)
		stage := *mapping
		stage.EnvironmentUUID = uuid.New()
		stage.ArtifactUUID = uuid.New()
		mappingRepo.ListByConfigFunc = func(context.Context, uuid.UUID) ([]models.EnvAgentMCPMapping, error) {
			return []models.EnvAgentMCPMapping{*mapping, stage}, nil
		}
		svc.agentConfigRepo = &repomocks.AgentConfigurationRepositoryMock{
			DeleteFunc: func(context.Context, *gorm.DB, uuid.UUID, string) error { return deleteErr },
		}
		envMap := map[string]*models.EnvironmentResponse{
			"dev":   {Name: "dev", UUID: mapping.EnvironmentUUID.String()},
			"stage": {Name: "stage", UUID: stage.EnvironmentUUID.String()},
		}
		return svc, secrets, config, envMap
	}

	svc, secrets, config, envMap := setup(t, nil)
	ctx, sink, flush := capturingAuditCtx(t)
	require.NoError(t, svc.cleanupMCPConfig(ctx, config, config.OUID, envMap))
	flush()
	assert.Len(t, mcpKeyAuditEvents(sink.captured(), audit.ActionAPIKeyRevoke), 4, "an intent and an outcome per environment's key")
	var deleted []string
	for _, call := range secrets.DeleteSecretCalls() {
		deleted = append(deleted, call.Location.EnvironmentName)
	}
	assert.ElementsMatch(t, []string{"dev", "stage"}, deleted)

	t.Run("a failed delete is returned and keeps the secrets", func(t *testing.T) {
		svc, secrets, config, envMap := setup(t, errors.New("database unavailable"))
		ctx, _, flush := capturingAuditCtx(t)
		require.ErrorContains(t, svc.cleanupMCPConfig(ctx, config, config.OUID, envMap), "database unavailable")
		flush()
		assert.Empty(t, secrets.DeleteSecretCalls())
	})
}
