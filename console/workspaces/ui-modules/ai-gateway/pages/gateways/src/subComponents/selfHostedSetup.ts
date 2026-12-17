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

import type { GatewayTokenInfo } from "@agent-management-platform/types";
import { getAmpChartRegistry, shellQuote } from "@agent-management-platform/shared-component";

/** Where releases publish the product chart, unless the install uses a private registry. */
const PUBLIC_CHART_REGISTRY = "ghcr.io/wso2/agent-manager/helm-charts";

/** The only product's name, for its Helm chart and Compose bundle; there is no setting for it. */
const PRODUCT_DIST = "choreo-ai-gateway";

/** The namespace the Helm steps install into; the commands show it, to change. */
export const HELM_NAMESPACE = "gateways";

/** The product's Helm chart, whose mode gateway runs a gateway of your own. */
export function productChartRef(): string {
  return `oci://${getAmpChartRegistry() || PUBLIC_CHART_REGISTRY}/${PRODUCT_DIST}`;
}

/** What a gateway of your own needs to connect, from the console's settings. */
interface GatewaySettings {
  /** Agent Manager's internal server, https://<host>:<port>. */
  cpUrl: string;
  /** Agent Manager's key set, <public URL>/auth/external/jwks.json. */
  jwksUrl: string;
  /** The host name agents call the gateway at. */
  host: string;
  token: string;
  thunderIssuer?: string;
  thunderJwksUrl?: string;
}

export interface HelmOptions extends GatewaySettings {
  /** The gateway's full name, recorded in its token Secret. */
  gateway: string;
  release: string;
  namespace: string;
  chartRef: string;
  version: string;
  /** A Secret with the CA that signed Agent Manager's internal certificate. */
  caSecret?: string;
}

export interface HelmCommands {
  secret: string;
  install: string;
  /** Restarts the controller after a new token, by labels: a long release name is hashed. */
  restart: string;
}

/**
 * The token goes in a Secret, never on the helm command line, where it would land in
 * the shell history and the Helm release record. The Secret also records the gateway's
 * full name: a long name's release is shortened, and two gateways whose releases still
 * meet must not overwrite each other's token.
 */
export function helmCommands(opts: HelmOptions): HelmCommands {
  const tokenSecret = `${opts.release}-token`;
  const ns = shellQuote(opts.namespace);
  const gateway = shellQuote(opts.gateway);
  const sets: [string, string][] = [
    ["mode", "gateway"],
    ["gateway.controlPlane.url", shellQuote(opts.cpUrl)],
    ["gateway.controlPlane.token.existingSecret", tokenSecret],
    ...(opts.caSecret
      ? [["gateway.controlPlane.caSecret", shellQuote(opts.caSecret)] as [string, string]]
      : []),
    ["gateway.amp.jwksUrl", shellQuote(opts.jwksUrl)],
    ["gateway.listener.host", shellQuote(opts.host)],
    ...(opts.thunderIssuer && opts.thunderJwksUrl
      ? ([
          ["gateway.thunder.issuer", shellQuote(opts.thunderIssuer)],
          ["gateway.thunder.jwksUrl", shellQuote(opts.thunderJwksUrl)],
        ] as [string, string][])
      : []),
  ];
  return {
    secret: [
      `kubectl create namespace ${ns} --dry-run=client -o yaml | kubectl apply -f -`,
      `owner="$(kubectl get secret ${tokenSecret} -n ${ns} --ignore-not-found ` +
        "-o go-template='{{if .data.gateway}}{{base64decode .data.gateway}}{{end}}')\"",
      `if [ -n "$owner" ] && [ "$owner" != ${gateway} ]; then`,
      `  echo "Secret ${tokenSecret} holds the token of gateway $owner: ` +
        `install this one under another release name" >&2`,
      "else",
      // Create or replace: after Reconfigure the Secret already holds the revoked token.
      `  kubectl create secret generic ${tokenSecret} -n ${ns} --from-literal=token=${shellQuote(opts.token)} ` +
        `--from-literal=gateway=${gateway} --dry-run=client -o yaml | kubectl apply -f -`,
      "fi",
    ].join("\n"),
    install: [
      `helm install ${opts.release} ${opts.chartRef} --version ${opts.version} -n ${ns} \\`,
      ...sets.map(([key, value], i) => `  --set ${key}=${value}${i < sets.length - 1 ? " \\" : ""}`),
    ].join("\n"),
    restart:
      `kubectl rollout restart deployment -n ${ns} ` +
      `-l app.kubernetes.io/instance=${opts.release},app.kubernetes.io/component=controller`,
  };
}

export interface DockerOptions extends GatewaySettings {
  /** The gateway's name: its folder and Compose project. */
  name: string;
  /** The release's Compose bundle (.tar.gz). */
  bundleUrl: string;
  /** The folder the bundle unpacks to: <dist>-<version>. */
  dist: string;
}

export interface DockerCommands {
  download: string;
  configure: string;
  start: string;
}

