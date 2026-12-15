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

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	reqlogger "github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// resolveOUID returns the caller's OU ID from the token claims. Org identity
// is never taken from tool input: the token is the single source of truth,
// and services scope all data by ou_id.
func resolveOUID(ctx context.Context) string {
	if claims := jwtassertion.GetTokenClaims(ctx); claims != nil {
		return claims.OuId
	}
	return ""
}

// resolvePagination applies the standard limit/offset defaults and bounds
// shared by every paginated list tool.
func resolvePagination(limitPtr *int, offsetPtr *int) (int, int, error) {
	return resolveNamedPagination("", limitPtr, offsetPtr)
}

// resolveNamedPagination is resolvePagination for a tool that pages more than
// one list, whose arguments carry prefix (project_limit, agent_offset).
func resolveNamedPagination(prefix string, limitPtr *int, offsetPtr *int) (int, int, error) {
	limit := utils.DefaultLimit
	if limitPtr != nil {
		limit = *limitPtr
	}
	if limit < utils.MinLimit || limit > utils.MaxLimit {
		return 0, 0, fmt.Errorf("%slimit must be between %d and %d", prefix, utils.MinLimit, utils.MaxLimit)
	}
	offset := utils.DefaultOffset
	if offsetPtr != nil {
		offset = *offsetPtr
	}
	// Callers convert the offset to int32 for the services, and services add the
	// limit to it, so a larger one would wrap or overflow.
	if offset < utils.MinOffset || offset > math.MaxInt32 {
		return 0, 0, fmt.Errorf("%soffset must be between %d and %d", prefix, utils.MinOffset, math.MaxInt32)
	}
	return limit, offset, nil
}

// helper functions  that build JSON Schema snippets

// createSchema builds an object schema that refuses properties it does not
// declare. The input is unmarshalled into a struct, so an unknown property (a
// misspelled `environment` for `environments`) would otherwise be dropped and
// the default applied in its place; the SDK validates arguments against this
// schema and returns the error to the model, which can correct the call.
func createSchema(properties map[string]any, required []string) map[string]any {
	schema := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringProperty(description string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": description,
	}
}

func boolProperty(description string) map[string]any {
	return map[string]any{
		"type":        "boolean",
		"description": description,
	}
}

func intProperty(description string) map[string]any {
	return map[string]any{
		"type":        "integer",
		"description": description,
	}
}

func arrayProperty(description string, itemSchema map[string]any) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": description,
		"items":       itemSchema,
	}
}

func enumProperty(description string, values []string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": description,
		"enum":        values,
	}
}

// shared hint for org-not-found errors, used by both classification branches below
const orgNotFoundHint = "the organization on your token was not found. Re-authenticate and try again"

