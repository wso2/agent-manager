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

import { z } from "zod";
import { useTokenScopes } from "@agent-management-platform/api-client";
import { getAgentManagerUrl, shellQuote } from "@agent-management-platform/shared-component";
import {
  globalConfig,
  type ConnectObservabilityPlaneRequest,
} from "@agent-management-platform/types";

/** The scope that connects, shares, leaves and disconnects the organization's plane. */
export const PLANE_MANAGE_SCOPE = "amp:observability:plane:manage";

/** Whether the signed-in user may manage the organization's plane. */
export function useCanManagePlane(): boolean {
  const { enforced, resolved, scopes } = useTokenScopes();
  return !enforced || (resolved && scopes.has(PLANE_MANAGE_SCOPE));
}

/** The longest name and address the observability module takes. */
export const PLANE_NAME_MAX_LENGTH = 128;
export const PLANE_ADDRESS_MAX_LENGTH = 2048;

export type PlaneAddressField = "otlpEndpoint" | "gatewayOtlpEndpoint" | "queryUrl";

/** What each address is for, in the form and on the page. */
export const PLANE_FIELDS: Record<
  PlaneAddressField,
  { label: string; placeholder: string; hint: string }
> = {
  otlpEndpoint: {
    label: "Agents send spans to",
    placeholder: "e.g. https://otel.example.com",
    hint: "The collector's OTLP/HTTP address (port 4318, behind TLS), as your agents reach it. Leave out /v1/traces.",
  },
  gatewayOtlpEndpoint: {
    label: "AI gateways send spans to (optional)",
    placeholder: "e.g. https://gateway-otel.example.com:4319",
    hint: "The collector's OTLP/gRPC address (port 4319), as your AI gateways reach it: http(s)://host:port, with no path.",
  },
  queryUrl: {
    label: "The console reads traces from",
    placeholder: "e.g. https://traces.example.com",
    hint: "observability-query's address (port 9098, behind HTTPS), as browsers reach it.",
  },
};

export const PLANE_FIELD_ORDER: PlaneAddressField[] = [
  "otlpEndpoint",
  "gatewayOtlpEndpoint",
  "queryUrl",
];

export const EMPTY_PLANE: ConnectObservabilityPlaneRequest = {
  name: "",
  otlpEndpoint: "",
  gatewayOtlpEndpoint: "",
  queryUrl: "",
};

/** What an admin must know before and after the organization moves to another plane. */
export const MOVE_NOTE =
  "After a move, each agent and gateway needs the new plane's address and a new key. " +
  "Traces sent before stay on the plane they were sent to.";

/** What joining another organization's plane means. */
export const JOIN_NOTE =
  "The people who run that plane can read your organization's traces and get your judge " +
  "connection's key. They also receive your users' sign-in tokens when they read traces, and " +
  "can use them in Agent Manager as those users until they expire. Join only a plane of an " +
  "organization you trust, such as another of your company's.";

const address = (required: boolean) => {
  const field = z
    .string()
    .trim()
    .max(PLANE_ADDRESS_MAX_LENGTH, `Use at most ${PLANE_ADDRESS_MAX_LENGTH} characters.`);
  return required ? field.min(1, "Enter the address.") : field;
};

/** Presence and length only: the module checks the addresses' shape and names what is wrong. */
export const planeSchema = z.object({
  name: z
    .string()
    .trim()
    .min(1, "Enter a name.")
    .max(PLANE_NAME_MAX_LENGTH, `Use at most ${PLANE_NAME_MAX_LENGTH} characters.`),
  otlpEndpoint: address(true),
  gatewayOtlpEndpoint: address(false),
  queryUrl: address(true),
});

/** The request as sent: trimmed, the addresses with no trailing slash. */
export function cleanPlane(
  values: ConnectObservabilityPlaneRequest,
): ConnectObservabilityPlaneRequest {
  const clean = (v: string) => v.trim().replace(/\/+$/, "");
  return {
    name: values.name.trim(),
    otlpEndpoint: clean(values.otlpEndpoint),
    gatewayOtlpEndpoint: clean(values.gatewayOtlpEndpoint),
    queryUrl: clean(values.queryUrl),
  };
}

/** The release's Compose bundle and the folder it unpacks to; placeholders for a dev build. */
export function composeBundle(version: string): { url: string; dir: string } {
  const bare = version.trim().replace(/^v/, "");
  if (!bare || bare.includes("dev")) {
    return { url: "<release-bundle-url>", dir: "choreo-ai-gateway-<version>" };
  }
  const dir = `choreo-ai-gateway-${bare}`;
  return {
    url: `https://github.com/wso2/agent-manager/releases/download/amp/v${bare}/${dir}.tar.gz`,
    dir,
  };
}

/** Agent Manager's host name, as the plane's query.core_host names it. */
export function agentManagerHost(): string {
  try {
    return new URL(getAgentManagerUrl()).hostname;
  } catch {
    return "<agent-manager-host>";
  }
}

export const CREDENTIAL_ENV = "OBSERVABILITY_QUERY_CREDENTIAL";
export const CREDENTIAL_PLACEHOLDER = "<the credential above>";

/** The commands and lines of the connect steps; credential is what the .env line copies. */
export function planeCommands(credential: string) {
  const bundle = composeBundle(globalConfig.ampVersion ?? "");
  return {
    download: [
      `curl -fsSL ${shellQuote(bundle.url)} | tar -xz`,
      `cd ${bundle.dir}/observability`,
    ].join("\n"),
    env: `cp .env.example .env\necho "${CREDENTIAL_ENV}=${credential}" >> .env`,
    yaml: [
      "clickhouse:",
      "  url: <your ClickHouse's https URL>",
      "query:",
      `  core_host: ${agentManagerHost()}`,
    ].join("\n"),
    idp: [
      "query:",
      "  key_manager_issuer: <your identity provider's issuer>",
      "  key_manager_audience: <the audiences Agent Manager accepts from it>",
    ].join("\n"),
    setupSql: [
      "docker compose run --rm observability-setup-sql > observability-setup.sql",
      "clickhouse-client --host <your ClickHouse host> --secure --user <admin> --ask-password --multiquery < observability-setup.sql",
    ].join("\n"),
    ca: "echo 'OBSERVABILITY_CORE_CA_DIR=./ca' >> .env",
    start: "docker compose up -d --wait",
    restart: "docker compose up -d --wait --force-recreate observability-query",
  };
}
