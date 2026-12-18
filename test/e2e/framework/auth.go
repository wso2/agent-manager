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

// acpScopes is the full set of RBAC scopes the e2e suite requests for its
// client_credentials token. Thunder only includes scopes in a client_credentials
// token that are EXPLICITLY requested (it returns requested ∩ allowed), so
// omitting these yields an unscoped token and every guarded route returns 403. Scopes are acp:-prefixed to match what Thunder
// (v0.44+) issues and what RBAC checks — i.e. Permission.Scope() in
// acp/rbac/permissions.go and the modules' manifests
// (modules/aigateway/gwperm, modules/observability, modules/aihub); the IDP grants only the ones the
// client app is actually allowed, so requesting the superset is safe.
const acpScopes = "acp:agent:build acp:agent:create acp:agent:delete acp:agent:read acp:agent:suspend " +
	"acp:agent:token_manage acp:agent:update " +
	"acp:environment:create acp:environment:delete acp:environment:read acp:environment:update " +
	"acp:identity_provider:create acp:identity_provider:delete acp:identity_provider:read acp:identity_provider:update " +
	"acp:oauth2_key:create acp:oauth2_key:delete acp:oauth2_key:read acp:oauth2_key:token_manage acp:oauth2_key:update " +
	"acp:group:create acp:group:delete acp:group:read acp:group:update " +
	"acp:events:read acp:events:manage " +
	"acp:llm_provider_template:create acp:llm_provider_template:delete acp:llm_provider_template:read acp:llm_provider_template:update " +
	"acp:llm_provider:create acp:llm_provider:delete acp:llm_provider:read acp:llm_provider:update " +
	"acp:mcp_server:create acp:mcp_server:delete acp:mcp_server:read acp:mcp_server:update " +
	"acp:model:create acp:model:delete acp:model:read acp:model:update " +
	"acp:model_endpoint:create acp:model_endpoint:delete acp:model_endpoint:read acp:model_endpoint:update " +
	"acp:catalog_item:read " +
	"acp:org:assign_role acp:org:invite_member acp:org:manage_idp acp:org:manage_service_account acp:org:modify_settings acp:org:remove_member acp:org:read " +
	"acp:project:create acp:project:delete acp:project:read acp:project:update " +
	"acp:role:create acp:role:delete acp:role:read acp:role:update " +
	"acp:profile:read acp:profile:update_attributes " +
	"acp:subscription_plan:read acp:subscription_plan:create acp:subscription_plan:update acp:subscription_plan:delete " +
	// The AI Gateway module's permissions.
	"acp:ai_gateway:cost:read acp:ai_gateway:budget:create acp:ai_gateway:budget:update acp:ai_gateway:budget:delete " +
	"acp:ai_gateway:gateway:create acp:ai_gateway:gateway:read acp:ai_gateway:gateway:update acp:ai_gateway:gateway:delete acp:ai_gateway:gateway:token_manage " +
	"acp:ai_gateway:llm_provider_gateway:read acp:ai_gateway:llm_provider_gateway:update acp:ai_gateway:llm_provider_gateway:deploy " +
	"acp:ai_gateway:llm_provider_gateway:api_key_manage acp:ai_gateway:llm_provider_gateway:configure_guardrail acp:ai_gateway:llm_provider_gateway:connect " +
	"acp:ai_gateway:model_gateway:read acp:ai_gateway:model_gateway:update acp:ai_gateway:model_gateway:deploy acp:ai_gateway:model_gateway:api_key_manage " +
	"acp:ai_gateway:llm_proxy:create acp:ai_gateway:llm_proxy:read acp:ai_gateway:llm_proxy:update acp:ai_gateway:llm_proxy:delete " +
	"acp:ai_gateway:llm_proxy:deploy acp:ai_gateway:llm_proxy:api_key_manage " +
	"acp:ai_gateway:mcp_proxy:create acp:ai_gateway:mcp_proxy:read acp:ai_gateway:mcp_proxy:update acp:ai_gateway:mcp_proxy:delete " +
	"acp:ai_gateway:a2a_proxy:create acp:ai_gateway:a2a_proxy:read acp:ai_gateway:a2a_proxy:update acp:ai_gateway:a2a_proxy:delete " +
	"acp:ai_gateway:mcp_proxy:configure_guardrail acp:ai_gateway:mcp_proxy:connect acp:ai_gateway:mcp_proxy:api_key_manage " +
	"acp:ai_gateway:scope:create acp:ai_gateway:scope:read acp:ai_gateway:scope:update acp:ai_gateway:scope:delete " +
	"acp:ai_gateway:catalog:read " +
	"acp:ai_gateway:agent_identity:create acp:ai_gateway:agent_identity:read acp:ai_gateway:agent_identity:update acp:ai_gateway:agent_identity:delete " +
	"acp:ai_gateway:agent_api_key:manage acp:ai_gateway:deploy:non_production acp:ai_gateway:deploy:production " +
	// The observability module's permissions.
	"acp:observability:trace:read " +
	"acp:observability:evaluator:read acp:observability:evaluator:create acp:observability:evaluator:update " +
	"acp:observability:evaluator:delete acp:observability:evaluator:write_code " +
	"acp:observability:monitor:read acp:observability:monitor:create acp:observability:monitor:update " +
	"acp:observability:monitor:delete acp:observability:monitor:execute acp:observability:score:read acp:observability:judge:manage " +
	"acp:observability:plane:manage " +
	// The AI Hub module's permissions.
	"acp:ai_hub:webhook_secret:read acp:ai_hub:webhook_secret:create acp:ai_hub:webhook_secret:rotate acp:ai_hub:webhook_secret:delete " +
	"acp:ai_hub:api_portal:read acp:ai_hub:api_portal:create acp:ai_hub:api_portal:update acp:ai_hub:api_portal:delete " +
	"acp:ai_hub:publication:read acp:ai_hub:publication:draft_read acp:ai_hub:publication:draft_update acp:ai_hub:publication:mcp_proxy_publish acp:ai_hub:publication:agent_publish " +
	// The Shadow AI Discovery module's permissions.
	"acp:shadow_ai_discovery:finding:read acp:shadow_ai_discovery:finding:create acp:shadow_ai_discovery:finding:update acp:shadow_ai_discovery:finding:delete"

// FetchToken obtains an OAuth2 access token from the Thunder IDP using the
// client_credentials grant type, carrying the full acpScopes superset. It
// retries on transient errors.
func FetchToken(cfg *Config) (string, error) {
	return FetchTokenWithContext(context.Background(), cfg)
}

// FetchTokenWithContext obtains a full-privilege OAuth2 access token and
// propagates cancellation through token requests and retry delays.
func FetchTokenWithContext(ctx context.Context, cfg *Config) (string, error) {
	return fetchTokenWithRetry(ctx, cfg, acpScopes)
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

	// acp-api-client uses client_secret_basic: credentials in Authorization header.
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
