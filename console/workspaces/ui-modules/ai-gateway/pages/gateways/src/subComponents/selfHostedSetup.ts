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
import { getAcpChartRegistry, shellQuote } from "@agent-management-platform/shared-component";

/** Where releases publish the product chart, unless the install uses a private registry. */
const PUBLIC_CHART_REGISTRY = "ghcr.io/wso2/agent-manager/helm-charts";

/** The only product's name, for its Helm chart and Compose bundle; there is no setting for it. */
const PRODUCT_DIST = "choreo-ai-gateway";

/** The namespace the Helm steps install into; the commands show it, to change. */
export const HELM_NAMESPACE = "gateways";

/** The product's Helm chart, whose mode gateway runs a gateway of your own. */
export function productChartRef(): string {
  return `oci://${getAcpChartRegistry() || PUBLIC_CHART_REGISTRY}/${PRODUCT_DIST}`;
}

/** What a gateway of your own needs to connect, from the console's settings. */
interface GatewaySettings {
  /** ACP's internal server, https://<host>:<port>. */
  cpUrl: string;
  /** ACP's key set, <public URL>/auth/external/jwks.json. */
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
  /** A Secret with the CA that signed ACP's internal certificate. */
  caSecret?: string;
}

export interface HelmCommands {
  secret: string;
  /** Writes the gateway's settings to <release>-values.yaml. */
  values: string;
  install: string;
  /** Restarts the controller after a new token, by labels: a long release name is hashed. */
  restart: string;
}

/** A YAML double-quoted string: JSON's escapes are YAML's. */
const yamlString = (value: string): string => JSON.stringify(value);

/** The CA Secret's wiring: the controller (its connection to ACP) and the runtime (the key set). */
const caWiring = (caSecret: string): string[] => [
  "      deployment: &ca",
  "        extraEnv:",
  "          - name: SSL_CERT_DIR",
  "            value: /etc/ssl/certs:/etc/gateway/controlplane-ca",
  "        extraVolumes:",
  "          - name: controlplane-ca",
  "            secret:",
  `              secretName: ${yamlString(caSecret)}`,
  "              items:",
  "                - key: ca.crt",
  "                  path: ca.crt",
  "        extraVolumeMounts:",
  "          - name: controlplane-ca",
  "            mountPath: /etc/gateway/controlplane-ca",
  "            readOnly: true",
];

const keyManager = (name: string, issuer: string, uri: string): string[] => [
  `            - issuer: ${issuer}`,
  `              name: ${name}`,
  "              jwks:",
  "                remote:",
  `                  uri: ${yamlString(uri)}`,
  "                  skipTlsVerify: false",
];

/**
 * The token goes in a Secret, never on the helm command line or in the values file,
 * where it would land in the shell history, a file and the Helm release record. The
 * Secret also records the gateway's full name: a long name's release is shortened, and
 * two gateways whose releases still meet must not overwrite each other's token.
 *
 * The gateway's settings go in a values file, not --set: the key manager list and the CA
 * wiring are lists, which --set writes badly. They are the AI gateway chart's own settings,
 * under the product chart's `aigw` dependency.
 */
export function helmCommands(opts: HelmOptions): HelmCommands {
  const tokenSecret = `${opts.release}-token`;
  const ns = shellQuote(opts.namespace);
  const gateway = shellQuote(opts.gateway);
  const valuesFile = `${opts.release}-values.yaml`;
  const controlPlaneHost = opts.cpUrl.replace(/^[a-z][a-z0-9+.-]*:\/\//i, "");
  const values = [
    `cat > ${valuesFile} << 'VALUES'`,
    "mode: gateway",
    "aigw:",
    "  gateway:",
    "    controller:",
    "      controlPlane:",
    `        host: ${yamlString(controlPlaneHost)}`,
    "        token:",
    `          secretName: ${tokenSecret}`,
    // Named for the release: the chart's defaults are release acp's, and it stops on them.
    "      tls:",
    "        secret:",
    `          name: ${opts.release}-gateway-listener-tls`,
    "      encryptionKeys:",
    `        secretName: ${opts.release}-gateway-encryption-key`,
    ...(opts.caSecret ? caWiring(opts.caSecret) : []),
    ...(opts.caSecret ? ["    gatewayRuntime:", "      deployment: *ca"] : []),
    "    config:",
    "      controller:",
    "        controlplane:",
    "          insecure_skip_verify: false",
    "      policy_configurations:",
    "        jwtauth_v1:",
    "          keymanagers:",
    ...keyManager("acp", "acp", opts.jwksUrl),
    ...(opts.thunderIssuer && opts.thunderJwksUrl
      ? keyManager("ThunderKeyManager", yamlString(opts.thunderIssuer), opts.thunderJwksUrl)
      : []),
    "        mcpauth_v1:",
    `          gatewayhost: ${yamlString(opts.host)}`,
    "VALUES",
  ].join("\n");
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
    values,
    install: `helm install ${opts.release} ${opts.chartRef} --version ${opts.version} -n ${ns} -f ${valuesFile}`,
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
  const project = `acp-gateway-${opts.name.toLowerCase().replace(/[^a-z0-9_-]/g, "-")}`;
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
 * A gateway's name as a Helm release name. The chart's longest object name is
 * <release>-aigw-gateway-runtime, which Kubernetes limits to 63 characters: a release of
 * at most 42. A name of up to 41 is kept; a longer one becomes its first 33 characters,
 * "-" and a fingerprint of the whole name, always 42. A kept name is never 42 long, so it
 * never matches another gateway's shortened one. Two long names can still, rarely, share a
 * fingerprint and so a release: helmCommands' token Secret records the full name and
 * refuses the other gateway.
 */
export function helmReleaseName(gatewayName: string): string {
  if (gatewayName.length <= 41) return gatewayName;
  return `${gatewayName.slice(0, 33)}-${fingerprint(gatewayName)}`;
}

/**
 * ACP's internal URL with a port, as the chart's gateway mode and the standalone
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

