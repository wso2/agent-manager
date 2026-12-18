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

package framework

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

// ampScopes is the full set of RBAC scopes the e2e suite requests for its
// client_credentials token. Thunder only includes scopes in a client_credentials
// token that are EXPLICITLY requested (it returns requested ∩ allowed), so
// omitting these yields an unscoped token and every guarded route returns 403. Scopes are amp:-prefixed to match what Thunder
// (v0.44+) issues and what RBAC checks — i.e. Permission.Scope() in
// agent-manager-service/rbac/permissions.go and the modules' manifests
// (modules/aigateway/gwperm, modules/observability, modules/aihub); the IDP grants only the ones the
// client app is actually allowed, so requesting the superset is safe.
const ampScopes = "amp:agent:build amp:agent:create amp:agent:delete amp:agent:read amp:agent:suspend " +
	"amp:agent:token_manage amp:agent:update " +
	"amp:environment:create amp:environment:delete amp:environment:read amp:environment:update " +
	"amp:identity_provider:create amp:identity_provider:delete amp:identity_provider:read amp:identity_provider:update " +
	"amp:oauth2_key:create amp:oauth2_key:delete amp:oauth2_key:read amp:oauth2_key:token_manage amp:oauth2_key:update " +
	"amp:group:create amp:group:delete amp:group:read amp:group:update " +
	"amp:events:read amp:events:manage " +
	"amp:llm_provider_template:create amp:llm_provider_template:delete amp:llm_provider_template:read amp:llm_provider_template:update " +
	"amp:llm_provider:create amp:llm_provider:delete amp:llm_provider:read amp:llm_provider:update " +
	"amp:mcp_server:create amp:mcp_server:delete amp:mcp_server:read amp:mcp_server:update " +
	"amp:model:create amp:model:delete amp:model:read amp:model:update " +
	"amp:model_endpoint:create amp:model_endpoint:delete amp:model_endpoint:read amp:model_endpoint:update " +
	"amp:catalog_item:read " +
	"amp:org:assign_role amp:org:invite_member amp:org:manage_idp amp:org:manage_service_account amp:org:modify_settings amp:org:remove_member amp:org:read " +
	"amp:project:create amp:project:delete amp:project:read amp:project:update " +
	"amp:role:create amp:role:delete amp:role:read amp:role:update " +
	"amp:profile:read amp:profile:update_attributes " +
	"amp:subscription_plan:read amp:subscription_plan:create amp:subscription_plan:update amp:subscription_plan:delete " +
	// The AI Gateway module's permissions.
	"amp:ai_gateway:cost:read amp:ai_gateway:budget:create amp:ai_gateway:budget:update amp:ai_gateway:budget:delete " +
	"amp:ai_gateway:gateway:create amp:ai_gateway:gateway:read amp:ai_gateway:gateway:update amp:ai_gateway:gateway:delete amp:ai_gateway:gateway:token_manage " +
	"amp:ai_gateway:llm_provider_gateway:read amp:ai_gateway:llm_provider_gateway:update amp:ai_gateway:llm_provider_gateway:deploy " +
	"amp:ai_gateway:llm_provider_gateway:api_key_manage amp:ai_gateway:llm_provider_gateway:configure_guardrail amp:ai_gateway:llm_provider_gateway:connect " +
	"amp:ai_gateway:model_gateway:read amp:ai_gateway:model_gateway:update amp:ai_gateway:model_gateway:deploy amp:ai_gateway:model_gateway:api_key_manage " +
	"amp:ai_gateway:llm_proxy:create amp:ai_gateway:llm_proxy:read amp:ai_gateway:llm_proxy:update amp:ai_gateway:llm_proxy:delete " +
	"amp:ai_gateway:llm_proxy:deploy amp:ai_gateway:llm_proxy:api_key_manage " +
	"amp:ai_gateway:mcp_proxy:create amp:ai_gateway:mcp_proxy:read amp:ai_gateway:mcp_proxy:update amp:ai_gateway:mcp_proxy:delete " +
	"amp:ai_gateway:a2a_proxy:create amp:ai_gateway:a2a_proxy:read amp:ai_gateway:a2a_proxy:update amp:ai_gateway:a2a_proxy:delete " +
	"amp:ai_gateway:mcp_proxy:configure_guardrail amp:ai_gateway:mcp_proxy:connect amp:ai_gateway:mcp_proxy:api_key_manage " +
	"amp:ai_gateway:scope:create amp:ai_gateway:scope:read amp:ai_gateway:scope:update amp:ai_gateway:scope:delete " +
	"amp:ai_gateway:catalog:read " +
	"amp:ai_gateway:agent_identity:create amp:ai_gateway:agent_identity:read amp:ai_gateway:agent_identity:update amp:ai_gateway:agent_identity:delete " +
	"amp:ai_gateway:agent_api_key:manage amp:ai_gateway:deploy:non_production amp:ai_gateway:deploy:production " +
	// The observability module's permissions.
	"amp:observability:trace:read " +
	"amp:observability:evaluator:read amp:observability:evaluator:create amp:observability:evaluator:update " +
	"amp:observability:evaluator:delete amp:observability:evaluator:write_code " +
	"amp:observability:monitor:read amp:observability:monitor:create amp:observability:monitor:update " +
	"amp:observability:monitor:delete amp:observability:monitor:execute amp:observability:score:read amp:observability:judge:manage " +
	"amp:observability:plane:manage " +
	// The AI Hub module's permissions.
	"amp:ai_hub:webhook_secret:read amp:ai_hub:webhook_secret:create amp:ai_hub:webhook_secret:rotate amp:ai_hub:webhook_secret:delete " +
	"amp:ai_hub:api_portal:read amp:ai_hub:api_portal:create amp:ai_hub:api_portal:update amp:ai_hub:api_portal:delete " +
	"amp:ai_hub:publication:read amp:ai_hub:publication:draft_read amp:ai_hub:publication:draft_update amp:ai_hub:publication:mcp_proxy_publish amp:ai_hub:publication:agent_publish " +
	// The Shadow AI Discovery module's permissions.
	"amp:shadow_ai_discovery:finding:read amp:shadow_ai_discovery:finding:create amp:shadow_ai_discovery:finding:update amp:shadow_ai_discovery:finding:delete"

