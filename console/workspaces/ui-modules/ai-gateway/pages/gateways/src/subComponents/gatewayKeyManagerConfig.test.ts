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

import { describe, expect, it } from "vitest";
import {
  buildKeyManagerConfig,
  buildKeyManagerValues,
  helmUpgradeCommand,
} from "./gatewayKeyManagerConfig";

describe("buildKeyManagerConfig", () => {
  it("renders the gateway key manager entry", () => {
    expect(
      buildKeyManagerConfig({
        name: "corp",
        issuer: "https://idp.example.com",
        jwksUri: "https://idp.example.com/oauth2/jwks",
        skipTlsVerify: true,
      }),
    ).toBe(
      [
        "[[policy_configurations.jwtauth_v1.keymanagers]]",
        'name = "corp"',
        'issuer = "https://idp.example.com"',
        "[policy_configurations.jwtauth_v1.keymanagers.jwks.remote]",
        'uri = "https://idp.example.com/oauth2/jwks"',
        "skipTlsVerify = true",
      ].join("\n"),
    );
  });

  it("escapes quotes and backslashes so a value cannot break the TOML", () => {
    const out = buildKeyManagerConfig({
      name: 'a"b\\c',
      issuer: "i",
      jwksUri: "j",
      skipTlsVerify: false,
    });
    expect(out).toContain('name = "a\\"b\\\\c"');
    expect(out).toContain("skipTlsVerify = false");
  });

  it("escapes control characters in every string, keeping their values", () => {
    const out = buildKeyManagerConfig({
      name: "a\tb",
      issuer: "https://idp.example.com/\nrealm",
      jwksUri: "https://idp.example.com/\r\u0001jwks",
      skipTlsVerify: false,
    });
    expect(out).toContain('name = "a\tb"');
    expect(out).toContain('issuer = "https://idp.example.com/\\nrealm"');
    expect(out).toContain('uri = "https://idp.example.com/\\r\\u0001jwks"');
    // Each value stays on its own line.
    expect(out.split("\n")).toHaveLength(6);
  });

  it("shows placeholders for fields not filled in yet", () => {
    const out = buildKeyManagerConfig({ name: "", issuer: "", jwksUri: "", skipTlsVerify: false });
    expect(out).toContain('name = "<identity-provider-name>"');
    expect(out).toContain('uri = "<jwks-uri>"');
  });
});

describe("buildKeyManagerValues", () => {
  const acpJwksUri = "https://acp.example.com/auth/external/jwks.json";

  it("sets ACP's entry first, then the provider's, under the product chart's gateway", () => {
    expect(
      buildKeyManagerValues(
        {
          name: "corp",
          issuer: "https://idp.example.com",
          jwksUri: "https://idp.example.com/oauth2/jwks",
          skipTlsVerify: true,
        },
        acpJwksUri,
      ),
    ).toBe(
      [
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
        '                  uri: "https://acp.example.com/auth/external/jwks.json"',
        "                  skipTlsVerify: false",
        '            - name: "corp"',
        '              issuer: "https://idp.example.com"',
        "              jwks:",
        "                remote:",
        '                  uri: "https://idp.example.com/oauth2/jwks"',
        "                  skipTlsVerify: true",
      ].join("\n"),
    );
  });

  it("quotes every string, escaping what would break the YAML", () => {
    const out = buildKeyManagerValues(
      {
        name: 'a"b',
        issuer: "https://idp.example.com/\nrealm",
        jwksUri: "",
        skipTlsVerify: false,
      },
      acpJwksUri,
    );
    expect(out).toContain('            - name: "a\\"b"');
    expect(out).toContain('              issuer: "https://idp.example.com/\\nrealm"');
    expect(out).toContain('                  uri: "<jwks-uri>"');
    expect(out).toContain("                  skipTlsVerify: false");
    expect(out.split("\n")).toHaveLength(18);
  });
});

describe("helmUpgradeCommand", () => {
  it("reuses the release's values and adds the identity providers file", () => {
    expect(
      helmUpgradeCommand({ release: "edge", chartRef: "oci://r/c", version: "2.1.0", namespace: "gw" }),
    ).toBe("helm upgrade edge oci://r/c --version 2.1.0 -n gw \\\n  --reuse-values -f identity-providers.yaml");
  });
});
