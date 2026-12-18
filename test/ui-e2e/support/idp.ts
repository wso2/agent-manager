import { request } from '@playwright/test';
import { authMode, idpClientId, idpClientSecret, oidcURL, thunderURL } from './env';

// Every scope the API checks, requested in full: ThunderID puts only the
// requested scopes it allows into a client_credentials token, and a token
// without them is refused on every guarded route. The same list as the Go e2e
// suite's (test/e2e/framework/auth.go); change both.
const acpScopes = [
  'acp:agent:build acp:agent:create acp:agent:delete acp:agent:read acp:agent:suspend',
  'acp:agent:token_manage acp:agent:update',
  'acp:environment:create acp:environment:delete acp:environment:read acp:environment:update',
  'acp:group:create acp:group:delete acp:group:read acp:group:update',
  'acp:events:read acp:events:manage',
  'acp:org:assign_role acp:org:invite_member acp:org:manage_idp acp:org:manage_service_account',
  'acp:org:modify_settings acp:org:remove_member acp:org:read',
  'acp:project:create acp:project:delete acp:project:read acp:project:update',
  'acp:role:create acp:role:delete acp:role:read acp:role:update',
  'acp:profile:read acp:profile:update_attributes',
  'acp:llm_provider_template:create acp:llm_provider_template:read',
  'acp:llm_provider_template:update acp:llm_provider_template:delete',
  'acp:llm_provider:create acp:llm_provider:read acp:llm_provider:update acp:llm_provider:delete',
  'acp:mcp_server:create acp:mcp_server:read acp:mcp_server:update acp:mcp_server:delete',
  'acp:model:create acp:model:read acp:model:update acp:model:delete',
  'acp:model_endpoint:create acp:model_endpoint:read acp:model_endpoint:update acp:model_endpoint:delete',
  'acp:catalog_item:read',
  'acp:ai_gateway:gateway:create acp:ai_gateway:gateway:read acp:ai_gateway:gateway:update',
  'acp:ai_gateway:gateway:delete acp:ai_gateway:gateway:token_manage',
  'acp:ai_gateway:llm_provider_gateway:read acp:ai_gateway:llm_provider_gateway:update',
  'acp:ai_gateway:llm_provider_gateway:deploy acp:ai_gateway:llm_provider_gateway:api_key_manage',
  'acp:ai_gateway:llm_provider_gateway:configure_guardrail acp:ai_gateway:llm_provider_gateway:connect',
  'acp:ai_gateway:model_gateway:read acp:ai_gateway:model_gateway:update',
  'acp:ai_gateway:model_gateway:deploy acp:ai_gateway:model_gateway:api_key_manage',
  'acp:ai_gateway:llm_proxy:create acp:ai_gateway:llm_proxy:read acp:ai_gateway:llm_proxy:update',
  'acp:ai_gateway:llm_proxy:delete acp:ai_gateway:llm_proxy:deploy acp:ai_gateway:llm_proxy:api_key_manage',
  'acp:ai_gateway:mcp_proxy:create acp:ai_gateway:mcp_proxy:read acp:ai_gateway:mcp_proxy:update',
  'acp:ai_gateway:mcp_proxy:delete acp:ai_gateway:mcp_proxy:configure_guardrail',
  'acp:ai_gateway:mcp_proxy:connect acp:ai_gateway:mcp_proxy:api_key_manage',
  'acp:ai_gateway:a2a_proxy:create acp:ai_gateway:a2a_proxy:read acp:ai_gateway:a2a_proxy:update acp:ai_gateway:a2a_proxy:delete',
  'acp:ai_gateway:scope:create acp:ai_gateway:scope:read acp:ai_gateway:scope:update acp:ai_gateway:scope:delete',
  'acp:ai_gateway:cost:read acp:ai_gateway:budget:create acp:ai_gateway:budget:update acp:ai_gateway:budget:delete',
  'acp:ai_gateway:catalog:read',
  'acp:ai_gateway:agent_identity:create acp:ai_gateway:agent_identity:read',
  'acp:ai_gateway:agent_identity:update acp:ai_gateway:agent_identity:delete',
  'acp:ai_gateway:agent_api_key:manage acp:ai_gateway:deploy:non_production acp:ai_gateway:deploy:production',
  'acp:observability:trace:read',
  'acp:observability:plane:manage',
  'acp:observability:evaluator:read',
  'acp:observability:evaluator:create',
  'acp:observability:evaluator:update',
  'acp:observability:evaluator:delete',
  'acp:observability:evaluator:write_code',
  'acp:observability:monitor:read',
  'acp:observability:monitor:create',
  'acp:observability:monitor:update',
  'acp:observability:monitor:delete',
  'acp:observability:monitor:execute',
  'acp:observability:score:read',
  'acp:observability:judge:manage',
  'acp:subscription_plan:read acp:subscription_plan:create acp:subscription_plan:update acp:subscription_plan:delete',
  'acp:ai_hub:webhook_secret:read acp:ai_hub:webhook_secret:create',
  'acp:ai_hub:webhook_secret:rotate acp:ai_hub:webhook_secret:delete',
  'acp:ai_hub:api_portal:read acp:ai_hub:api_portal:create acp:ai_hub:api_portal:update acp:ai_hub:api_portal:delete',
  'acp:ai_hub:publication:read acp:ai_hub:publication:draft_read acp:ai_hub:publication:draft_update',
  'acp:ai_hub:publication:mcp_proxy_publish',
  'acp:ai_hub:publication:agent_publish',
  'acp:shadow_ai_discovery:finding:read acp:shadow_ai_discovery:finding:create',
  'acp:shadow_ai_discovery:finding:update acp:shadow_ai_discovery:finding:delete',
].join(' ');

/**
 * A token for the API's machine client, from the client_credentials grant of
 * ThunderID or, with ACP_AUTH_MODE=oidc, of the mock OpenID Connect provider.
 */
export async function idpToken(): Promise<string> {
  const ctx = await request.newContext();
  const tokenURL = authMode === 'oidc' ? `${oidcURL}/token` : `${thunderURL}/oauth2/token`;
  try {
    const res = await ctx.post(tokenURL, {
      headers: {
        Authorization: `Basic ${Buffer.from(`${idpClientId}:${idpClientSecret}`).toString('base64')}`,
      },
      form: { grant_type: 'client_credentials', scope: acpScopes },
    });
    if (!res.ok()) {
      throw new Error(`the identity provider refused the API client's token request (${res.status()}): ${await res.text()}`);
    }
    return (await res.json()).access_token;
  } finally {
    await ctx.dispose();
  }
}
