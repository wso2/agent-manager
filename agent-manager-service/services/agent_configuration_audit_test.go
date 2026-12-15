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

package services

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

// capturingSink keeps every event written so a test can assert on the record
// itself rather than on the call that produced it.
type capturingSink struct {
	mu     sync.Mutex
	events []audit.Event
}

func (c *capturingSink) Name() string { return "capturing" }

func (c *capturingSink) Write(_ context.Context, events []audit.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, events...)
	return nil
}

func (c *capturingSink) captured() []audit.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.events)
}

// capturingAuditCtx returns a context whose recorder writes into the returned
// sink, plus the flush that has to run before the events can be read. The
// recorder is buffered, so without the flush a test races the writer goroutine.
func capturingAuditCtx(t *testing.T) (context.Context, *capturingSink, func()) {
	t.Helper()
	sink := &capturingSink{}
	rec := audit.NewRecorder(sink, discardLogger(), audit.Config{BatchSize: 1})
	ctx := audit.WithRecorder(context.Background(), rec)
	return ctx, sink, func() {
		require.NoError(t, rec.Close(context.Background()))
	}
}

func findEvent(events []audit.Event, action audit.Action) (audit.Event, bool) {
	for _, e := range events {
		if e.Action == action {
			return e, true
		}
	}
	return audit.Event{}, false
}

// TestConfigUpdateRecordNamesTheConfigWithoutARename is the regression for a
// record that could not identify what it described.
//
// req.Name is empty on any update that is not a rename, and the record was
// built from the request — so a description-only or mappings-only update
// produced a record whose resource name and configName were both "". "Someone
// changed a configuration" is not an answer; the record has to say which.
func TestConfigUpdateRecordNamesTheConfigWithoutARename(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	configUUID := uuid.New()
	existing := &models.AgentConfiguration{UUID: configUUID, Name: "production-llm"}

	svc.recordConfigUpdate(ctx, configUUID, "ou-1", "proj", "agent",
		existing, models.UpdateAgentModelConfigRequest{Description: "new description"})

	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigUpdate)
	require.True(t, ok, "a successful configuration update must be recorded")
	require.Equal(t, "production-llm", e.ResourceName,
		"resource name must fall back to the stored name when the request is not a rename")
	require.Equal(t, "production-llm", e.Details["configName"],
		"configName must fall back to the stored name when the request is not a rename")
	require.Equal(t, []string{"description"}, e.Details["updatedFields"])
}

// TestConfigUpdateRecordPrefersTheNewNameOnRename keeps the fallback from
// hiding a rename: when the request does carry a name, that is the name the
// configuration now has, and it is what the record must show.
func TestConfigUpdateRecordPrefersTheNewNameOnRename(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	configUUID := uuid.New()
	existing := &models.AgentConfiguration{UUID: configUUID, Name: "old-name"}

	svc.recordConfigUpdate(ctx, configUUID, "ou-1", "proj", "agent",
		existing, models.UpdateAgentModelConfigRequest{Name: "new-name"})

	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigUpdate)
	require.True(t, ok)
	require.Equal(t, "new-name", e.ResourceName)
	require.Equal(t, []string{"name"}, e.Details["updatedFields"])
}

// TestConfigUpdateRecordListsEveryChangedField pins updatedFields to what the
// request actually changed. environmentVariables was absent from the list, so a
// record could report an update that named none of what it altered.
func TestConfigUpdateRecordListsEveryChangedField(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	configUUID := uuid.New()
	existing := &models.AgentConfiguration{UUID: configUUID, Name: "cfg"}

	svc.recordConfigUpdate(ctx, configUUID, "ou-1", "proj", "agent", existing,
		models.UpdateAgentModelConfigRequest{
			Name:                 "cfg2",
			Description:          "d",
			EnvMappings:          map[string]models.EnvModelConfigRequest{},
			EnvironmentVariables: []models.EnvironmentVariableConfig{{}},
		})

	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigUpdate)
	require.True(t, ok)
	require.ElementsMatch(t,
		[]string{"name", "description", "envMappings", "environmentVariables"},
		e.Details["updatedFields"],
		"every changed field must appear; environmentVariables was previously omitted")
}

// TestConfigUpdateRecordSurvivesAMissingExistingConfig guards the fallback
// itself: recording must never panic on the path it exists to serve.
func TestConfigUpdateRecordSurvivesAMissingExistingConfig(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	require.NotPanics(t, func() {
		svc.recordConfigUpdate(ctx, uuid.New(), "ou-1", "proj", "agent",
			nil, models.UpdateAgentModelConfigRequest{Description: "d"})
	})

	flush()

	_, ok := findEvent(sink.captured(), audit.ActionAgentConfigUpdate)
	require.True(t, ok, "a record must still be emitted, even unnamed")
}

