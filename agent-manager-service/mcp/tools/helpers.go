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
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	reqlogger "github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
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

// routeAction is the audit action the REST route pattern, gated by perms, derives. A tool whose operation has no
// declared action constant uses it, so it records the same action as its route and one query finds both.
func routeAction(pattern string, perms ...rbac.Permission) audit.Action {
	return audit.NewRouteMeta(pattern, nil, perms).Action
}

// readOnlyTool marks a tool that changes nothing.
func readOnlyTool() *gomcp.ToolAnnotations {
	return &gomcp.ToolAnnotations{ReadOnlyHint: true}
}

// writeTool marks a tool that creates or changes a resource but deletes nothing.
func writeTool() *gomcp.ToolAnnotations {
	destructive := false
	return &gomcp.ToolAnnotations{DestructiveHint: &destructive}
}

// destructiveTool marks a tool that deletes a resource.
func destructiveTool() *gomcp.ToolAnnotations {
	destructive := true
	return &gomcp.ToolAnnotations{DestructiveHint: &destructive}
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
	case errors.Is(err, utils.ErrLLMProviderNotFound):
		return fmt.Errorf("%s: LLM provider not found. Call list_llm_providers to see valid providers", toolName)
	case errors.Is(err, utils.ErrLLMProviderExists):
		return fmt.Errorf("%s: an LLM provider with this provider_id already exists. Choose another provider_id, or call get_llm_provider to see the existing one", toolName)
	case errors.Is(err, utils.ErrLLMProviderTemplateNotFound):
		return fmt.Errorf("%s: LLM provider template not found. Call list_llm_provider_templates to see valid templates", toolName)
	case errors.Is(err, utils.ErrMCPServerNotFound):
		return fmt.Errorf("%s: MCP server not found. Call list_mcp_servers to see valid servers", toolName)
	case errors.Is(err, utils.ErrMCPServerExists):
		return fmt.Errorf("%s: an MCP server with this server_id already exists. Choose another server_id, or call get_mcp_server to see the existing one", toolName)
	case errors.Is(err, utils.ErrMCPServerUnauthorized):
		return fmt.Errorf("%s: the MCP server refused the call without a credential. This tool does not accept credentials; register or update the server in the Agent Manager console, where one can be set", toolName)
	case errors.Is(err, utils.ErrMCPServerUnreachable):
		return fmt.Errorf("%s: the MCP server URL is unreachable. Check the URL and call fetch_mcp_server_info to try it", toolName)
	case errors.Is(err, ssrf.ErrInvalidURL):
		// Only the classification: the cause can quote the URL, credential included, or name internal hosts.
		return fmt.Errorf("%s: the URL is not a publicly reachable http(s) URL: %w", toolName, ssrf.ErrInvalidURL)
	case errors.Is(err, utils.ErrTooManyMCPServerProbes):
		return fmt.Errorf("%s: too many MCP server probes are in progress. Try again shortly", toolName)
	case errors.Is(err, utils.ErrManagedFieldLocked), errors.Is(err, utils.ErrManagedByModule):
		return fmt.Errorf("%s: a module manages this resource, so it cannot be changed or deleted here: %w", toolName, err)
	case errors.Is(err, utils.ErrProjectHasAssociatedAgents):
		return fmt.Errorf("%s: the project still has agents. Call list_agents to see them and delete_agent to remove them first", toolName)
	case errors.Is(err, utils.ErrProjectAlreadyExists):
		return fmt.Errorf("%s: a project with this name already exists. Call list_projects to see existing projects", toolName)
	case errors.Is(err, utils.ErrStaleUpdate):
		return fmt.Errorf("%s: the resource changed while this call ran, so nothing was changed. Call the tool again", toolName)
	case errors.Is(err, utils.ErrAgentIdentityConflict):
		// As the REST answer, it never names the other agent: it may be in a project the caller can't see.
		return fmt.Errorf("%s: another agent already uses this identity", toolName)
	case errors.Is(err, audit.ErrRecorderUnavailable):
		return fmt.Errorf("%s: the audit trail is unavailable, so the change was not made. Try again later", toolName)
	case errors.Is(err, subscriptionplan.ErrNotFound):
		return fmt.Errorf("%s: subscription plan not found. Call list_subscription_plans to see valid plans", toolName)
	case errors.Is(err, httpx.ErrNotFound):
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
	if msg, ok := clientMessage(err); ok {
		return fmt.Errorf("%s: %s", toolName, msg)
	}
	return &internalToolError{tool: toolName, cause: err}
}

