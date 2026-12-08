//go:build integration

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

package tests

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// The agent registry list reads three org-wide queries. These tests run them on a real
// database: each must return only the caller's organization's rows, one row per agent
// (and environment), in a stable order.

// registryFixtures inserts rows for the agent registry queries and deletes them when the test
// ends. Foreign-key triggers are off while inserting, so a test seeds only the columns the
// queries read, not every parent row (projects, providers, gateways).
type registryFixtures struct {
	t           *testing.T
	gdb         *gorm.DB
	ouIDs       []string
	artifactIDs []uuid.UUID
	proxyIDs    []uuid.UUID
	mcpProxyIDs []uuid.UUID
}

func newRegistryFixtures(t *testing.T) *registryFixtures {
	t.Helper()
	f := &registryFixtures{t: t, gdb: db.DB(context.Background())}
	t.Cleanup(f.cleanup)
	return f
}

// org returns a new organization id, unique to this test run.
func (f *registryFixtures) org() string {
	ouID := "registry-it-" + uuid.NewString()[:8]
	f.ouIDs = append(f.ouIDs, ouID)
	return ouID
}

// insert runs the statements on one connection with foreign-key triggers off.
func (f *registryFixtures) insert(statements ...func(tx *gorm.DB) error) {
	f.t.Helper()
	require.NoError(f.t, f.gdb.Connection(func(tx *gorm.DB) error {
		if err := tx.Exec("SET session_replication_role = 'replica'").Error; err != nil {
			return err
		}
		for _, statement := range statements {
			if err := statement(tx); err != nil {
				return err
			}
		}
		return tx.Exec("SET session_replication_role = 'origin'").Error
	}))
}

// creator records that requestedBy created the agent, in one environment.
func (f *registryFixtures) creator(ouID, project, agent, environment, requestedBy string) {
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO agent_thunder_clients
			(ou_id, project_name, agent_name, environment_name, provisioning_type, requested_by)
			VALUES (?, ?, ?, ?, 'internal', ?)`, ouID, project, agent, environment, requestedBy).Error
	})
}

// creatorAt records a binding for the agent in one environment, written at the given time.
func (f *registryFixtures) creatorAt(ouID, project, agent, environment, requestedBy string, createdAt time.Time) {
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO agent_thunder_clients
			(ou_id, project_name, agent_name, environment_name, provisioning_type, requested_by, created_at)
			VALUES (?, ?, ?, ?, 'internal', ?, ?)`, ouID, project, agent, environment, requestedBy, createdAt).Error
	})
}

// artifact inserts an artifact (an LLM provider or an MCP server) and returns its id.
func (f *registryFixtures) artifact(ouID, kind, handle, name string) uuid.UUID {
	id := uuid.New()
	f.artifactIDs = append(f.artifactIDs, id)
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO artifacts (uuid, handle, name, version, kind, ou_id)
			VALUES (?, ?, ?, 'v1', ?, ?)`, id, handle, name, kind, ouID).Error
	})
	return id
}

// llmProxy inserts the proxy an agent's LLM configuration calls, for the given provider.
func (f *registryFixtures) llmProxy(providerID uuid.UUID) uuid.UUID {
	id := uuid.New()
	f.proxyIDs = append(f.proxyIDs, id)
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO llm_proxies (uuid, project_uuid, provider_uuid, configuration, openapi_spec)
			VALUES (?, ?, ?, '{}', 'a large OpenAPI spec')`, id, uuid.New(), providerID).Error
	})
	return id
}

// configuration inserts one of an agent's configurations and returns its id.
func (f *registryFixtures) configuration(ouID, project, agent string) uuid.UUID {
	id := uuid.New()
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO agent_configurations (uuid, name, agent_id, project_name, ou_id)
			VALUES (?, ?, ?, ?, ?)`, id, "config-"+id.String()[:8], agent, project, ouID).Error
	})
	return id
}

// usesLLM maps a configuration to an LLM proxy in one environment.
func (f *registryFixtures) usesLLM(config, environment, proxy uuid.UUID) {
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO env_agent_model_mapping (config_uuid, environment_uuid, llm_proxy_uuid)
			VALUES (?, ?, ?)`, config, environment, proxy).Error
	})
}