// TestConfigCreateRecordNamesWhatWasAdded is the record that was missing:
// adding a config to an agent left only its api-key:create records, which
// say a key was minted but not that a config was added, to which agent, or
// what it binds.
func TestConfigCreateRecordNamesWhatWasAdded(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	req := models.CreateAgentModelConfigRequest{
		Name: "openai-config",
		Type: models.AgentConfigTypeLLM,
		EnvMappings: map[string]models.EnvModelConfigRequest{
			"production":  {ProviderName: "openai-prod"},
			"development": {ProviderName: "openai-dev"},
			"staging":     {ProviderName: "openai-dev"},
		},
	}
	created := &models.AgentModelConfigResponse{UUID: "cfg-1", Name: "openai-config", Type: models.AgentConfigTypeLLM}

	svc.recordConfigCreate(ctx, "ou-1", "proj", "agent", req, created)
	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigCreate)
	require.True(t, ok, "adding a config must be recorded as agent-config:create")
	require.Equal(t, "agent-config", e.ResourceType)
	require.Equal(t, "cfg-1", e.ResourceID)
	require.Equal(t, "openai-config", e.ResourceName)
	require.Equal(t, "proj", e.ProjectName)
	require.Equal(t, "agent", e.Details["agentName"])
	require.Equal(t, "llm", e.Details["configType"])
	require.EqualValues(t, 3, e.Details["environmentCount"])
	require.Equal(t, []string{"openai-dev", "openai-prod"}, e.Details["providerNames"],
		"provider names are listed once each, sorted")
}

// TestConfigCreateRecordCarriesNoCredential pins what the record may hold. A
// config's request carries per-environment policies and resilience settings,
// and creating it mints keys; none of that belongs in this record.
func TestConfigCreateRecordCarriesNoCredential(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	req := models.CreateAgentModelConfigRequest{
		Name: "mcp-config", Type: models.AgentConfigTypeMCP,
		EnvMappings: map[string]models.EnvModelConfigRequest{"dev": {ProviderName: "github-mcp"}},
	}
	svc.recordConfigCreate(ctx, "ou-1", "proj", "agent", req,
		&models.AgentModelConfigResponse{UUID: "cfg-2", Name: "mcp-config", Type: models.AgentConfigTypeMCP})
	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigCreate)
	require.True(t, ok)
	require.ElementsMatch(t,
		[]string{"agentName", "configName", "configType", "environmentCount", "providerNames"},
		keysOf(e.Details), "only names and counts; no policies, keys or secret references")
	_, dropped := e.Details["_droppedKeys"]
	require.False(t, dropped, "every detail written must be declared in the action's schema")
}

// TestConfigCreateRecordSkipsANilResponse keeps a defensive path quiet: with
// nothing created there is nothing to record.
func TestConfigCreateRecordSkipsANilResponse(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	svc.recordConfigCreate(ctx, "ou-1", "proj", "agent", models.CreateAgentModelConfigRequest{}, nil)
	flush()

	_, ok := findEvent(sink.captured(), audit.ActionAgentConfigCreate)
	require.False(t, ok)
}

// TestConfigDeleteRecordSaysWhichKindOfConfig covers MCP configs, whose removal
// was recorded only as the route's agent:delete, which reads as if the agent
// itself was deleted.
func TestConfigDeleteRecordSaysWhichKindOfConfig(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	config := &models.AgentConfiguration{
		UUID: uuid.New(), Name: "github-tools", TypeID: models.AgentConfigTypeIDMCP,
		EnvMCPMappings: []models.EnvAgentMCPMapping{
			{EnvironmentUUID: uuid.New(), MCPProxy: &models.MCPProxy{Artifact: &models.Artifact{Handle: "github-mcp"}}},
			{EnvironmentUUID: uuid.New(), MCPProxy: &models.MCPProxy{Artifact: &models.Artifact{Handle: "github-mcp"}}},
		},
	}
	svc := &agentConfigurationService{logger: discardLogger()}
	svc.recordConfigDelete(ctx, "ou-1", "proj", "agent", config, 2)
	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigDelete)
	require.True(t, ok)
	require.Equal(t, "github-tools", e.ResourceName)
	require.Equal(t, "mcp", e.Details["configType"])
	require.EqualValues(t, 2, e.Details["environmentCount"])
	require.Equal(t, []string{"github-mcp"}, e.Details["providerNames"],
		"the deleted config's proxy is named, once")
}

