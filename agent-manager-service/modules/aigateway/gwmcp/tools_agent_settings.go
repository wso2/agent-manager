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

package gwmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// The REST agent settings and agent card writes record these actions.
var (
	agentDeploySettingsAction = auditAction("agent:update_deploy_settings")
	agentRefreshCardAction    = auditAction("agent:refresh_card")
)

type agentRefInput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
}

type setAgentDeploySettingsInput struct {
	ProjectName string          `json:"project_name"`
	AgentName   string          `json:"agent_name"`
	Settings    json.RawMessage `json:"settings"`
}

type agentCardOutput struct {
	ProjectName string         `json:"project_name"`
	AgentName   string         `json:"agent_name"`
	Environment string         `json:"environment"`
	Source      string         `json:"source"`
	Status      string         `json:"status"`
	SourceURL   string         `json:"source_url,omitempty"`
	LastError   string         `json:"last_error,omitempty"`
	FetchedAt   *time.Time     `json:"fetched_at,omitempty"`
	Card        map[string]any `json:"card,omitempty"`
}

type agentRefreshOutput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
	Refreshed   bool   `json:"refreshed"`
	Note        string `json:"note"`
}

type agentSettingsUpdatedOutput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
	Environment string `json:"environment"`
	Updated     bool   `json:"updated"`
	// Settings are the agent's settings after the change.
	Settings any `json:"settings,omitempty"`
}

func agentRefSchema() map[string]any {
	return createSchema(agentConfigProps(nil), []string{"project_name", "agent_name"})
}

// registerAgentSettingsTools registers an agent's gateway settings and A2A card tools, all in the default environment
// as the REST routes are.
func (t *Tools) registerAgentSettingsTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "get_agent_configurations",
		Description: "Get an agent's gateway settings in the default environment: auto-instrumentation, API key or OAuth security on its endpoint, " +
			"CORS, and the response timeout. An agent with none stored gets the defaults.",
		InputSchema: agentRefSchema(),
	}, "", getAgentConfigurations(t), gwperm.AgentRead)

	addTool(reg, toolDef{
		Name: "set_agent_deploy_settings",
		Description: "Change an agent's gateway settings in the default environment; fields left out keep their values. " +
			"Call get_agent_configurations first to see the current settings. Needs amp:ai_gateway:deploy:non_production as well as agent:update.",
		InputSchema: createSchema(agentConfigProps(map[string]any{
			"settings": map[string]any{
				"type": "object",
				"description": "Required. The settings to change: enableAutoInstrumentation (bool), " +
					"enableApiKeySecurity (bool), enableOAuthSecurity (bool; not with API key security), " +
					"oauthConfig {issuers, audiences, headerName, authHeaderPrefix, forwardToken}, corsConfig {allowOrigins, allowMethods, allowHeaders, exposeHeaders, maxAge, allowCredentials}, " +
					"agentCardCorsConfig, resilienceTimeoutSeconds (int). Unknown fields are refused.",
			},
		}), []string{"project_name", "agent_name", "settings"}),
	}, agentDeploySettingsAction, setAgentDeploySettings(t), gwperm.AgentUpdate)

	addTool(reg, toolDef{
		Name: "get_agent_card",
		Description: "Get an A2A agent's stored agent card in the default environment: where it comes from, whether the last fetch worked, and the card itself. " +
			"Values of credential-named fields are shown as \"[redacted]\".",
		InputSchema: agentRefSchema(),
	}, "", getAgentCard(t), gwperm.AgentRead)

	addTool(reg, toolDef{
		Name: "refresh_agent_card",
		Description: "Fetch an A2A agent's card again from its source in the default environment, then call get_agent_card to see it. " +
			"Needs amp:ai_gateway:deploy:non_production as well as agent:update.",
		InputSchema: agentRefSchema(),
	}, agentRefreshCardAction, refreshAgentCard(t), gwperm.AgentUpdate)
}

// requirePermission checks a second permission the REST route requires beside its first: a tool is registered
// under one, so the handler checks the other.
func requirePermission(ctx context.Context, t *Tools, toolName, perm string) error {
	if t.Can == nil || !t.Can(ctx, short(perm)) {
		// The refusal's record names what was missing, as the REST routes' refusals do.
		modkit.AuditDetail(ctx, "reason", "missing-scope")
		modkit.AuditDetail(ctx, "missingScope", gwperm.Scope(perm))
		return refuse(fmt.Errorf("%s: forbidden: this needs the amp:%s permission as well", toolName, perm))
	}
	return nil
}

func getAgentConfigurations(t *Tools) func(context.Context, agentRefInput) (any, error) {
	return func(ctx context.Context, in agentRefInput) (any, error) {
		project, agent, err := requireProjectAgent(in.ProjectName, in.AgentName)
		if err != nil {
			return nil, err
		}
		resp, err := t.AgentSettings.AgentConfigurations(ctx, modkit.OrgID(ctx), project, agent)
		if err != nil {
			return nil, wrapToolError("get_agent_configurations", err)
		}
		return redactedSettings(resp)
	}
}

