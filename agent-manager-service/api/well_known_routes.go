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

package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

type protectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers,omitempty"`
	BearerMethodsSupported []string `json:"bearer_methods_supported,omitempty"`
	ScopesSupported        []string `json:"scopes_supported,omitempty"`
}

func registerWellKnownRoutes(mux *http.ServeMux, modules Modules) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", protectedResourceMetadataHandler(false, nil))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", protectedResourceMetadataHandler(true, modules))
}

// mcpScopes are the scopes the MCP endpoint's tools need: the core's, then
// those of the active modules' tools.
func mcpScopes(modules Modules) []string {
	scopes := rbac.MainMCPScopes()
	if modules == nil {
		return scopes
	}
	for _, t := range modules.MCPTools() {
		if s := t.Permission.Scope(); !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	return scopes
}

// catalogScopes are the scopes of every permission the core and its active
// modules declare: what the API and CLI advertise unless
// OAUTH_SCOPES_SUPPORTED narrows it.
func catalogScopes() []string {
	perms := rbac.Current().Permissions()
	scopes := make([]string, 0, len(perms))
	for _, p := range perms {
		scopes = append(scopes, p.Scope())
	}
	return scopes
}

func protectedResourceMetadataHandler(mcpResource bool, modules Modules) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := config.GetConfig()

		// File sign-in has no authorization server by design: the 503 is the
		// answer, not a fault, so it is not logged as one. It comes before the
		// public-URL check, which file mode does not need. Its code tells a
		// client such as amctl to sign in with a username instead, which a 503
		// from a failing proxy or IdP setup must not.
		if cfg.AuthMode == config.AuthModeFile && len(cfg.OAuthAuthorizationServers) == 0 {
			logger.GetLogger(r.Context()).Debug("file sign-in has no authorization server; protected resource metadata not served")
			httpx.WriteErrorResponseWithReason(w, http.StatusServiceUnavailable,
				"This deployment signs in from a file (auth.mode: file) and has no OAuth authorization server.",
				"", middleware.ErrCodeIdentityProviderRequired)
			return
		}
		if cfg.ServerPublicURL == "" {
			logger.GetLogger(r.Context()).Error("SERVER_PUBLIC_URL is not configured; cannot serve protected resource metadata")
			http.Error(w, "protected resource metadata not configured", http.StatusServiceUnavailable)
			return
		}
		if len(cfg.OAuthAuthorizationServers) == 0 {
			logger.GetLogger(r.Context()).Error("OAUTH_AUTHORIZATION_SERVERS is not configured; cannot serve protected resource metadata")
			http.Error(w, "protected resource metadata not configured", http.StatusServiceUnavailable)
			return
		}

		resource := strings.TrimSuffix(cfg.ServerPublicURL, "/")
		scopes := cfg.OAuthScopesSupported
		if len(scopes) == 0 {
			scopes = catalogScopes()
		}
		if mcpResource {
			resource += "/mcp"
			scopes = mcpScopes(modules)
		}

		body := protectedResourceMetadata{
			Resource:               resource,
			AuthorizationServers:   cfg.OAuthAuthorizationServers,
			BearerMethodsSupported: []string{"header"},
			ScopesSupported:        scopes,
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		if err := json.NewEncoder(w).Encode(body); err != nil {
			logger.GetLogger(r.Context()).Error("failed to encode protected resource metadata", "error", err)
		}
	}
}