// TestConfigDeleteRecordNamesAReferencedProxyWithNoMappings covers an MCP config whose
// proxy is not deployable in any environment yet: it has no environment mappings, only
// the config-level proxy reference, and the record still names that proxy.
func TestConfigDeleteRecordNamesAReferencedProxyWithNoMappings(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	proxyUUID := uuid.New()
	proxies := &repomocks.MCPProxyRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, ouID string) (*models.MCPProxy, error) {
			require.Equal(t, proxyUUID.String(), id)
			require.Equal(t, "ou-1", ouID)
			return &models.MCPProxy{Artifact: &models.Artifact{Handle: "github-mcp"}}, nil
		},
	}
	svc := &agentConfigurationService{logger: discardLogger(), mcpProxyRepo: proxies}
	config := &models.AgentConfiguration{
		UUID: uuid.New(), Name: "github-tools", TypeID: models.AgentConfigTypeIDMCP,
		MCPProxyRef: &models.AgentMCPConfigProxy{MCPProxyUUID: proxyUUID},
	}
	svc.recordConfigDelete(ctx, "ou-1", "proj", "agent", config, 0)
	svc.recordConfigUpdate(ctx, config.UUID, "ou-1", "proj", "agent", config,
		models.UpdateAgentModelConfigRequest{Description: "new description"})
	flush()

	deleted, ok := findEvent(sink.captured(), audit.ActionAgentConfigDelete)
	require.True(t, ok)
	require.Equal(t, []string{"github-mcp"}, deleted.Details["providerNames"])
	updated, ok := findEvent(sink.captured(), audit.ActionAgentConfigUpdate)
	require.True(t, ok)
	require.Equal(t, []string{"github-mcp"}, updated.Details["providerNames"])
	require.EqualValues(t, 0, updated.Details["environmentCount"])
}

// TestConfigDeleteRecordNamesTheLLMProviders names an LLM config's providers by
// handle, looked up from the proxies its mappings hold.
func TestConfigDeleteRecordNamesTheLLMProviders(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	openai, anthropic := uuid.New(), uuid.New()
	handles := map[string]string{openai.String(): "openai", anthropic.String(): "anthropic"}
	svc := &agentConfigurationService{logger: discardLogger(), llmProviderRepo: &repomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(id, _ string) (*models.LLMProvider, error) {
			return &models.LLMProvider{Artifact: &models.Artifact{Handle: handles[id]}}, nil
		},
	}}
	config := &models.AgentConfiguration{
		UUID: uuid.New(), Name: "models", TypeID: models.AgentConfigTypeIDLLM, OUID: "ou-1",
		EnvMappings: []models.EnvAgentModelMapping{
			{EnvironmentUUID: uuid.New(), LLMProxy: &models.LLMProxy{ProviderUUID: openai}},
			{EnvironmentUUID: uuid.New(), LLMProxy: &models.LLMProxy{ProviderUUID: anthropic}},
			{EnvironmentUUID: uuid.New(), LLMProxy: &models.LLMProxy{ProviderUUID: openai}},
		},
	}
	svc.recordConfigDelete(ctx, "ou-1", "proj", "agent", config, 3)
	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigDelete)
	require.True(t, ok)
	require.Equal(t, "llm", e.Details["configType"])
	require.Equal(t, []string{"anthropic", "openai"}, e.Details["providerNames"])
	require.Len(t, svc.llmProviderRepo.(*repomocks.LLMProviderRepositoryMock).GetByUUIDCalls(), 2,
		"each provider is looked up once")
}

// TestConfigUpdateRecordWithoutMappingsNamesTheStoredBinding covers an update
// that changes only names or variables: the config still binds what it did.
func TestConfigUpdateRecordWithoutMappingsNamesTheStoredBinding(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	existing := &models.AgentConfiguration{
		UUID: uuid.New(), Name: "github-tools", TypeID: models.AgentConfigTypeIDMCP,
		EnvMCPMappings: []models.EnvAgentMCPMapping{
			{EnvironmentUUID: uuid.New(), MCPProxy: &models.MCPProxy{Configuration: models.MCPProxyConfig{Name: "github-mcp"}}},
		},
	}
	svc.recordConfigUpdate(ctx, existing.UUID, "ou-1", "proj", "agent", existing,
		models.UpdateAgentModelConfigRequest{Description: "new description"})
	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigUpdate)
	require.True(t, ok)
	require.EqualValues(t, 1, e.Details["environmentCount"])
	require.Equal(t, []string{"github-mcp"}, e.Details["providerNames"])
}

// TestConfigUpdateRecordNamesTheTypeAndNewProviders covers the provider switch
// a config update can make: which providers the config binds after the change.
func TestConfigUpdateRecordNamesTheTypeAndNewProviders(t *testing.T) {
	ctx, sink, flush := capturingAuditCtx(t)

	svc := &agentConfigurationService{logger: discardLogger()}
	existing := &models.AgentConfiguration{UUID: uuid.New(), Name: "cfg", TypeID: models.AgentConfigTypeIDLLM}
	svc.recordConfigUpdate(ctx, existing.UUID, "ou-1", "proj", "agent", existing,
		models.UpdateAgentModelConfigRequest{
			EnvMappings: map[string]models.EnvModelConfigRequest{"dev": {ProviderName: "anthropic"}},
		})
	flush()

	e, ok := findEvent(sink.captured(), audit.ActionAgentConfigUpdate)
	require.True(t, ok)
	require.Equal(t, "llm", e.Details["configType"])
	require.Equal(t, []string{"anthropic"}, e.Details["providerNames"])
	require.EqualValues(t, 1, e.Details["environmentCount"], "the requested mappings replace the stored ones")
}

func keysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