// clientErrors classify errors whose text is written for the caller: the REST routes answer them with a 4xx that
// carries the same text.
var clientErrors = []error{
	httpx.ErrConflict, httpx.ErrInvalidInput, httpx.ErrBadRequest, httpx.ErrForbidden, httpx.ErrUnauthorized,
	httpx.ErrNotFound, httpx.ErrNotImplemented,
	utils.ErrImmutableFieldChange, utils.ErrResourceBeingDeleted, utils.ErrAgentAlreadyExists,
	utils.ErrOrphanedAgentConfigsExist, utils.ErrSecretPathConflict, utils.ErrAgentAccessDecidedByIdP,
	utils.ErrAgentIDProviderChanged, utils.ErrAgentHasAMPCredentials, utils.ErrEnvironmentHasNoGateway,
	utils.ErrMCPServerProjectFixed, utils.ErrMCPResponseTooLarge, utils.ErrLLMProviderTemplateInUse,
}

// clientMessage is the text a typed refusal carries for the caller, and whether err is one.
func clientMessage(err error) (string, bool) {
	// A module refused the change, with a status and a message for the caller.
	var rejected *modkit.Error
	if errors.As(err, &rejected) && rejected.Status < 500 {
		return rejected.Message, true
	}
	if ve := httpx.IsValidationError(err); ve != nil {
		if ve.Reason == "" || ve.Reason == ve.Message {
			return ve.Message, true
		}
		return ve.Message + ": " + ve.Reason, true
	}
	var refusal *utils.RefusalError
	if errors.As(err, &refusal) {
		return refusal.Message, true
	}
	for _, sentinel := range clientErrors {
		if errors.Is(err, sentinel) {
			return err.Error(), true
		}
	}
	return "", false
}

// internalToolError is a failure the caller cannot act on. Its text is generic, as the REST routes answer one with a
// 500 and no detail: the cause can name internal hosts, tables or stored values. The cause stays reachable for the
// log and errors.Is.
type internalToolError struct {
	tool  string
	cause error
}

func (e *internalToolError) Error() string {
	return e.tool + ": the request failed on the server. Try again; if it keeps failing, ask an administrator to check the Agent Manager logs"
}

func (e *internalToolError) Unwrap() error { return e.cause }

// withToolAudit wraps a tool handler with the existing logging and, for tools
// that change state, an audit record.
//
// Read-only tools are skipped, matching the REST policy: recording every list
// call would multiply volume for little forensic gain. The action's class is
// what decides, so the decision is made once where the action is declared
// rather than repeated at each registration.
//
// The record is written after the handler returns so it carries the outcome.
// It is fail-open: MCP tools reach the same services as the REST routes, and
// the operations that must not proceed unrecorded already refuse inside those
// services, so refusing again here would only duplicate the check.
func withToolAudit[T any](
	toolName string,
	action audit.Action,
	handler func(context.Context, *gomcp.CallToolRequest, T) (*gomcp.CallToolResult, any, error),
) func(context.Context, *gomcp.CallToolRequest, T) (*gomcp.CallToolResult, any, error) {
	audited := action.Class() != audit.ClassRead

	return func(ctx context.Context, req *gomcp.CallToolRequest, input T) (*gomcp.CallToolResult, any, error) {
		log := reqlogger.GetLogger(ctx)
		start := time.Now()
		result, meta, err := handler(ctx, req, input)
		duration := time.Since(start).Milliseconds()
		if err != nil {
			// The client sees a generic text for an internal failure; the log keeps its cause.
			var internal *internalToolError
			if errors.As(err, &internal) {
				log.Error("mcp tool failed", "tool", toolName, "duration_ms", duration, "error", err, "cause", internal.cause)
			} else {
				log.Error("mcp tool failed", "tool", toolName, "duration_ms", duration, "error", err)
			}
		} else {
			log.Info("mcp tool succeeded", "tool", toolName, "duration_ms", duration)
		}

		if audited {
			// A handler that already emitted its own semantic record marks the
			// request scope, so this does not double-record; see audit.Record.
			audit.Record(
				ctx, action,
				audit.SurfaceOpt(audit.SurfaceMCP),
				audit.Detail("tool", toolName),
				audit.Result(err),
			)
		}
		return result, meta, err
	}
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