// redactedSettings renders the settings with the value of any credential-named field replaced. The settings hold no
// credential today; this keeps one added later out of the output.
func redactedSettings(resp *apiv1.AgentConfigurationResponse) (any, error) {
	if resp == nil {
		return nil, errors.New("agent service returned empty settings")
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return redactDocument(doc), nil
}

// redactDocument replaces the value of any credential-named field in a settings or card document, a field named for a
// credential header such as Authorization included, and the value of any {"name": ..., "value": ...} entry naming a
// credential header. Unlike redactCredentialParams it descends into a credential-named object or list and keeps a
// boolean, so a flag such as enableApiKeySecurity or a security scheme named apiKey stays readable while any string or
// number under them is hidden. doc itself is left as it is.
func redactDocument(doc map[string]any) map[string]any {
	out, _ := redactDocumentValue(doc, false).(map[string]any)
	return out
}

// isCredentialField reports whether a document field holds a credential by its name.
func isCredentialField(name string) bool {
	return isCredentialName(name) || isCredentialHeaderName(name)
}

func redactDocumentValue(value any, credential bool) any {
	switch v := value.(type) {
	case map[string]any:
		header := isCredentialHeaderEntry(v)
		out := make(map[string]any, len(v))
		for name, item := range v {
			out[name] = redactDocumentValue(item, credential || isCredentialField(name) || (header && name == "value"))
		}
		return out
	case []any:
		items := make([]any, len(v))
		for i, item := range v {
			items[i] = redactDocumentValue(item, credential)
		}
		return items
	case bool, nil:
		return value
	default:
		if credential {
			return redactedValue
		}
		return value
	}
}

func setAgentDeploySettings(t *Tools) func(context.Context, setAgentDeploySettingsInput) (any, error) {
	return func(ctx context.Context, in setAgentDeploySettingsInput) (any, error) {
		const toolName = "set_agent_deploy_settings"
		project, agent, err := requireProjectAgent(in.ProjectName, in.AgentName)
		if err != nil {
			return nil, err
		}
		if len(bytes.TrimSpace(in.Settings)) == 0 {
			return nil, errors.New("settings is required: pass the fields to change as an object")
		}
		var req apiv1.UpdateAgentDeploySettingsRequest
		dec := json.NewDecoder(bytes.NewReader(in.Settings))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return nil, fmt.Errorf("settings is invalid: %w. Call get_agent_configurations to see the fields", err)
		}
		if _, end := dec.Token(); !errors.Is(end, io.EOF) {
			return nil, errors.New("settings is invalid: content after the object")
		}
		// The service keeps the pinned instrumentation version whatever the request says, so a change would be
		// reported as done and not made.
		if req.GetInstrumentationVersion() != "" {
			return nil, errors.New("settings.instrumentationVersion cannot be changed: the agent keeps its pinned version. Leave it out")
		}
		if err := requirePermission(ctx, t, toolName, gwperm.DeployNonProduction); err != nil {
			return nil, err
		}
		ouID := modkit.OrgID(ctx)
		if err := t.AgentSettings.UpdateAgentDeploySettings(ctx, ouID, project, agent, &req); err != nil {
			return nil, wrapToolError(toolName, err)
		}
		out := agentSettingsUpdatedOutput{ProjectName: project, AgentName: agent, Environment: "default", Updated: true}
		if resp, err := t.AgentSettings.AgentConfigurations(ctx, ouID, project, agent); err == nil {
			out.Settings, _ = redactedSettings(resp)
		}
		return out, nil
	}
}

func getAgentCard(t *Tools) func(context.Context, agentRefInput) (any, error) {
	return func(ctx context.Context, in agentRefInput) (any, error) {
		const toolName = "get_agent_card"
		project, agent, err := requireProjectAgent(in.ProjectName, in.AgentName)
		if err != nil {
			return nil, err
		}
		card, err := t.AgentSettings.GetAgentCard(ctx, modkit.OrgID(ctx), project, agent)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if card == nil {
			return nil, fmt.Errorf("%s: agent card service returned an empty card", toolName)
		}
		out := agentCardOutput{
			ProjectName: project, AgentName: agent, Environment: "default",
			Source: string(card.Source), Status: string(card.Status), SourceURL: redactURL(card.SourceURL), LastError: card.LastError, FetchedAt: card.FetchedAt,
		}
		if len(card.Card) > 0 {
			var body map[string]any
			dec := json.NewDecoder(bytes.NewReader(card.Card))
			dec.UseNumber()
			if err := dec.Decode(&body); err != nil {
				return nil, fmt.Errorf("%s: the stored card is not a JSON object: %w", toolName, err)
			}
			out.Card = redactDocument(body)
		}
		return out, nil
	}
}

func refreshAgentCard(t *Tools) func(context.Context, agentRefInput) (any, error) {
	return func(ctx context.Context, in agentRefInput) (any, error) {
		const toolName = "refresh_agent_card"
		project, agent, err := requireProjectAgent(in.ProjectName, in.AgentName)
		if err != nil {
			return nil, err
		}
		if err := requirePermission(ctx, t, toolName, gwperm.DeployNonProduction); err != nil {
			return nil, err
		}
		if err := t.AgentSettings.RefreshAgentCard(ctx, modkit.OrgID(ctx), project, agent); err != nil {
			return nil, wrapToolError(toolName, err)
		}
		return agentRefreshOutput{ProjectName: project, AgentName: agent, Refreshed: true, Note: "Call get_agent_card to see the card fetched."}, nil
	}
}