// usesMCP maps a configuration to an MCP server in one environment.
func (f *registryFixtures) usesMCP(config, environment, server uuid.UUID) {
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO env_agent_mcp_mapping (config_uuid, environment_uuid, mcp_proxy_uuid, artifact_uuid)
			VALUES (?, ?, ?, ?)`, config, environment, server, uuid.New()).Error
	})
}

// llmProvider inserts the provider row for an artifact made with artifact().
func (f *registryFixtures) llmProvider(artifactID uuid.UUID) {
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO llm_providers (uuid, template_handle, configuration, openapi_spec, model_list)
			VALUES (?, 'openai', '{}', 'a large OpenAPI spec', 'a long model list')`, artifactID).Error
	})
}

// mcpServerWithTool inserts an MCP proxy for an artifact made with artifact(), with one
// endpoint deployed in the environment and exposing one tool.
func (f *registryFixtures) mcpServerWithTool(artifactID, environment uuid.UUID, tool string) {
	endpoint := uuid.New()
	f.mcpProxyIDs = append(f.mcpProxyIDs, artifactID)
	f.insert(
		func(tx *gorm.DB) error {
			return tx.Exec(`INSERT INTO mcp_proxies (uuid, configuration) VALUES (?, '{}')`, artifactID).Error
		},
		func(tx *gorm.DB) error {
			return tx.Exec(`INSERT INTO mcp_proxy_endpoints (uuid, mcp_proxy_uuid, handle, configuration)
				VALUES (?, ?, ?, ?)`, endpoint, artifactID, "ep-"+endpoint.String()[:8],
				`{"capabilities":{"tools":[{"name":"`+tool+`"}]}}`).Error
		},
		func(tx *gorm.DB) error {
			return tx.Exec(`INSERT INTO mcp_proxy_endpoint_environments (mcp_proxy_uuid, endpoint_uuid, environment_uuid, artifact_uuid)
				VALUES (?, ?, ?, ?)`, artifactID, endpoint, environment, uuid.New()).Error
		},
	)
}

// setConfigurationType marks a configuration as "llm" or "mcp".
func (f *registryFixtures) setConfigurationType(config uuid.UUID, kind string) {
	typeID := 1
	if kind == "mcp" {
		typeID = 2
	}
	f.insert(func(tx *gorm.DB) error {
		return tx.Exec(`UPDATE agent_configurations SET type_id = ? WHERE uuid = ?`, typeID, config).Error
	})
}

func (f *registryFixtures) cleanup() {
	for _, ouID := range f.ouIDs {
		configs := f.gdb.Table("agent_configurations").Select("uuid").Where("ou_id = ?", ouID)
		f.gdb.Exec("DELETE FROM env_agent_model_mapping WHERE config_uuid IN (?)", configs)
		f.gdb.Exec("DELETE FROM env_agent_mcp_mapping WHERE config_uuid IN (?)", configs)
		f.gdb.Exec("DELETE FROM agent_configurations WHERE ou_id = ?", ouID)
		f.gdb.Exec("DELETE FROM agent_thunder_clients WHERE ou_id = ?", ouID)
	}
	if len(f.mcpProxyIDs) > 0 {
		f.gdb.Exec("DELETE FROM mcp_proxy_endpoint_environments WHERE mcp_proxy_uuid IN ?", f.mcpProxyIDs)
		f.gdb.Exec("DELETE FROM mcp_proxy_endpoints WHERE mcp_proxy_uuid IN ?", f.mcpProxyIDs)
		f.gdb.Exec("DELETE FROM mcp_proxies WHERE uuid IN ?", f.mcpProxyIDs)
	}
	if len(f.artifactIDs) > 0 {
		f.gdb.Exec("DELETE FROM llm_providers WHERE uuid IN ?", f.artifactIDs)
	}
	if len(f.proxyIDs) > 0 {
		f.gdb.Exec("DELETE FROM llm_proxies WHERE uuid IN ?", f.proxyIDs)
	}
	if len(f.artifactIDs) > 0 {
		f.gdb.Exec("DELETE FROM artifacts WHERE uuid IN ?", f.artifactIDs)
	}
}

