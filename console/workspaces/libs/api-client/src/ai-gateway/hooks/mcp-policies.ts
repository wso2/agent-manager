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

import { useAuthHooks } from "@agent-management-platform/auth";
import { globalConfig } from "@agent-management-platform/types";
import { listAvailableMCPPolicies } from "../apis/mcp-proxies";
import { useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";

export interface MCPPolicyDefinition {
  name: string;
  version: string;
  policyHubVersion?: string;
  displayName: string;
  description: string;
  provider: string;
  categories: string[];
  isLatest: boolean;
  unavailableReason?: string;
}

export interface MCPPoliciesCatalogResponse {
  count: number;
  data: MCPPolicyDefinition[];
}

function getMCPPoliciesCatalogUrl(): string {
  const url = globalConfig.guardrailsCatalogUrl;

  if (!url) return "";

  try {
    const mcpPoliciesUrl = new URL(url);
    mcpPoliciesUrl.searchParams.set("categories", "MCP");
    if (!mcpPoliciesUrl.searchParams.has("limit")) {
      mcpPoliciesUrl.searchParams.set("limit", "50");
    }
    return mcpPoliciesUrl.toString();
  } catch {
    return "";
  }
}

/**
 * Subscription policies the gateways ship but the policy hub doesn't list under MCP. Each is added
 * to the catalog only when every gateway of the organization reports it at this major version;
 * once the hub lists it, the hub's entry is used instead.
 */
const GATEWAY_ONLY_MCP_POLICIES: {
  name: string;
  major: string;
  definition: Omit<MCPPolicyDefinition, "name" | "version" | "policyHubVersion">;
}[] = [
  {
    name: "subscription-validation",
    major: "v2",
    definition: {
      displayName: "Subscription Validation",
      description:
        "Checks that the caller holds an active subscription to this MCP server " +
        "(the Subscription-Key header) and records its plan for the rate-limit policies after it.",
      provider: "Choreo Labs",
      categories: ["MCP", "Subscription"],
      isLatest: true,
    },
  },
  {
    name: "subscription-tool-ratelimit",
    major: "v1",
    definition: {
      displayName: "Subscription Tool Rate Limit",
      description: "Limits tool calls to the tool-call limits of the caller's subscription plan.",
      provider: "Choreo Labs",
      categories: ["MCP", "Subscription"],
      isLatest: true,
    },
  },
];

export function useMCPPoliciesCatalog(orgName?: string) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const url = getMCPPoliciesCatalogUrl();
  const { getToken } = useAuthHooks();

  return useApiQuery<MCPPoliciesCatalogResponse>({
    queryKey: ["MCP policies catalog", url, orgName],
    enabled: gatewayPresent && Boolean(url && orgName),
    queryFn: async () => {
      if (!url) {
        throw new Error("MCP policies catalog URL is not configured.");
      }
      if (!orgName) {
        throw new Error("Organization name is required to list MCP policies.");
      }

      const token = await getToken();
      const [available, res] = await Promise.all([
        listAvailableMCPPolicies({ orgName }, async () => token),
        fetch(url, {
          headers: token
            ? { Authorization: `Bearer ${token}` }
            : undefined,
        }),
      ]);
      if (!res.ok) {
        const text = await res.text().catch(() => "");
        throw new Error(
          text || `Failed to fetch MCP policies catalog: ${res.status}`,
        );
      }
      const gatewayPolicies = available.list ?? [];
      // The version the gateways run of each policy at each major version, the highest minor when
      // they report several.
      const gatewayVersionByMajor = new Map<string, string>();
      for (const policy of gatewayPolicies) {
        const key = `${policy.name}:${normalizePolicyVersionToMajor(policy.version)}`;
        const known = gatewayVersionByMajor.get(key);
        if (!known || compareMinor(policy.version, known) > 0) {
          gatewayVersionByMajor.set(key, policy.version);
        }
      }
      const catalog = (await res.json()) as MCPPoliciesCatalogResponse;
      // Every MCP policy the hub lists, saved at its major version. A policy the gateways run at
      // that major version is described at the minor version they run (the hub keeps the older
      // versions' definitions), so its settings are the ones the gateways take. Any other is listed
      // with the reason it can't be added.
      const seen = new Set<string>();
      const data: MCPPolicyDefinition[] = [];
      for (const policy of catalog.data ?? []) {
        const version = normalizePolicyVersionToMajor(policy.version);
        const key = `${policy.name}:${version}`;
        if (seen.has(key)) continue;
        seen.add(key);
        const gatewayVersion = gatewayVersionByMajor.get(key);
        if (gatewayVersion) {
          data.push({
            ...policy,
            version,
            // A gateway newer than the hub's latest is described by the hub's latest.
            policyHubVersion: compareMinor(gatewayVersion, policy.version) > 0
              ? policy.version
              : normalizePolicyVersionToMinor(gatewayVersion),
          });
          continue;
        }
        const otherMajors = [
          ...new Set(
            gatewayPolicies
              .filter((gw) => gw.name === policy.name)
              .map((gw) => normalizePolicyVersionToMajor(gw.version)),
          ),
        ];
        data.push({
          ...policy,
          version,
          policyHubVersion: policy.version,
          unavailableReason: otherMajors.length > 0
            ? `The organization's gateways run ${otherMajors.join(", ")} of this policy, not ${version}.`
            : "Not every gateway of the organization runs this policy.",
        });
      }
      // Policies the gateways report that the policy hub doesn't list for MCP yet, described here
      // and shown only while the gateways have them (with the gateways' version).
      for (const known of GATEWAY_ONLY_MCP_POLICIES) {
        if (data.some((policy) => policy.name === known.name && policy.version === known.major)) {
          continue;
        }
        const gatewayVersion = gatewayVersionByMajor.get(`${known.name}:${known.major}`);
        if (!gatewayVersion) continue;
        data.push({
          ...known.definition,
          name: known.name,
          version: normalizePolicyVersionToMajor(gatewayVersion),
          policyHubVersion: undefined,
        });
      }
      // The policies that can be added first, each group in the hub's order.
      data.sort(
        (a, b) => Number(Boolean(a.unavailableReason)) - Number(Boolean(b.unavailableReason)),
      );
      return {
        ...catalog,
        count: data.length,
        data,
      };
    },
  });
}