/** gateway-standalone/ from the release's Compose bundle, configured in its .env. */
export function dockerCommands(opts: DockerOptions): DockerCommands {
  // A Compose project of its own, so another gateway on the machine never takes it over.
  const project = `amp-gateway-${opts.name.toLowerCase().replace(/[^a-z0-9_-]/g, "-")}`;
  const env = [
    `COMPOSE_PROJECT_NAME=${project}`,
    `GATEWAY_CONTROLPLANE_URL=${opts.cpUrl}`,
    `GATEWAY_TOKEN=${opts.token}`,
    `GATEWAY_AMP_JWKS_URL=${opts.jwksUrl}`,
    `GATEWAY_HOST=${opts.host}`,
    ...(opts.thunderIssuer && opts.thunderJwksUrl
      ? [`GATEWAY_THUNDER_ISSUER=${opts.thunderIssuer}`, `GATEWAY_THUNDER_JWKS_URL=${opts.thunderJwksUrl}`]
      : []),
  ];
  return {
    download: [
      `mkdir -p ${shellQuote(opts.name)} && cd ${shellQuote(opts.name)}`,
      `curl -fsSL ${shellQuote(opts.bundleUrl)} | tar -xz`,
      `cd ${opts.dist}/gateway-standalone`,
    ].join("\n"),
    configure: ["cat > .env << 'ENVFILE'", ...env, "ENVFILE"].join("\n"),
    // Recreated, so a token written by Reconfigure reaches the running controller.
    start: "docker compose up -d --force-recreate --wait",
  };
}

/** FNV-1a: a short, stable fingerprint of a string, as 8 hex digits. */
function fingerprint(value: string): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < value.length; i++) {
    hash ^= value.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash.toString(16).padStart(8, "0");
}

/**
 * A gateway's name as a Helm release name: Helm takes at most 53 characters. A name of
 * up to 44 is kept; a longer one becomes its first 44 characters, "-" and a fingerprint
 * of the whole name, always 53. A kept name is never 53 long, so it never matches another
 * gateway's shortened one. Two long names can still, rarely, share a fingerprint and so a
 * release: helmCommands' token Secret records the full name and refuses the other gateway.
 */
export function helmReleaseName(gatewayName: string): string {
  if (gatewayName.length <= 44) return gatewayName;
  return `${gatewayName.slice(0, 44)}-${fingerprint(gatewayName)}`;
}

/**
 * Agent Manager's internal URL with a port, as the chart's gateway mode and the standalone
 * gateway take it: an https URL without one (behind an Ingress) is on 443.
 */
export function withPort(url: string): string {
  const trimmed = url.trim().replace(/\/+$/, "");
  try {
    const parsed = new URL(trimmed);
    // URL drops a default port, so look for one in the text itself.
    const explicitPort = /^https:\/\/[^/]*:\d+$/.test(trimmed);
    if (parsed.protocol === "https:" && parsed.port === "" && !explicitPort) return `${trimmed}:443`;
  } catch {
    // Not a URL: shown as it is.
  }
  return trimmed;
}

/**
 * The release's Compose bundle and the folder it unpacks to, for a version such as
 * "v2.0.0" or "2.0.0". Placeholders for a dev build, which has no release.
 */
export function composeBundle(version: string): { url: string; dir: string } {
  const bare = version.trim().replace(/^v/, "");
  if (!bare || bare.includes("dev")) {
    return { url: "<release-bundle-url>", dir: `${PRODUCT_DIST}-<version>` };
  }
  const dir = `${PRODUCT_DIST}-${bare}`;
  return {
    url: `https://github.com/wso2/agent-manager/releases/download/amp/v${bare}/${dir}.tar.gz`,
    dir,
  };
}

/** The host of an http(s) URL, or "" when it is not one. */
export function hostOf(url: string): string {
  try {
    return new URL(url.trim()).hostname;
  } catch {
    return "";
  }
}

export const activeTokens = (tokens: GatewayTokenInfo[]): GatewayTokenInfo[] =>
  tokens.filter((token) => token.status === "active");

/**
 * Revokes every active token, then mints one. A gateway holds at most two
 * active tokens, so minting first would fail with a conflict.
 */
export async function reconfigureToken(
  listActiveTokenIds: () => Promise<string[]>,
  revoke: (tokenId: string) => Promise<unknown>,
  create: () => Promise<string>,
): Promise<string> {
  const tokenIds = await listActiveTokenIds();
  await Promise.all(tokenIds.map((tokenId) => revoke(tokenId)));
  return create();
}

/**
 * An http(s) URL with a host name, no user information and nothing after the authority
 * but an optional "/": what the backend accepts as a gateway endpoint.
 */
export const isGatewayBaseUrl = (value: string): boolean => {
  const trimmed = value.trim();
  // URL parsing drops an empty "?" or "#", so look for them in the input itself.
  if (trimmed.includes("?") || trimmed.includes("#")) return false;
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return false;
  }
  return (
    (url.protocol === "http:" || url.protocol === "https:") &&
    url.hostname !== "" &&
    url.username === "" &&
    url.password === "" &&
    url.pathname === "/"
  );
};