func TestListCreatorsByOu(t *testing.T) {
	f := newRegistryFixtures(t)
	org, otherOrg := f.org(), f.org()

	// The creator is recorded in every environment; the agent is listed once.
	f.creator(org, "support", "helpdesk", "development", "user-alice")
	f.creator(org, "support", "helpdesk", "production", "user-alice")
	// The same agent name in another project is a different agent.
	f.creator(org, "sales", "helpdesk", "development", "user-bob")
	// No recorded creator: left out.
	f.creator(org, "support", "triage", "development", "")
	// Another organization's agent: never returned.
	f.creator(otherOrg, "support", "intruder", "development", "user-eve")
	created := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	// Promoted later by someone else, into an environment that sorts first: the creator is the
	// requester of the oldest binding, not the promoter.
	f.creatorAt(org, "support", "notes", "development", "user-carol", created)
	f.creatorAt(org, "support", "notes", "a-test", "user-dave", created.Add(48*time.Hour))
	// Created by a system (no requester), promoted later by someone: no known creator, so left
	// out rather than credited to the promoter.
	f.creatorAt(org, "support", "reporter", "development", "", created)
	f.creatorAt(org, "support", "reporter", "production", "user-dave", created.Add(time.Hour))

	creators, err := repositories.NewAgentThunderClientRepo(f.gdb).ListCreatorsByOu(context.Background(), org)

	require.NoError(t, err)
	assert.Equal(t, []repositories.AgentRef{
		{OUID: org, ProjectName: "sales", AgentName: "helpdesk", RequestedBy: "user-bob"},
		{OUID: org, ProjectName: "support", AgentName: "helpdesk", RequestedBy: "user-alice"},
		{OUID: org, ProjectName: "support", AgentName: "notes", RequestedBy: "user-carol"},
	}, creators)
}

func TestListAgentLLMProvidersByOu(t *testing.T) {
	f := newRegistryFixtures(t)
	org, otherOrg := f.org(), f.org()
	development, production := uuid.New(), uuid.New()

	openAI := f.llmProxy(f.artifact(org, "LlmProvider", "openai-"+org, "OpenAI"))
	anthropic := f.llmProxy(f.artifact(org, "LlmProvider", "anthropic-"+org, "Anthropic"))
	otherOrgProvider := f.llmProxy(f.artifact(otherOrg, "LlmProvider", "secret-"+otherOrg, "Other Org Provider"))

	// helpdesk uses OpenAI through two configurations in development (listed once), and
	// Anthropic in production.
	first, second := f.configuration(org, "support", "helpdesk"), f.configuration(org, "support", "helpdesk")
	f.usesLLM(first, development, openAI)
	f.usesLLM(second, development, openAI)
	f.usesLLM(first, production, anthropic)
	// Another organization's agent: never returned.
	f.usesLLM(f.configuration(otherOrg, "support", "intruder"), development, otherOrgProvider)

	providers, err := repositories.NewEnvAgentModelMappingRepository(f.gdb).ListAgentLLMProvidersByOu(context.Background(), org)

	require.NoError(t, err)
	assert.ElementsMatch(t, []repositories.AgentEnvironmentResource{
		{ProjectName: "support", AgentID: "helpdesk", EnvironmentUUID: development, Handle: "openai-" + org, Name: "OpenAI"},
		{ProjectName: "support", AgentID: "helpdesk", EnvironmentUUID: production, Handle: "anthropic-" + org, Name: "Anthropic"},
	}, providers)
	// Sorted by project, agent, then provider name.
	require.Len(t, providers, 2)
	assert.Equal(t, "Anthropic", providers[0].Name)
}

func TestListAgentMCPServersByOu(t *testing.T) {
	f := newRegistryFixtures(t)
	org, otherOrg := f.org(), f.org()
	development := uuid.New()

	notes := f.artifact(org, "Mcp", "notes-"+org, "Notes")
	calendar := f.artifact(org, "Mcp", "calendar-"+org, "Calendar")
	otherOrgServer := f.artifact(otherOrg, "Mcp", "secret-"+otherOrg, "Other Org Server")

	// helpdesk uses Notes through two configurations (listed once) and Calendar.
	first, second := f.configuration(org, "support", "helpdesk"), f.configuration(org, "support", "helpdesk")
	third := f.configuration(org, "support", "helpdesk")
	f.usesMCP(first, development, notes)
	f.usesMCP(second, development, notes)
	f.usesMCP(third, development, calendar)
	// Another organization's agent: never returned.
	f.usesMCP(f.configuration(otherOrg, "support", "intruder"), development, otherOrgServer)

	servers, err := repositories.NewEnvAgentMCPMappingRepository(f.gdb).ListAgentMCPServersByOu(context.Background(), org)

	require.NoError(t, err)
	assert.Equal(t, []repositories.AgentEnvironmentResource{
		{ProjectName: "support", AgentID: "helpdesk", EnvironmentUUID: development, Handle: "calendar-" + org, Name: "Calendar"},
		{ProjectName: "support", AgentID: "helpdesk", EnvironmentUUID: development, Handle: "notes-" + org, Name: "Notes"},
	}, servers)
}

