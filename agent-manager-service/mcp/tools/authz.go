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
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/auth"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	reqlogger "github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/workloadpolicy"
)

// methodCallTool is the MCP method name for tool invocations. The SDK's own
// constant is unexported.
const methodCallTool = "tools/call"

// TokenInfoOUIDKey is the auth.TokenInfo.Extra key under which the MCP token
// verifier (mcp/tokeninfo.go) records the organization of the token that made
// the current request. authzMiddleware compares it against the session's
// organization so a per-request token cannot drive a tool against a different
// org than the one whose identity established the session.
const TokenInfoOUIDKey = "amp:ou-id"

// toolRegistry records the rbac permissions and audit action each registered
// tool declares. authzMiddleware enforces it fail-closed: a tool with no entry —
// one registered by bypassing addTool — is always denied.
type toolRegistry struct {
	permissions map[string][]rbac.Permission
	actions     map[string]audit.Action
}

func newToolRegistry() *toolRegistry {
	return &toolRegistry{
		permissions: make(map[string][]rbac.Permission),
		actions:     make(map[string]audit.Action),
	}
}

// toolAuditTarget names, from a tool's input, what a call acts on: the
// resource and the project, and the environment where the input has one, as
// audit options. It returns names and IDs only, never a value the input
// carries for the resource (a variable, a guardrail's params, a secret).
type toolAuditTarget[T any] func(T) []audit.Option

// addTool is the only sanctioned way to register an MCP tool. It requires the
// permissions the caller's token must hold (ALL semantics) and the audit action
// the tool performs, records both for authzMiddleware, and wires the logging
// and audit wrapper. A tool whose action is not a read also requires target,
// which names the resource and project in the tool's record; a read tool is
// not recorded and passes nil.
//
// Panics when one is missing: those are registration bugs, caught at startup
// and by every test run, not runtime conditions. Requiring the action is what
// stops a new mutating tool reaching production with no audit record, and
// requiring the target is what stops it writing a record that does not say
// what it changed — the guarantees the route registrar gives the REST surface.
//
// The action must be the same constant the REST route for the equivalent
// operation uses, so "who deployed agent X" is one query across both surfaces.
func addTool[T any](reg *toolRegistry, server *gomcp.Server, tool *gomcp.Tool,
	action audit.Action, target toolAuditTarget[T],
	handler func(context.Context, *gomcp.CallToolRequest, T) (*gomcp.CallToolResult, any, error),
	perms ...rbac.Permission,
) {
	if len(perms) == 0 {
		panic(fmt.Sprintf("mcp tool %q registered without permissions", tool.Name))
	}
	if action == "" {
		panic(fmt.Sprintf("mcp tool %q registered without an audit action", tool.Name))
	}
	if target == nil && action.Class() != audit.ClassRead {
		panic(fmt.Sprintf("mcp tool %q performs %s but registered without an audit target", tool.Name, action))
	}
	reg.permissions[tool.Name] = perms
	reg.actions[tool.Name] = action
	gomcp.AddTool(server, tool, withToolAudit(tool.Name, action, target, handler))
}

