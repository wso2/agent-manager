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
export const PLANE_MANAGE_SCOPE = "acp:observability:plane:manage";

/** Whether the signed-in user may manage the organization's plane. */
export function useCanManagePlane(): boolean {
  const { enforced, resolved, scopes } = useTokenScopes();
  return !enforced || (resolved && scopes.has(PLANE_MANAGE_SCOPE));
}

/** The longest name and address the observability module takes. */
export const PLANE_NAME_MAX_LENGTH = 128;
export const PLANE_ADDRESS_MAX_LENGTH = 2048;

export type PlaneAddressField = "otlpEndpoint" | "gatewayOtlpEndpoint" | "controllerUrl";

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
    label: "AI gateways send spans to",
    placeholder: "e.g. https://gateway-otel.example.com:4319",
    hint: "The collector's OTLP/gRPC address (port 4319), as your AI gateways reach it: http(s)://host:port, with no path. Filled in from the agents' address; change it if gateways reach the collector elsewhere.",
  },
  controllerUrl: {
    label: "The console reads traces from",
    placeholder: "e.g. https://traces.example.com",
    hint: "observability-controller's address (port 9098, behind HTTPS), as browsers reach it.",
  },
};

export const PLANE_FIELD_ORDER: PlaneAddressField[] = [
  "otlpEndpoint",
  "gatewayOtlpEndpoint",
  "controllerUrl",
];

export const EMPTY_PLANE: ConnectObservabilityPlaneRequest = {
  name: "",
  otlpEndpoint: "",
  gatewayOtlpEndpoint: "",
  controllerUrl: "",
};

/** What an admin must know before and after the organization moves to another plane. */
export const MOVE_NOTE =
  "After a move, each agent and gateway needs the new plane's address and a new key. " +
  "Traces sent before stay on the plane they were sent to.";

/** What joining another organization's plane means. */
export const JOIN_NOTE =
  "The people who run that plane can read your organization's traces and get your judge " +
  "connection's key. They also receive your users' sign-in tokens when they read traces, and " +
  "can use them in ACP as those users until they expire. Join only a plane of an " +
  "organization you trust, such as another of your company's.";

const address = () =>
  z
    .string()
    .trim()
    .min(1, "Enter the address.")
    .max(PLANE_ADDRESS_MAX_LENGTH, `Use at most ${PLANE_ADDRESS_MAX_LENGTH} characters.`);

/** The OTLP/gRPC port of the collector, which also serves OTLP/HTTP for agents. */
const GATEWAY_OTLP_PORT = "4319";

/**
 * The gateways' address the agents' one suggests: the same scheme and host on port 4319, since one
 * collector serves both. Empty when the agents' address isn't a URL yet.
 */
export function gatewayFromOtlp(otlp: string): string {
  try {
    const u = new URL(otlp.trim());
    if ((u.protocol !== "http:" && u.protocol !== "https:") || !u.hostname) return "";
    return `${u.protocol}//${u.hostname}:${GATEWAY_OTLP_PORT}`;
  } catch {
    return "";
  }
}

/** Presence and length only: the module checks the addresses' shape and names what is wrong. */
export const planeSchema = z.object({
  name: z
    .string()
    .trim()
    .min(1, "Enter a name.")
    .max(PLANE_NAME_MAX_LENGTH, `Use at most ${PLANE_NAME_MAX_LENGTH} characters.`),
  otlpEndpoint: address(),
  gatewayOtlpEndpoint: address(),
  controllerUrl: address(),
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
    controllerUrl: clean(values.controllerUrl),
  };
}

/**
 * The release's Compose bundle and the folder it unpacks to, from the release tag
 * `<dist>/v<version>`; null for a dev build, which has no release.
 */
export function composeBundle(version: string, dist: string): { url: string; dir: string } | null {
  const bare = version.trim().replace(/^v/, "");
  const name = dist.trim();
  if (!bare || !name || bare.includes("dev")) return null;
  const dir = `${name}-${bare}`;
  return {
    url: `https://github.com/wso2/agent-manager/releases/download/${name}/v${bare}/${dir}.tar.gz`,
    dir,
  };
}