export function useMCPPolicyDefinition(
  name: string | undefined,
  version: string | undefined,
) {
  const gatewayPresent = useUIModulePresent("ai-gateway");
  const baseUrl = globalConfig.guardrailsDefinitionBaseUrl;
  const { getToken } = useAuthHooks();
  const enabled = Boolean(baseUrl && name && version);

  return useApiQuery<string>({
    queryKey: ["MCP policy definition", baseUrl, name, version],
    enabled: gatewayPresent && enabled,
    queryFn: async () => {
      if (!baseUrl || !name || !version) {
        throw new Error(
          "MCP policy definition base URL, policy name, and version are required.",
        );
      }

      const token = await getToken();
      const url =
        `${baseUrl}/${encodeURIComponent(name)}`
        + `/versions/${encodeURIComponent(version)}`
        + `/definition`;
      const res = await fetch(url, {
        headers: token
          ? { Authorization: `Bearer ${token}` }
          : undefined,
      });
      if (!res.ok) {
        const text = await res.text().catch(() => "");
        throw new Error(
          text || `Failed to fetch MCP policy definition: ${res.status}`,
        );
      }
      return res.text();
    },
  });
}

export function normalizePolicyVersionToPolicyHubMinor(version: string): string {
  return normalizePolicyVersionToMinor(version);
}

function normalizePolicyVersionToMinor(version: string): string {
  const trimmedVersion = version.trim();
  if (!trimmedVersion) return trimmedVersion;

  let versionWithoutPrefix = trimmedVersion;
  if (versionWithoutPrefix.toLowerCase().startsWith("v")) {
    versionWithoutPrefix = versionWithoutPrefix.slice(1);
  }
  if (!versionWithoutPrefix) return trimmedVersion;

  const parts = versionWithoutPrefix.split(".");
  if (parts.length === 1) {
    return /^\d+$/.test(parts[0]) ? `${parts[0]}.0` : trimmedVersion;
  }
  const major = parts[0].trim();
  const minor = parts[1].trim();
  if (!/^\d+$/.test(major) || !/^\d+$/.test(minor)) {
    return trimmedVersion;
  }
  return `${major}.${minor}`;
}

/** Orders two versions of one major version by their minor version; 0 when either isn't numeric. */
function compareMinor(a: string, b: string): number {
  const minor = (version: string) => Number(normalizePolicyVersionToMinor(version).split(".")[1]);
  const diff = minor(a) - minor(b);
  return Number.isNaN(diff) ? 0 : diff;
}

function normalizePolicyVersionToMajor(version: string): string {
  const trimmedVersion = version.trim();
  if (!trimmedVersion) return trimmedVersion;

  let versionWithoutPrefix = trimmedVersion;
  if (versionWithoutPrefix.toLowerCase().startsWith("v")) {
    versionWithoutPrefix = versionWithoutPrefix.slice(1);
  }
  if (!versionWithoutPrefix) return trimmedVersion;

  let majorVersion = versionWithoutPrefix;
  const dotIndex = majorVersion.indexOf(".");
  if (dotIndex >= 0) majorVersion = majorVersion.slice(0, dotIndex);
  const dashIndex = majorVersion.indexOf("-");
  if (dashIndex >= 0) majorVersion = majorVersion.slice(0, dashIndex);
  majorVersion = majorVersion.trim();
  if (!/^\d+$/.test(majorVersion)) return trimmedVersion;
  return `v${majorVersion}`;
}