// FetchToken obtains an OAuth2 access token from the Thunder IDP using the
// client_credentials grant type, carrying the full ampScopes superset. It
// retries on transient errors.
func FetchToken(cfg *Config) (string, error) {
	return FetchTokenWithContext(context.Background(), cfg)
}

// FetchTokenWithContext obtains a full-privilege OAuth2 access token and
// propagates cancellation through token requests and retry delays.
func FetchTokenWithContext(ctx context.Context, cfg *Config) (string, error) {
	return fetchTokenWithRetry(ctx, cfg, ampScopes)
}

// fetchTokenWithRetry fetches a token for the given space-delimited scope
// string, retrying on transient errors. An empty scope string requests no
// scopes at all, which yields an unscoped token.
func fetchTokenWithRetry(ctx context.Context, cfg *Config, scope string) (string, error) {
	var lastErr error
	backoff := 2 * time.Second

	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			fmt.Printf("token fetch failed: %v, retrying in %v...\n", lastErr, backoff)
			select {
			case <-ctx.Done():
				return "", fmt.Errorf("wait to retry token request: %w", ctx.Err())
			case <-time.After(backoff):
			}
			if backoff < 15*time.Second {
				backoff = backoff * 3 / 2
			}
		}

		token, err := fetchTokenOnce(ctx, cfg, scope)
		if err == nil {
			return token, nil
		}
		lastErr = err
	}

	return "", lastErr
}

func fetchTokenOnce(ctx context.Context, cfg *Config, scope string) (string, error) {
	form := url.Values{
		"grant_type": {"client_credentials"},
	}
	// Request the scopes explicitly — Thunder only embeds requested scopes in
	// a client_credentials token (returns requested ∩ allowed). Without this
	// the token is unscoped and RBAC-guarded routes return 403. An empty scope
	// is deliberate for the security suite's unscoped-token probe, and the
	// parameter is omitted entirely so Thunder does not see "scope=".
	if scope != "" {
		form.Set("scope", scope)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.IDPTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("create token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	// amp-api-client uses client_secret_basic: credentials in Authorization header.
	req.SetBasicAuth(cfg.IDPClientID, cfg.IDPClientSecret)

	// Send the token URL's own host so Thunder sees its public name.
	parsedURL, err := url.Parse(cfg.IDPTokenURL)
	if err == nil && parsedURL.Hostname() != "" {
		req.Host = parsedURL.Host
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read token response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, string(body))
	}

	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}

	if tok.AccessToken == "" {
		return "", fmt.Errorf("empty access_token in response: %s", string(body))
	}

	return tok.AccessToken, nil
}