// authzMiddleware returns a server middleware that authorizes every tools/call
// against the registry, mirroring middleware.RequirePermission semantics.
// Denials are returned as IsError tool results so MCP clients surface an
// actionable message instead of a protocol error.
func (reg *toolRegistry) authzMiddleware() gomcp.Middleware {
	return func(next gomcp.MethodHandler) gomcp.MethodHandler {
		return func(ctx context.Context, method string, req gomcp.Request) (gomcp.Result, error) {
			if method != methodCallTool {
				return next(ctx, method, req)
			}
			call, ok := req.(*gomcp.CallToolRequest)
			if !ok {
				return denyResult(fmt.Sprintf("unexpected %s request type", methodCallTool)), nil
			}
			perms, registered := reg.permissions[call.Params.Name]
			if !registered {
				// A call for a tool that was never registered. Recorded because
				// it is a probe, not an ordinary authorization failure.
				recordToolDeny(ctx, call.Params.Name, "unknown-tool")
				return denyResult(fmt.Sprintf("tool %q has no registered permissions", call.Params.Name)), nil
			}
			// Organization-consistency guard: tool handlers resolve the org from
			// the session/initialize context (resolveOUID) while scopes are taken
			// from the per-request token. Reject when the per-request token targets
			// a different org than the session, so scopes granted in one org cannot
			// authorize actions against another. This is an identity-integrity check
			// like the SDK's sub-based session-hijack guard. Skipped when
			// there is no per-request TokenInfo (in-memory transports have no HTTP layer).
			if call.Extra != nil && call.Extra.TokenInfo != nil {
				if !sessionOrgMatchesRequest(ctx, call.Extra.TokenInfo) {
					// An attempt to drive a tool against a different org than
					// the session's — an identity-integrity failure, and the
					// clearest attack signal this surface produces.
					recordToolDeny(ctx, call.Params.Name, "organization-mismatch")
					return denyResult("organization mismatch: request token is not scoped to the session organization"), nil
				}
			}
			// Both this gate and everything downstream of it — notably the
			// service layer's environment-tier check — must be decided by the
			// same scope set. Installing it on ctx here is what makes that true;
			// reading two sources would let one request be gated on the request
			// token and tiered on the session token.
			ctx = withEffectiveScopes(ctx, call)
			if missing, short := jwtassertion.FirstMissingScope(ctx, perms...); short {
				recordToolDeny(ctx, call.Params.Name, "missing-scope",
					audit.RequiredPermissions(missing),
					audit.Detail("missingScope", missing.Scope()))
				return denyResult(fmt.Sprintf("insufficient permissions: this tool requires the %s scope", missing.Scope())), nil
			}
			if err := checkSuspension(ctx, call.Params.Name, resolveOUID(ctx)); err != nil {
				if errors.Is(err, workloadpolicy.ErrSuspended) {
					recordToolDeny(ctx, call.Params.Name, "subscription-suspended")
					return denyResult(subscriptionSuspendedMessage), nil
				}
				// The policy could not decide. That is a failure of the call,
				// not an authorization refusal, so it is recorded as the tool's
				// own action failing (the record a handler error leaves), and
				// the client gets a retryable tool error rather than a protocol
				// error carrying the policy's internal error.
				reqlogger.GetLogger(ctx).Error("mcp workload policy check failed",
					"tool", call.Params.Name, "error", err)
				audit.Record(ctx, reg.actions[call.Params.Name],
					audit.SurfaceOpt(audit.SurfaceMCP),
					audit.Detail("tool", call.Params.Name),
					audit.Detail("reason", "workload-policy-check-failed"),
					audit.Result(err),
				)
				return denyResult(subscriptionCheckFailedMessage), nil
			}
			return next(ctx, method, req)
		}
	}
}

// withEffectiveScopes returns ctx carrying the scope set that decides this
// request. The per-request scopes the SDK attaches via call.Extra.TokenInfo
// (populated by claimsTokenVerifier through auth.RequireBearerToken — see
// mcp/tokeninfo.go and mcp/setup.go) win over the session's, deliberately: they
// reflect the token that made this specific HTTP request, and a per-request
// token must not borrow session privileges.
//
// When Extra.TokenInfo is absent — in-memory transports have no HTTP layer, so
// it is always nil there — the session scopes jwtassertion already put on ctx
// ARE the effective set, and ctx is returned untouched.
func withEffectiveScopes(ctx context.Context, call *gomcp.CallToolRequest) context.Context {
	if call.Extra == nil || call.Extra.TokenInfo == nil {
		return ctx
	}
	return jwtassertion.ContextWithScopeList(ctx, call.Extra.TokenInfo.Scopes)
}

// sessionOrgMatchesRequest reports whether the organization on the per-request
// token (recorded under TokenInfoOUIDKey by claimsTokenVerifier) equals the
// organization of the session's claims on ctx. A session with no claims yields
// an empty org, which only matches a request that likewise carries no org.
func sessionOrgMatchesRequest(ctx context.Context, info *auth.TokenInfo) bool {
	var sessionOUID string
	if claims := jwtassertion.GetTokenClaims(ctx); claims != nil {
		sessionOUID = claims.OuId
	}
	requestOUID, _ := info.Extra[TokenInfoOUIDKey].(string)
	return requestOUID == sessionOUID
}

// recordToolDeny records a refused MCP tool call. The tool name is recorded as
// the request path so that MCP denials and REST denials answer the same query.
func recordToolDeny(ctx context.Context, toolName, reason string, opts ...audit.Option) {
	all := make([]audit.Option, 0, len(opts)+4)
	all = append(
		all,
		audit.SurfaceOpt(audit.SurfaceMCP),
		audit.OutcomeOpt(audit.OutcomeDeny),
		audit.Detail("reason", reason),
		audit.Detail("tool", toolName),
	)
	all = append(all, opts...)
	audit.RecordAncillary(ctx, audit.ActionAuthzDeny, all...)
}

func denyResult(message string) *gomcp.CallToolResult {
	return &gomcp.CallToolResult{
		IsError: true,
		Content: []gomcp.Content{&gomcp.TextContent{Text: message}},
	}
}
