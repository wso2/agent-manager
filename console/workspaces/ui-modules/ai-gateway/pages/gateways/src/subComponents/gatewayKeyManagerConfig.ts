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

export interface KeyManagerInputs {
  name: string;
  issuer: string;
  jwksUri: string;
  skipTlsVerify: boolean;
}

// Characters a TOML basic string can't hold as they are: the backslash, the quote and the
// control characters other than tab.
// eslint-disable-next-line no-control-regex
const TOML_ESCAPED = /[\\"\u0000-\u0008\u000a-\u001f\u007f]/g;
const TOML_SHORT_ESCAPES: Record<string, string> = {
  "\\": "\\\\",
  '"': '\\"',
  "\b": "\\b",
  "\n": "\\n",
  "\f": "\\f",
  "\r": "\\r",
};

/** TOML basic string, escaped so an entered value cannot break the document. */
function tomlString(value: string): string {
  const escaped = value.replace(
    TOML_ESCAPED,
    (c) => TOML_SHORT_ESCAPES[c] ?? `\\u${c.charCodeAt(0).toString(16).padStart(4, "0")}`,
  );
  return `"${escaped}"`;
}

/**
 * The key manager entry a self-hosted gateway needs in its config.toml to accept tokens
 * from an identity provider. The gateway reads it at start, so the gateway is restarted
 * after adding or removing it.
 */
export function buildKeyManagerConfig(i: KeyManagerInputs): string {
  return [
    "[[policy_configurations.jwtauth_v1.keymanagers]]",
    `name = ${tomlString(i.name || "<identity-provider-name>")}`,
    `issuer = ${tomlString(i.issuer || "<issuer>")}`,
    "[policy_configurations.jwtauth_v1.keymanagers.jwks.remote]",
    `uri = ${tomlString(i.jwksUri || "<jwks-uri>")}`,
    `skipTlsVerify = ${i.skipTlsVerify ? "true" : "false"}`,
  ].join("\n");
}

/** The Helm values file the setup steps' release takes the entry from. */
export const KEY_MANAGER_VALUES_FILE = "identity-providers.yaml";

/**
 * The same entry as Helm values for the product chart's gateway, which is its `aigw`
 * dependency. A values list replaces the chart's, so ACP's own entry comes first. A JSON
 * string is a valid YAML double-quoted scalar.
 */
export function buildKeyManagerValues(i: KeyManagerInputs, acpJwksUri: string): string {
  return [
    "aigw:",
    "  gateway:",
    "    config:",
    "      policy_configurations:",
    "        jwtauth_v1:",
    "          keymanagers:",
    "            - issuer: acp",
    "              name: acp",
    "              jwks:",
    "                remote:",
    `                  uri: ${JSON.stringify(acpJwksUri)}`,
    "                  skipTlsVerify: false",
    `            - name: ${JSON.stringify(i.name || "<identity-provider-name>")}`,
    `              issuer: ${JSON.stringify(i.issuer || "<issuer>")}`,
    "              jwks:",
    "                remote:",
    `                  uri: ${JSON.stringify(i.jwksUri || "<jwks-uri>")}`,
    `                  skipTlsVerify: ${i.skipTlsVerify ? "true" : "false"}`,
  ].join("\n");
}

/** Applies the values file to the release the setup steps installed; the pods roll on it. */
export function helmUpgradeCommand(opts: {
  release: string;
  chartRef: string;
  version: string;
  namespace: string;
}): string {
  return [
    `helm upgrade ${opts.release} ${opts.chartRef} --version ${opts.version} -n ${opts.namespace} \\`,
    `  --reuse-values -f ${KEY_MANAGER_VALUES_FILE}`,
  ].join("\n");
}