/** The paths of ACP's channel, on its internal port, and of its public keys. */
const CHANNEL_PATH = "/api/internal/v1/ws/observability/connect";
const KEYS_PATH = "/auth/external/jwks.json";
/** ACP's internal port, which controller.core_host stands for. */
const INTERNAL_PORT = "9243";
/** This machine as the plane's containers name it: their own localhost is the container. */
const DOCKER_HOST = "host.docker.internal";

const isThisMachine = (host: string) =>
  host === "localhost" || host.endsWith(".localhost") || host === "127.0.0.1" || host === "[::1]";

const parseUrl = (value: string): URL | null => {
  try {
    return new URL(value);
  } catch {
    return null;
  }
};

/**
 * observability.yaml's controller lines, which say how the plane reaches this ACP: `api` is ACP as
 * browsers reach it, `internal` its internal address and `origin` the console's. core_host alone
 * when it stands for the same addresses; else each address, with this machine named as the plane's
 * containers reach it and its self-signed certificate left unchecked. An internal address on this
 * machine while ACP has a host name is the unset default, so that host name stands for it.
 */
export function coreLines(apiUrl: string, internalUrl: string, origin: string): string[] {
  const api = parseUrl(apiUrl);
  const internal = parseUrl(internalUrl);
  if (!api || !internal) return [`  core_host: ${api?.hostname ?? "<acp-host>"}`];
  const internalHost =
    isThisMachine(internal.hostname) && !isThisMachine(api.hostname)
      ? api.hostname
      : internal.hostname;
  const standard =
    api.protocol === "https:" &&
    api.port === "" &&
    internalHost === api.hostname &&
    internal.port === INTERNAL_PORT &&
    origin === `https://${api.hostname}`;
  if (standard) return [`  core_host: ${api.hostname}`];
  const reach = (host: string) => (isThisMachine(host) ? DOCKER_HOST : host);
  const port = (u: URL) => (u.port ? `:${u.port}` : "");
  const lines = [
    `  channel_url: wss://${reach(internalHost)}${port(internal)}${CHANNEL_PATH}`,
    `  keys_url: ${api.protocol}//${reach(api.hostname)}${port(api)}${KEYS_PATH}`,
    `  allowed_origins: ${origin}`,
  ];
  if (isThisMachine(internalHost)) lines.push("  core_insecure_skip_verify: true");
  return lines;
}

export const CREDENTIAL_ENV = "OBSERVABILITY_CONTROLLER_CREDENTIAL";
export const CREDENTIAL_PLACEHOLDER = "<the credential above>";
const CLICKHOUSE_PLACEHOLDER = "<your ClickHouse's https URL>";

/** The commands and lines of the connect steps; the ClickHouse URL fills its line when typed. */
export function planeCommands(clickhouseUrl = "") {
  const bundle = composeBundle(globalConfig.acpVersion ?? "", globalConfig.acpDist ?? "");
  return {
    // Null on a dev build, which has no release to download.
    download: bundle
      ? [`curl -fsSL ${shellQuote(bundle.url)} | tar -xz`, `cd ${bundle.dir}/observability`].join(
          "\n",
        )
      : null,
    env: "cp .env.example .env",
    yaml: [
      "clickhouse:",
      `  url: ${clickhouseUrl.trim() || CLICKHOUSE_PLACEHOLDER}`,
      "controller:",
      ...coreLines(
        getAgentManagerUrl(),
        globalConfig.gatewayControlPlaneUrl ?? "",
        window.location.origin,
      ),
    ].join("\n"),
    idp: [
      "controller:",
      "  key_manager_issuer: <your identity provider's issuer>",
      "  key_manager_audience: <the audiences ACP accepts from it>",
    ].join("\n"),
    setupSql: [
      "docker compose run --rm observability-setup-sql > observability-setup.sql",
      "clickhouse-client --host <your ClickHouse host> --secure --user <admin> --ask-password --multiquery < observability-setup.sql",
    ].join("\n"),
    ca: "echo 'OBSERVABILITY_CORE_CA_DIR=./ca' >> .env",
    start: "docker compose up -d --wait",
    restart: "docker compose up -d --wait --force-recreate observability-controller",
  };
}
