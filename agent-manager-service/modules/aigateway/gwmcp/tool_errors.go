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
	"errors"
	"log/slog"
	"net/url"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// clientErrors are the refusals whose text a caller may see, as REST shows it. Any other error is internal:
// it is logged and reported without its text, as REST answers 500.
var clientErrors = []error{
	httpx.ErrInvalidInput, httpx.ErrBadRequest, httpx.ErrUnauthorized, httpx.ErrForbidden, httpx.ErrNotFound,
	httpx.ErrConflict, httpx.ErrServiceUnavailable, httpx.ErrNotImplemented,
	gwerr.ErrBudgetAlreadyExists, gwerr.ErrBudgetNotFound, gwerr.ErrBudgetConflict, gwerr.ErrBudgetInvalid,
	gwerr.ErrAgentNotDeployedInEnvironment, gwerr.ErrAgentNotA2A, gwerr.ErrAgentCardSourceNotExternal,
	gwerr.ErrEnvironmentNotProxied, gwerr.ErrA2AProxyAgentNotExternal, gwerr.ErrA2AProxyExists,
	gwerr.ErrA2AProxyNeedsCardSource, gwerr.ErrA2ACardURLNotProxyable, gwerr.ErrInvalidUpstreamAuth,
	gwerr.ErrA2AProxyUpstreamAuthNeedsHTTPS, gwerr.ErrScopeNotFound, gwerr.ErrAPIKeyNotFound,
	gwerr.ErrA2AProxyOriginChangeNeedsAuthReset, gwerr.ErrGatewayManaged, gwerr.ErrGatewayIngressCapExceeded,
	gwerr.ErrGatewayEnvironmentFixed, gwerr.ErrGatewayServesEnvironment, gwerr.ErrSystemTemplateImmutable,
	gwerr.ErrGatewayHasDeployments, gwerr.ErrDeploymentNotActive, gwerr.ErrLLMProviderTemplateNotFound,
	gwerr.ErrLLMProviderExists, gwerr.ErrLLMProviderUsedByBudgets, gwerr.ErrLLMProxyExists, gwerr.ErrLLMProxyManagedByAMS,
	gwerr.ErrMCPProxyExists, gwerr.ErrMCPProxyHasMappings, gwerr.ErrMCPEnvAlreadyBound, gwerr.ErrDeploymentIsDeployed,
	gwerr.ErrDeploymentBaseNotCurrent, gwerr.ErrDeploymentGatewayIDRequired, gwerr.ErrArtifactNotFound,
	gwerr.ErrArtifactExists, gwerr.ErrAgentConfigNotExternal, gwerr.ErrMCPProxyHandleInUse, gwerr.ErrMCPProxyProjectOwned,
	gwerr.ErrMCPProxyServerOwned, gwerr.ErrMCPProbeBusy, gwerr.ErrMCPProxySourceAgentExists, gwerr.ErrContextInUse,
	gwerr.ErrArtifactReadOnly, gwerr.ErrArtifactDeployed,
}

// toolRefusal is a refusal a tool makes itself, inside a service callback, so its text reaches the caller.
type toolRefusal struct{ err error }

func (r *toolRefusal) Error() string { return r.err.Error() }
func (r *toolRefusal) Unwrap() error { return r.err }

// refuse marks a tool's own refusal, so wrapToolError shows it rather than reporting an internal error.
func refuse(err error) error { return &toolRefusal{err: err} }

// isClientError reports whether err is a refusal the caller may read, not an internal failure.
func isClientError(err error) bool {
	var rejected *modkit.Error
	var budgetErr *gwsvc.BudgetError
	var refusal *toolRefusal
	if errors.As(err, &refusal) || errors.As(err, &rejected) || errors.As(err, &budgetErr) || httpx.IsValidationError(err) != nil {
		return true
	}
	for _, c := range clientErrors {
		if errors.Is(err, c) {
			return true
		}
	}
	return false
}

// internalToolError logs an internal failure and reports it without its text, which can name hosts, queries or
// upstream responses.
func internalToolError(toolName string, err error) error {
	slog.Error("MCP tool failed", "tool", toolName, "error", err)
	return errors.New(toolName + ": the request failed with an internal error. Try again, and if it keeps failing ask an administrator to check the server logs")
}

// credentialQueryHints are the query parameter name parts that mark a URL as carrying a credential.
var credentialQueryHints = []string{"key", "token", "secret", "pass", "auth", "sig", "credential"}

// urlCarriesCredential reports whether a URL embeds a credential: user info, a fragment, or a query parameter whose
// name reads like one. An unparsable URL is treated as carrying one.
func urlCarriesCredential(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return true
	}
	if u.User != nil || u.Fragment != "" || u.RawFragment != "" {
		return true
	}
	for name := range u.Query() {
		if credentialQueryName(name) {
			return true
		}
	}
	return false
}

func credentialQueryName(name string) bool {
	lower := strings.ToLower(name)
	for _, hint := range credentialQueryHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

// redactURL drops a URL's user info, fragment and credential-named query parameters. An unparsable URL is dropped.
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
			if credentialQueryName(name) {
				q.Del(name)
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}