// custom error handling to provide more LLM-friendly error messages for common errors
func wrapToolError(toolName string, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, utils.ErrOrganizationNotFound):
		return fmt.Errorf("%s: %s", toolName, orgNotFoundHint)
	case errors.Is(err, utils.ErrProjectNotFound):
		return fmt.Errorf("%s: invalid project name. Call list_projects to see valid projects", toolName)
	case errors.Is(err, utils.ErrAgentNotFound):
		return fmt.Errorf("%s: invalid agent name. Call list_agents or list_project_agent_pairs to see valid agents", toolName)
	case errors.Is(err, utils.ErrEnvironmentNotFound):
		return fmt.Errorf("%s: invalid environment name. Call list_environments to see valid environments", toolName)
	case errors.Is(err, utils.ErrEvaluatorNotFound):
		return fmt.Errorf("%s: invalid evaluator id. Call list_evaluators to see valid evaluators", toolName)
	case errors.Is(err, utils.ErrCustomEvaluatorNotFound):
		return fmt.Errorf("%s: custom evaluator not found. Call list_evaluators to see valid evaluators", toolName)
	case errors.Is(err, utils.ErrCustomEvaluatorAlreadyExists):
		return fmt.Errorf("%s: custom evaluator already exists with this identifier or display name", toolName)
	case errors.Is(err, utils.ErrCustomEvaluatorIdentifierTaken):
		return fmt.Errorf("%s: evaluator identifier conflicts with a built-in evaluator", toolName)
	case errors.Is(err, utils.ErrMonitorNotFound):
		return fmt.Errorf("%s: monitor not found. Call list_monitors to see valid monitors", toolName)
	case errors.Is(err, utils.ErrMonitorRunNotFound):
		return fmt.Errorf("%s: monitor run not found. Call list_monitor_runs to see valid runs", toolName)
	case errors.Is(err, utils.ErrMonitorAlreadyStopped):
		return fmt.Errorf("%s: monitor is already stopped", toolName)
	case errors.Is(err, utils.ErrMonitorAlreadyActive):
		return fmt.Errorf("%s: monitor is already active", toolName)
	case errors.Is(err, utils.ErrLLMProviderNotFound):
		return fmt.Errorf("%s: LLM provider not found. Call list_llm_providers to see valid providers", toolName)
	case errors.Is(err, utils.ErrMCPProxyNotFound):
		return fmt.Errorf("%s: MCP proxy not found. Call list_mcp_proxies to see valid proxies", toolName)
	case errors.Is(err, utils.ErrAgentConfigAlreadyExists):
		return fmt.Errorf("%s: the agent already has a configuration with this name. Pass a different config_name", toolName)
	case errors.Is(err, utils.ErrNotFound):
		msg := strings.ToLower(err.Error())
		switch {
		case strings.Contains(msg, "namespace not found") || strings.Contains(msg, "organization not found"):
			return fmt.Errorf("%s: %s", toolName, orgNotFoundHint)
		case strings.Contains(msg, "project not found"):
			return fmt.Errorf("%s: invalid project name. Call list_projects to see valid projects", toolName)
		case strings.Contains(msg, "agent not found") || strings.Contains(msg, "component not found"):
			return fmt.Errorf("%s: invalid agent name. Call list_agents or list_project_agent_pairs to see valid agents", toolName)
		}
	}
	return fmt.Errorf("%s: %w", toolName, err)
}

// withToolAudit wraps a tool handler with the existing logging and, for tools
// that change state, an audit record.
//
// Read-only tools are skipped, matching the REST policy: recording every list
// call would multiply volume for little forensic gain. The action's class is
// what decides, so the decision is made once where the action is declared
// rather than repeated at each registration.
//
// target names the resource and project the call acts on, from its input, so
// the record says what changed, on success and on failure alike. addTool
// requires it for every audited action.
//
// The record is written after the handler returns so it carries the outcome.
// It is fail-open: MCP tools reach the same services as the REST routes, and
// the operations that must not proceed unrecorded already refuse inside those
// services, so refusing again here would only duplicate the check.
func withToolAudit[T any](
	toolName string,
	action audit.Action,
	target toolAuditTarget[T],
	handler func(context.Context, *gomcp.CallToolRequest, T) (*gomcp.CallToolResult, any, error),
) func(context.Context, *gomcp.CallToolRequest, T) (*gomcp.CallToolResult, any, error) {
	audited := action.Class() != audit.ClassRead

	return func(ctx context.Context, req *gomcp.CallToolRequest, input T) (*gomcp.CallToolResult, any, error) {
		// Each call gets its own scope, so the check below sees only what this
		// call recorded. One HTTP request can carry several calls (a JSON-RPC
		// batch from a client on a protocol version before 2025-06-18), and the
		// request's scope would let one call's record stand in for the next's.
		ctx, _ = audit.NewRequestScope(ctx)
		log := reqlogger.GetLogger(ctx)
		start := time.Now()
		result, meta, err := handler(ctx, req, input)
		duration := time.Since(start).Milliseconds()
		if err != nil {
			log.Error("mcp tool failed", "tool", toolName, "duration_ms", duration, "error", err)
		} else {
			log.Info("mcp tool succeeded", "tool", toolName, "duration_ms", duration)
		}

		// A handler whose service already recorded this action, with the
		// resource named, needs no second record without it. A failure is
		// always recorded here: the service records only what succeeded.
		if audited && (err != nil || !audit.RecordedInRequest(ctx, action)) {
			opts := []audit.Option{audit.SurfaceOpt(audit.SurfaceMCP)}
			if target != nil {
				opts = append(opts, target(input)...)
			}
			opts = append(opts, audit.Detail("tool", toolName), audit.Result(err))
			audit.Record(ctx, action, opts...)
		}
		reportToolUsage(ctx, req, toolName, input, err == nil && (result == nil || !result.IsError))
		return result, meta, err
	}
}

