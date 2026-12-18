import { request } from '@playwright/test';
import { authMode, idpClientId, idpClientSecret, oidcURL, thunderURL } from './env';

// Every scope the API checks, requested in full: ThunderID puts only the
// requested scopes it allows into a client_credentials token, and a token
// without them is refused on every guarded route. The same list as the Go e2e
// suite's (test/e2e/framework/auth.go); change both.
const ampScopes = [
  'amp:agent:build amp:agent:create amp:agent:delete amp:agent:read amp:agent:suspend',
  'amp:agent:token_manage amp:agent:update',
  'amp:environment:create amp:environment:delete amp:environment:read amp:environment:update',
  'amp:group:create amp:group:delete amp:group:read amp:group:update',
  'amp:events:read amp:events:manage',
  'amp:org:assign_role amp:org:invite_member amp:org:manage_idp amp:org:manage_service_account',
  'amp:org:modify_settings amp:org:remove_member amp:org:read',
  'amp:project:create amp:project:delete amp:project:read amp:project:update',
  'amp:role:create amp:role:delete amp:role:read amp:role:update',
  'amp:profile:read amp:profile:update_attributes',
  'amp:llm_provider_template:create amp:llm_provider_template:read',
  'amp:llm_provider_template:update amp:llm_provider_template:delete',
  'amp:llm_provider:create amp:llm_provider:read amp:llm_provider:update amp:llm_provider:delete',
  'amp:mcp_server:create amp:mcp_server:read amp:mcp_server:update amp:mcp_server:delete',
  'amp:model:create amp:model:read amp:model:update amp:model:delete',
  'amp:model_endpoint:create amp:model_endpoint:read amp:model_endpoint:update amp:model_endpoint:delete',
  'amp:catalog_item:read',
  'amp:ai_gateway:gateway:create amp:ai_gateway:gateway:read amp:ai_gateway:gateway:update',
  'amp:ai_gateway:gateway:delete amp:ai_gateway:gateway:token_manage',
  'amp:ai_gateway:llm_provider_gateway:read amp:ai_gateway:llm_provider_gateway:update',
  'amp:ai_gateway:llm_provider_gateway:deploy amp:ai_gateway:llm_provider_gateway:api_key_manage',
  'amp:ai_gateway:llm_provider_gateway:configure_guardrail amp:ai_gateway:llm_provider_gateway:connect',
  'amp:ai_gateway:model_gateway:read amp:ai_gateway:model_gateway:update',
  'amp:ai_gateway:model_gateway:deploy amp:ai_gateway:model_gateway:api_key_manage',
  'amp:ai_gateway:llm_proxy:create amp:ai_gateway:llm_proxy:read amp:ai_gateway:llm_proxy:update',
  'amp:ai_gateway:llm_proxy:delete amp:ai_gateway:llm_proxy:deploy amp:ai_gateway:llm_proxy:api_key_manage',
  'amp:ai_gateway:mcp_proxy:create amp:ai_gateway:mcp_proxy:read amp:ai_gateway:mcp_proxy:update',
  'amp:ai_gateway:mcp_proxy:delete amp:ai_gateway:mcp_proxy:configure_guardrail',
  'amp:ai_gateway:mcp_proxy:connect amp:ai_gateway:mcp_proxy:api_key_manage',
  'amp:ai_gateway:a2a_proxy:create amp:ai_gateway:a2a_proxy:read amp:ai_gateway:a2a_proxy:update amp:ai_gateway:a2a_proxy:delete',
  'amp:ai_gateway:scope:create amp:ai_gateway:scope:read amp:ai_gateway:scope:update amp:ai_gateway:scope:delete',
  'amp:ai_gateway:cost:read amp:ai_gateway:budget:create amp:ai_gateway:budget:update amp:ai_gateway:budget:delete',
  'amp:ai_gateway:catalog:read',
  'amp:ai_gateway:agent_identity:create amp:ai_gateway:agent_identity:read',
  'amp:ai_gateway:agent_identity:update amp:ai_gateway:agent_identity:delete',
  'amp:ai_gateway:agent_api_key:manage amp:ai_gateway:deploy:non_production amp:ai_gateway:deploy:production',
  'amp:observability:trace:read',
  'amp:observability:plane:manage',
  'amp:observability:evaluator:read',
  'amp:observability:evaluator:create',
  'amp:observability:evaluator:update',
  'amp:observability:evaluator:delete',
  'amp:observability:evaluator:write_code',
  'amp:observability:monitor:read',
  'amp:observability:monitor:create',
  'amp:observability:monitor:update',
  'amp:observability:monitor:delete',
  'amp:observability:monitor:execute',
  'amp:observability:score:read',
  'amp:observability:judge:manage',
  'amp:subscription_plan:read amp:subscription_plan:create amp:subscription_plan:update amp:subscription_plan:delete',
  'amp:ai_hub:webhook_secret:read amp:ai_hub:webhook_secret:create',
  'amp:ai_hub:webhook_secret:rotate amp:ai_hub:webhook_secret:delete',
  'amp:ai_hub:api_portal:read amp:ai_hub:api_portal:create amp:ai_hub:api_portal:update amp:ai_hub:api_portal:delete',
  'amp:ai_hub:publication:read amp:ai_hub:publication:draft_read amp:ai_hub:publication:draft_update',
  'amp:ai_hub:publication:mcp_proxy_publish',
  'amp:ai_hub:publication:agent_publish',
  'amp:shadow_ai_discovery:finding:read amp:shadow_ai_discovery:finding:create',
  'amp:shadow_ai_discovery:finding:update amp:shadow_ai_discovery:finding:delete',
].join(' ');

/**
 * A token for the API's machine client, from the client_credentials grant of
 * ThunderID or, with AMP_AUTH_MODE=oidc, of the mock OpenID Connect provider.
 */
export async function idpToken(): Promise<string> {
  const ctx = await request.newContext();
  const tokenURL = authMode === 'oidc' ? `${oidcURL}/token` : `${thunderURL}/oauth2/token`;
  try {
    const res = await ctx.post(tokenURL, {
      headers: {
        Authorization: `Basic ${Buffer.from(`${idpClientId}:${idpClientSecret}`).toString('base64')}`,
      },
      form: { grant_type: 'client_credentials', scope: ampScopes },
    });
    if (!res.ok()) {
      throw new Error(`the identity provider refused the API client's token request (${res.status()}): ${await res.text()}`);
    }
    return (await res.json()).access_token;
  } finally {
    await ctx.dispose();
  }
}