// The overview looks up every LLM provider its configurations use in one query, scoped to the
// caller's organization.
func TestLLMProviderListByUUIDs(t *testing.T) {
	f := newRegistryFixtures(t)
	org, otherOrg := f.org(), f.org()

	openAI := f.artifact(org, "LlmProvider", "openai-"+org, "OpenAI")
	anthropic := f.artifact(org, "LlmProvider", "anthropic-"+org, "Anthropic")
	otherOrgProvider := f.artifact(otherOrg, "LlmProvider", "secret-"+otherOrg, "Other Org Provider")
	for _, id := range []uuid.UUID{openAI, anthropic, otherOrgProvider} {
		f.llmProvider(id)
	}

	providers, err := repositories.NewLLMProviderRepo(f.gdb).ListByUUIDs(context.Background(), []string{
		openAI.String(), anthropic.String(),
		otherOrgProvider.String(), // another organization's: never returned
		uuid.NewString(),          // deleted: not returned
	}, org)

	require.NoError(t, err)
	names := map[uuid.UUID]string{}
	for _, provider := range providers {
		require.NotNil(t, provider.Artifact, "each provider comes with its artifact")
		names[provider.UUID] = provider.Artifact.Name
		assert.Empty(t, provider.OpenAPISpec, "the OpenAPI spec is not read")
		assert.Empty(t, provider.ModelList, "the model list is not read")
	}
	assert.Equal(t, map[uuid.UUID]string{openAI: "OpenAI", anthropic: "Anthropic"}, names)
}

// The overview's MCP query loads each mapping's server with its name and its endpoints' tools,
// and only the agent's own MCP configurations.
func TestListMCPServersByAgent(t *testing.T) {
	f := newRegistryFixtures(t)
	org := f.org()
	development := uuid.New()

	server := f.artifact(org, "Mcp", "github-"+org, "GitHub MCP")
	f.mcpServerWithTool(server, development, "search_issues")
	config := f.configuration(org, "support", "helpdesk")
	f.setConfigurationType(config, "mcp")
	f.usesMCP(config, development, server)
	// Another agent's configuration: not returned.
	other := f.configuration(org, "support", "triage")
	f.setConfigurationType(other, "mcp")
	f.usesMCP(other, development, server)

	configs, err := repositories.NewAgentConfigurationRepository(f.gdb).ListMCPServersByAgent(context.Background(), org, "support", "helpdesk")

	require.NoError(t, err)
	require.Len(t, configs, 1)
	require.Len(t, configs[0].EnvMCPMappings, 1)
	proxy := configs[0].EnvMCPMappings[0].MCPProxy
	require.NotNil(t, proxy)
	require.NotNil(t, proxy.Artifact)
	assert.Equal(t, "GitHub MCP", proxy.Artifact.Name)
	require.Len(t, proxy.Endpoints, 1)
	require.Len(t, proxy.Endpoints[0].Environments, 1)
	assert.Equal(t, development, proxy.Endpoints[0].Environments[0].EnvironmentUUID)
	require.NotNil(t, proxy.Endpoints[0].Configuration.Capabilities)
	require.NotNil(t, proxy.Endpoints[0].Configuration.Capabilities.Tools)
	assert.Equal(t, "search_issues", (*proxy.Endpoints[0].Configuration.Capabilities.Tools)[0]["name"])
}

// The overview's LLM query loads each configuration's mappings and their proxies, without the
// proxies' OpenAPI specs.
func TestListLLMConfigsByAgent(t *testing.T) {
	f := newRegistryFixtures(t)
	org := f.org()
	development := uuid.New()

	provider := f.artifact(org, "LlmProvider", "openai-"+org, "OpenAI")
	proxy := f.llmProxy(provider)
	f.usesLLM(f.configuration(org, "support", "helpdesk"), development, proxy)
	// Another agent's configuration: not returned.
	f.usesLLM(f.configuration(org, "support", "triage"), development, proxy)

	configs, err := repositories.NewAgentConfigurationRepository(f.gdb).ListLLMConfigsByAgent(context.Background(), org, "support", "helpdesk")

	require.NoError(t, err)
	require.Len(t, configs, 1)
	require.Len(t, configs[0].EnvMappings, 1)
	llmProxy := configs[0].EnvMappings[0].LLMProxy
	require.NotNil(t, llmProxy)
	assert.Equal(t, provider, llmProxy.ProviderUUID)
	assert.Empty(t, llmProxy.OpenAPISpec, "the proxy's OpenAPI spec is not read")
}