// agentAuditTarget names an agent, its project and, when one is given, the
// environment a tool acts in. The agent is named, not identified: a tool takes
// the name, and the service's own record carries the UUID where it has one.
func agentAuditTarget(projectName, agentName, environment string) []audit.Option {
	agentName = strings.TrimSpace(agentName)
	opts := []audit.Option{
		audit.ResourceNamed(audit.ResourceAgent, "", agentName),
		audit.Project(strings.TrimSpace(projectName)),
		audit.Detail("agentName", agentName),
	}
	if environment = strings.TrimSpace(environment); environment != "" {
		opts = append(opts, audit.Environment(environment))
	}
	return opts
}

// attachConfigAuditTarget names the configuration an attach tool adds to an
// agent: the config name, defaulting to the provider or proxy handle as the
// tool does, with the agent and the provider or proxy it binds as details.
func attachConfigAuditTarget(configType, projectName, agentName, target, configName string) []audit.Option {
	target = strings.TrimSpace(target)
	configName = strings.TrimSpace(configName)
	if configName == "" {
		configName = target
	}
	opts := []audit.Option{
		audit.ResourceNamed(audit.ResourceAgentConfig, "", configName),
		audit.Project(strings.TrimSpace(projectName)),
		audit.Detail("agentName", strings.TrimSpace(agentName)),
		audit.Detail("configName", configName),
		audit.Detail("configType", configType),
	}
	if target != "" {
		opts = append(opts, audit.Detail("providerNames", []string{target}))
	}
	return opts
}

// llmProviderAuditTarget names an LLM provider by the handle the tools take
// as provider_id, and the guardrails a call adds or removes, by name only:
// a guardrail's params can hold a credential and are never recorded.
func llmProviderAuditTarget(providerID string, guardrails ...string) []audit.Option {
	opts := []audit.Option{audit.ResourceNamed(audit.ResourceLLMProvider, "", strings.TrimSpace(providerID))}
	names := make([]string, 0, len(guardrails))
	for _, name := range guardrails {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	if len(names) > 0 {
		opts = append(opts, audit.Detail("guardrails", names))
	}
	return opts
}

func handleToolResult(result any, err error) (*gomcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	jsonData, err := json.Marshal(result)
	if err != nil {
		return nil, nil, err
	}
	return &gomcp.CallToolResult{
		Content: []gomcp.Content{
			&gomcp.TextContent{Text: string(jsonData)},
		},
	}, result, nil
}

func normalizeOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// credentialQueryHints are substrings of query parameter names that carry
// secrets, such as key, api-key, access_token, client_secret or sig.
var credentialQueryHints = []string{"key", "token", "secret", "pass", "auth", "sig", "credential"}

// redactURL drops what in a URL could be a credential before it reaches a
// model: userinfo, credential-named query parameters and the fragment. A URL
// that does not parse is dropped whole, since it cannot be redacted safely.
func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	u.Fragment, u.RawFragment = "", ""
	if u.RawQuery != "" {
		q := u.Query()
		for name := range q {
			lower := strings.ToLower(name)
			for _, hint := range credentialQueryHints {
				if strings.Contains(lower, hint) {
					q.Del(name)
					break
				}
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}
