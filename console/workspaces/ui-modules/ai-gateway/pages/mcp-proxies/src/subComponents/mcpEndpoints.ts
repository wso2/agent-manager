/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { MCPProxyEndpoint } from "@agent-management-platform/types";
import type { EndpointDraft } from "./EndpointFormFields";

// Default for a brand-new endpoint (no prior config) — matches upstream's
// long-standing default (AddMCPProxyForm on main hardcodes the same shape):
// every new proxy requires an X-API-Key header until an admin deliberately
// changes it.
export const DEFAULT_ENDPOINT_SECURITY = {
  enabled: true,
  apiKey: {
    enabled: true,
    key: "X-API-Key",
    in: "header" as const,
  },
};

// The auth-type rule lives in shared-component so the agent creation and
// configuration pages derive their runtime variables from the same definition
// this page renders. Re-exported here for existing importers.
export {
  CAPABILITY_SECTION_KEY,
  getCapabilityId,
  isToolBlockedByAcl,
  parseAclSection,
  type CapabilityKind,
} from "@agent-management-platform/shared-component";
export {
  getAuthenticationTypeLabel,
  isAPIKeySecurityEnabled,
  resolveAuthenticationType,
  type AuthenticationType,
} from "@agent-management-platform/shared-component";

/**
 * Converts a native backend endpoint into the form's editable draft (1:1). The draft's
 * client `id` carries the endpoint handle so the save path can preserve the endpoint's
 * identity.
 *
 * The endpoint names gateways by handle; the form works per environment, so `envOfGateway`
 * (from the organization's gateway list) places each gateway in its environment. A gateway it
 * cannot place is never shown in the form, so it is kept aside in `hiddenGateways` and saved
 * as is.
 */
export function endpointToDraft(
  endpoint: MCPProxyEndpoint,
  envOfGateway: (gatewayHandle: string) => string | undefined = () => undefined,
): EndpointDraft {
  const gatewayByEnv: Record<string, string> = {};
  const hiddenGateways: string[] = [];
  (endpoint.gateways ?? []).forEach((gatewayHandle) => {
    const envId = envOfGateway(gatewayHandle);
    if (envId) gatewayByEnv[envId] = gatewayHandle;
    else hiddenGateways.push(gatewayHandle);
  });
  return {
    id: endpoint.id,
    name: endpoint.name ?? "",
    resilienceTimeout: endpoint.resilience?.timeout ?? "",
    resilienceIdleTimeout: endpoint.resilience?.idleTimeout ?? "",
    environments: Object.keys(gatewayByEnv),
    gatewayByEnv,
    hiddenGateways,
  };
}

/**
 * Longest handle we derive from a blank-name endpoint. The backend composes the deployed
 * gateway artifact's name/displayName as `{proxyHandle}-{endpointHandle}-{envUUID}`, which
 * must stay within the gateway's 100-char displayName limit. A raw URL host
 *  slugifies to ~70 chars and blows that budget once the proxy handle and
 * 32-char environment suffix are added — deploying then fails gateway-side. Bounding the
 * derived handle keeps the blank-name case well clear; the backend still validates the
 * full composite for callers that bypass this derivation.
 */
const MAX_DERIVED_ENDPOINT_HANDLE_LENGTH = 30;

/**
 * Derives an endpoint handle (id) from its name, and failing that a positional `endpoint-N`.
 * The result is slugified to the `[a-z0-9-]` handle charset and bounded to
 * MAX_DERIVED_ENDPOINT_HANDLE_LENGTH so the backend's composite artifact handle stays within
 * the gateway's length limit.
 *
 * When `usedHandles` is supplied, the derived handle is de-duplicated against it (two new
 * endpoints sharing a name would otherwise collide, which the backend rejects
 * via UNIQUE(mcp_proxy_uuid, handle)): a numeric suffix is appended until unique, and the
 * chosen handle is added to the set so subsequent calls see it.
 */
