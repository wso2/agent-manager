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

package middleware

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// RecordAuthzDeny records a refused authorization decision. Handlers that
// refuse a request on authorization grounds the route middleware cannot see
// (such as a body naming another org) call it too.
//
// Denied privilege escalation is the first thing a security reviewer looks for,
// and until now every deny site here wrote a 403 and nothing else — two of them
// without even a log line. The event carries the specific missing scope rather
// than the caller's whole scope string, which can run to kilobytes.
//
// It suppresses the coverage tier's envelope event so a single refusal produces
// one record rather than two.
func RecordAuthzDeny(r *http.Request, reason string, opts ...audit.Option) {
	ctx := r.Context()

	all := make([]audit.Option, 0, len(opts)+3)
	all = append(
		all,
		audit.OutcomeOpt(audit.OutcomeDeny),
		audit.Status(http.StatusForbidden),
		audit.Detail("reason", reason),
	)
	all = append(all, opts...)

	audit.Record(ctx, audit.ActionAuthzDeny, all...)
	audit.Skip(ctx)
}

// RequireOrgMatch returns a middleware that:
//  1. Validates the token carries ouId (a UUID) and ouHandle (required for both cloud and on-prem).
//  2. Injects ResolvedOrg (from the token) into the request context for handlers.
//
// Token-trust model: the token is the single source of truth for org identity.
// The {orgName} URL path segment is routing only and is NOT read here or used
// for tenant selection — handlers derive the org from the context
// (OUIDFromRequest / OrgHandleFromRequest), never from the path. A token used on
// another org's path therefore operates on its OWN org, not the path's.
//
// The resolver argument is kept for route-registrar signature compatibility but
// is no longer consulted (path-based org resolution has been removed).
func RequireOrgMatch(_ OrgResolver) func(http.HandlerFunc) http.HandlerFunc {
	return resolveOrgFromToken(true)
}

// RequireTokenOrgID is RequireOrgMatch for a surface that finds the organization
// by its ID alone, such as /mcp: the token must carry an ouId that is a UUID,
// and may leave ouHandle out.
func RequireTokenOrgID() func(http.HandlerFunc) http.HandlerFunc {
	return resolveOrgFromToken(false)
}

// resolveOrgFromToken validates the token's org identity and injects ResolvedOrg
// (taken from the token) into the request context. It never reads the {orgName}
// path segment. With needsHandle, the token must name the organization's handle
// as well as its ID.
func resolveOrgFromToken(needsHandle bool) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			claims := jwtassertion.GetTokenClaims(r.Context())
			if claims == nil {
				slog.Warn("RequireOrgMatch rejected", "reason", "missing token claims", "path", r.URL.Path)
				RecordAuthzDeny(r, "missing-token-claims")
				httpx.WriteErrorResponse(w, http.StatusForbidden, "missing token claims")
				return
			}
			if claims.OuId == "" || (needsHandle && claims.OuHandle == "") {
				slog.Warn("RequireOrgMatch rejected", "reason", "missing ou identity in token", "sub", claims.Sub, "path", r.URL.Path)
				RecordAuthzDeny(r, "missing-ou-identity")
				httpx.WriteErrorResponse(w, http.StatusForbidden, "missing ou identity in token")
				return
			}
			// The ouId is the organization's id wherever it is stored, so an
			// identity provider that sends anything but a UUID is misconfigured.
			// Refused here with a reason naming the claim, rather than as a
			// missing organization deep in a repository.
			if err := uuid.Validate(claims.OuId); err != nil {
				slog.Warn("RequireOrgMatch rejected", "reason", "ouId in token is not a UUID",
					"correlationId", logger.GetCorrelationId(r.Context()),
					"ouId", sanitizeForLog(claims.OuId), "sub", claims.Sub, "path", r.URL.Path)
				RecordAuthzDeny(r, "invalid-ou-id")
				httpx.WriteErrorResponse(w, http.StatusForbidden, "ouId in token must be a UUID")
				return
			}

			// Trust the token as the sole source of org identity.
			ctx := WithResolvedOrg(r.Context(), ResolvedOrg{
				OuHandle: claims.OuHandle,
				OUID:     claims.OuId,
			})
			next(w, r.WithContext(ctx))
		}
	}
}

// RequirePermission returns a middleware that checks the request token carries the
// required amp: scope.
func RequirePermission(perm rbac.Permission) func(http.HandlerFunc) http.HandlerFunc {
	return requireScopes(allPermissions, perm)
}

// RequireAnyPermission returns a middleware that passes if the token carries at least
// one of the given permissions (OR semantics). Use this for endpoints that are
// legitimately reachable via multiple roles (e.g. environments read needed by both
// the environment manager and the LLM-provider viewer).
func RequireAnyPermission(perms ...rbac.Permission) func(http.HandlerFunc) http.HandlerFunc {
	return requireScopes(anyPermission, perms...)
}

// RequireAllPermissions returns a middleware that passes only if the token carries
// every one of the given permissions (AND semantics). Use it where an operation is
// gated on more than one independent axis — the deployment-state route needs both
// the capability (agent:suspend) and the environment tier
// (agent:env-non-production) — so holding one axis does not admit the other.
func RequireAllPermissions(perms ...rbac.Permission) func(http.HandlerFunc) http.HandlerFunc {
	return requireScopes(allPermissions, perms...)
}

// scopeMode says how a route's permissions combine.
type scopeMode int

const (
	// allPermissions admits only a caller holding every one of them.
	allPermissions scopeMode = iota
	// anyPermission admits a caller holding at least one.
	anyPermission
)

// requireScopes is the one gate behind RequirePermission, RequireAnyPermission
// and RequireAllPermissions. They differ only in how the permissions combine and
// in what the refusal names; everything around that — the audited denial, the
// 403 — is the same gate, and was three copies of it before. A fourth combining
// rule should be a scopeMode, not a fourth copy.
func requireScopes(mode scopeMode, perms ...rbac.Permission) func(http.HandlerFunc) http.HandlerFunc {
	// An empty list is refused where the route table is built, not where a
	// request arrives, because in allPermissions mode there would be no request
	// to refuse: nothing is missing from a list of nothing, so FirstMissingScope
	// reports the caller short of nothing and the gate opens for everyone. A
	// route gated on no permission is a bug in the route table either way, and
	// the route table is assembled at startup — the only place a bug in it can
	// still be cheap to find.
	if len(perms) == 0 {
		panic("middleware: a route must be gated on at least one permission")
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			reason := "missing-scope"
			opts := []audit.Option{
				audit.RequiredPermissions(perms...),
				audit.Detail("grantedScopes", jwtassertion.GrantedScopeCount(r.Context())),
			}
			if mode == anyPermission {
				if jwtassertion.HoldsAnyScope(r.Context(), perms...) {
					next(w, r)
					return
				}
				// The caller held none of the acceptable permissions, so record all
				// of them rather than singling one out as "the" missing scope.
				reason = "missing-any-scope"
			} else {
				missing, short := jwtassertion.FirstMissingScope(r.Context(), perms...)
				if !short {
					next(w, r)
					return
				}
				// The record names the first missing permission as the missing scope
				// because that is the one that decided the outcome, and lists all of
				// them as required so the event says what the route actually demands.
				opts = append(opts, audit.Detail("missingScope", missing.Scope()))
			}
			RecordAuthzDeny(r, reason, opts...)
			httpx.WriteErrorResponse(w, http.StatusForbidden, "insufficient permissions")
		}
	}
}