export function deriveEndpointHandle(
  draft: Pick<EndpointDraft, "name">,
  index: number,
  usedHandles?: Set<string>,
): string {
  const positional = `endpoint-${index + 1}`;
  const base = boundHandle(slugify(draft.name ?? "")) || positional;

  if (!usedHandles) return base;

  let handle = base;
  let suffix = 2;
  while (usedHandles.has(handle)) {
    // Reserve room for the suffix so the collision-resolved handle still honours
    // MAX_DERIVED_ENDPOINT_HANDLE_LENGTH (a bare `${base}-${suffix}` would overrun it).
    const suffixStr = `-${suffix}`;
    const truncatedBase =
      boundHandle(base, MAX_DERIVED_ENDPOINT_HANDLE_LENGTH - suffixStr.length) ||
      positional;
    handle = `${truncatedBase}${suffixStr}`;
    suffix += 1;
  }
  usedHandles.add(handle);
  return handle;
}

/**
 * The gateway handles an endpoint is saved with: the one picked for each of its environments, plus
 * the gateways the form could not show (see endpointToDraft), which the user cannot have
 * removed. Both come from the draft, so a refetch while the form is open changes nothing.
 */
export function draftGateways(draft: EndpointDraft): string[] {
  const picked = draft.environments
    .map((environmentUuid) => draft.gatewayByEnv?.[environmentUuid])
    .filter((gatewayHandle): gatewayHandle is string => Boolean(gatewayHandle));
  return Array.from(new Set([...picked, ...(draft.hiddenGateways ?? [])]));
}

/**
 * Converts an edited draft into a native backend endpoint (1:1). When an `existing`
 * endpoint is supplied (edit path), its policies and security are preserved and its handle
 * is reused. The endpoint's gateways are the ones picked in the form, plus any the form could
 * not show (see draftGateways). The upstream and capabilities are the MCP server's.
 */
export function draftToEndpoint(
  draft: EndpointDraft,
  index: number,
  existing?: MCPProxyEndpoint,
  usedHandles?: Set<string>,
): MCPProxyEndpoint {
  const name = (draft.name ?? "").trim();

  // An edited endpoint keeps its handle; register it so freshly-derived handles for
  // new endpoints in the same batch don't collide with it.
  let id: string;
  if (existing?.id !== undefined) {
    id = existing.id;
    usedHandles?.add(id);
  } else {
    id = deriveEndpointHandle(draft, index, usedHandles);
  }

  const trimmedResilienceTimeout = draft.resilienceTimeout.trim();
  const trimmedResilienceIdleTimeout = draft.resilienceIdleTimeout.trim();

  return {
    id,
    name: name || undefined,
    resilience:
      trimmedResilienceTimeout || trimmedResilienceIdleTimeout
        ? {
            timeout: trimmedResilienceTimeout || undefined,
            idleTimeout: trimmedResilienceIdleTimeout || undefined,
          }
        : undefined,
    policies: existing?.policies,
    security: existing?.security ?? DEFAULT_ENDPOINT_SECURITY,
    gateways: draftGateways(draft),
    // A URL proxy's source is its endpoint's upstream: the form doesn't edit it, but the API
    // needs it on every write, so an edited endpoint keeps the one it was read with.
    ...(existing?.upstream !== undefined ? { upstream: existing.upstream } : {}),
  };
}

function slugify(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

// Truncates an already-slugified handle to `max` (default MAX_DERIVED_ENDPOINT_HANDLE_LENGTH),
// stripping any hyphen the cut leaves dangling so the result stays a clean `[a-z0-9-]` handle.
// Callers reserving room for a de-dup suffix pass a smaller `max` so the suffixed handle still
// honours MAX_DERIVED_ENDPOINT_HANDLE_LENGTH.
function boundHandle(
  handle: string,
  max: number = MAX_DERIVED_ENDPOINT_HANDLE_LENGTH,
): string {
  if (handle.length <= max) return handle;
  return handle.slice(0, max).replace(/-+$/g, "");
}

/** A gateway placement's state as the chips show it: DEPLOYING reads "Deploying". */
export function placementStatusLabel(status: string | undefined): string | undefined {
  if (!status) return undefined;
  const lower = status.toLowerCase();
  return lower.charAt(0).toUpperCase() + lower.slice(1);
}
