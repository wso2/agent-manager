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

import { afterEach, describe, expect, it, vi } from "vitest";
import {
  activeTokens,
  composeBundle,
  dockerCommands,
  productChartRef,
  helmCommands,
  helmReleaseName,
  hostOf,
  isGatewayBaseUrl,
  reconfigureToken,
  withPort,
} from "./selfHostedSetup";

// productChartRef reads window.__RUNTIME_CONFIG__ (config.js) through the object
// setupTests creates, so each case sets its keys on that same object.
type RuntimeConfig = Record<string, string | undefined>;
const runtimeConfig = (window as unknown as { __RUNTIME_CONFIG__: RuntimeConfig })
  .__RUNTIME_CONFIG__;
afterEach(() => {
  delete runtimeConfig.acpChartRegistry;
  delete runtimeConfig.acpRegistry;
});

const HELM = {
  gateway: "edge",
  release: "edge",
  namespace: "gateways",
  cpUrl: "https://acp.example.com:9243",
  jwksUrl: "https://acp.example.com/auth/external/jwks.json",
  host: "gw.example.com",
  token: "tok-123",
  chartRef: "oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway",
  version: "2.0.0-m1",
};

describe("helmCommands", () => {
  it("creates the namespace, then puts the token in a Secret named after the release", () => {
    expect(helmCommands(HELM).secret).toBe(
      "kubectl create namespace 'gateways' --dry-run=client -o yaml | kubectl apply -f -\n" +
        "owner=\"$(kubectl get secret edge-token -n 'gateways' --ignore-not-found " +
        "-o go-template='{{if .data.gateway}}{{base64decode .data.gateway}}{{end}}')\"\n" +
        "if [ -n \"$owner\" ] && [ \"$owner\" != 'edge' ]; then\n" +
        "  echo \"Secret edge-token holds the token of gateway $owner: install this one under another release name\" >&2\n" +
        "else\n" +
        "  kubectl create secret generic edge-token -n 'gateways' --from-literal=token='tok-123' " +
        "--from-literal=gateway='edge' --dry-run=client -o yaml | kubectl apply -f -\n" +
        "fi",
    );
  });

  it("records the full gateway name, so two gateways sharing a release never share a token", () => {
    // Two names whose shortened releases collide: the Secret names the one it belongs to.
    const a = `${"a".repeat(33)}------yqfs`;
    const b = `${"a".repeat(33)}------1wja`;
    expect(helmReleaseName(a)).toBe(helmReleaseName(b));
    const release = helmReleaseName(b);
    const { secret } = helmCommands({ ...HELM, gateway: b, release });
    expect(secret).toContain(`[ "$owner" != '${b}' ]`);
    expect(secret).toContain(`--from-literal=gateway='${b}'`);
  });

  it("installs the product chart at the release's version with the values file, and no settings on the command line", () => {
    const { install } = helmCommands(HELM);
    expect(install).toBe(
      "helm install edge oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version 2.0.0-m1 " +
        "-n 'gateways' -f edge-values.yaml",
    );
    expect(install).not.toContain("tok-123");
  });

  it("writes the gateway's settings to a values file named after the release", () => {
    expect(helmCommands(HELM).values).toBe(
      [
        "cat > edge-values.yaml << 'VALUES'",
        "mode: gateway",
        "aigw:",
        "  gateway:",
        "    controller:",
        "      controlPlane:",
        '        host: "acp.example.com:9243"',
        "        token:",
        "          secretName: edge-token",
        "      tls:",
        "        secret:",
        "          name: edge-gateway-listener-tls",
        "      encryptionKeys:",
        "        secretName: edge-gateway-encryption-key",
        "    config:",
        "      controller:",
        "        controlplane:",
        "          insecure_skip_verify: false",
        "      policy_configurations:",
        "        jwtauth_v1:",
        "          keymanagers:",
        "            - issuer: acp",
        "              name: acp",
        "              jwks:",
        "                remote:",
        '                  uri: "https://acp.example.com/auth/external/jwks.json"',
        "                  skipTlsVerify: false",
        "        mcpauth_v1:",
        '          gatewayhost: "gw.example.com"',
        "VALUES",
      ].join("\n"),
    );
  });

  it("gives the control plane as host and port, whatever the scheme", () => {
    expect(helmCommands(HELM).values).toContain('host: "acp.example.com:9243"');
    expect(helmCommands({ ...HELM, cpUrl: "https://acp.example.com:443" }).values).toContain(
      'host: "acp.example.com:443"',
    );
  });

  it("adds ThunderID as a second key manager only when given", () => {
    expect(helmCommands(HELM).values).not.toContain("Thunder");
    const { values } = helmCommands({
      ...HELM,
      thunderIssuer: "https://thunder.example.com",
      thunderJwksUrl: "https://thunder.example.com/oauth2/jwks",
    });
    expect(values).toContain(
      [
        '            - issuer: "https://thunder.example.com"',
        "              name: ThunderKeyManager",
        "              jwks:",
        "                remote:",
        '                  uri: "https://thunder.example.com/oauth2/jwks"',
        "                  skipTlsVerify: false",
      ].join("\n"),
    );
    // Beside ACP's entry: a list replaces the chart's default, so ACP's stays.
    expect(values.indexOf("name: acp")).toBeLessThan(values.indexOf("ThunderKeyManager"));
  });

  it("adds the CA Secret to the controller and the runtime only when given", () => {
    expect(helmCommands(HELM).values).not.toContain("controlplane-ca");
    const { values } = helmCommands({ ...HELM, caSecret: "acp-ca" });
    expect(values).toContain(
      [
        "      deployment: &ca",
        "        extraEnv:",
        "          - name: SSL_CERT_DIR",
        "            value: /etc/ssl/certs:/etc/gateway/controlplane-ca",
        "        extraVolumes:",
        "          - name: controlplane-ca",
        "            secret:",
        '              secretName: "acp-ca"',
        "              items:",
        "                - key: ca.crt",
        "                  path: ca.crt",
        "        extraVolumeMounts:",
        "          - name: controlplane-ca",
        "            mountPath: /etc/gateway/controlplane-ca",
        "            readOnly: true",
        "    gatewayRuntime:",
        "      deployment: *ca",
      ].join("\n"),
    );
    // The controller defines the anchor before the runtime uses it.
    expect(values.indexOf("&ca")).toBeLessThan(values.indexOf("*ca"));
  });

  it("quotes values for YAML", () => {
    const { values } = helmCommands({ ...HELM, host: 'gw"x.example.com' });
    expect(values).toContain('gatewayhost: "gw\\"x.example.com"');
  });

  it("restarts the controller by its labels, whatever the chart names it", () => {
    expect(helmCommands(HELM).restart).toBe(
      "kubectl rollout restart deployment -n 'gateways' " +
        "-l app.kubernetes.io/instance=edge,app.kubernetes.io/component=controller",
    );
  });

  it("quotes values for the shell", () => {
    expect(helmCommands({ ...HELM, token: "a'b" }).secret).toContain(
      `--from-literal=token='a'"'"'b'`,
    );
  });
});

const DOCKER = {
  name: "edge",
  bundleUrl: "https://github.com/wso2/agent-manager/releases/download/amp/v2.0.0-m1/choreo-ai-gateway-2.0.0-m1.tar.gz",
  dist: "choreo-ai-gateway-2.0.0-m1",
  cpUrl: "https://acp.example.com:9243",
  jwksUrl: "https://acp.example.com/auth/external/jwks.json",
  host: "gw.example.com",
  token: "tok-123",
};

describe("dockerCommands", () => {
  it("downloads the release's Compose bundle into a folder of the gateway's own", () => {
    expect(dockerCommands(DOCKER).download).toBe(
      "mkdir -p 'edge' && cd 'edge'\n" +
        "curl -fsSL 'https://github.com/wso2/agent-manager/releases/download/amp/v2.0.0-m1/choreo-ai-gateway-2.0.0-m1.tar.gz' | tar -xz\n" +
        "cd choreo-ai-gateway-2.0.0-m1/gateway-standalone",
    );
  });

  it("gives each gateway a Compose project of its own", () => {
    expect(dockerCommands(DOCKER).configure).toContain("COMPOSE_PROJECT_NAME=acp-gateway-edge");
    expect(dockerCommands({ ...DOCKER, name: "Edge.West_1" }).configure).toContain(
      "COMPOSE_PROJECT_NAME=acp-gateway-edge-west_1",
    );
  });

  it("writes .env with the gateway's settings", () => {
    const { configure } = dockerCommands(DOCKER);
    expect(configure).toContain("cat > .env << 'ENVFILE'");
    expect(configure).toContain("GATEWAY_CONTROLPLANE_URL=https://acp.example.com:9243");
    expect(configure).toContain("GATEWAY_TOKEN=tok-123");
    expect(configure).toContain(
      "GATEWAY_AMP_JWKS_URL=https://acp.example.com/auth/external/jwks.json",
    );
    expect(configure).toContain("GATEWAY_HOST=gw.example.com");
    expect(configure).not.toContain("THUNDER");
  });

  it("adds ThunderID only when given", () => {
    const { configure } = dockerCommands({
      ...DOCKER,
      thunderIssuer: "https://thunder.example.com",
      thunderJwksUrl: "https://thunder.example.com/oauth2/jwks",
    });
    expect(configure).toContain("GATEWAY_THUNDER_ISSUER=https://thunder.example.com");
    expect(configure).toContain("GATEWAY_THUNDER_JWKS_URL=https://thunder.example.com/oauth2/jwks");
  });

  it("starts with docker compose, recreating the gateway so a new token takes effect", () => {
    expect(dockerCommands(DOCKER).start).toBe("docker compose up -d --force-recreate --wait");
  });
});

describe("productChartRef", () => {
  it("is the public product chart by default", () => {
    expect(productChartRef()).toBe("oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway");
  });

  it("follows a private chart registry", () => {
    runtimeConfig.acpChartRegistry = "registry.example.com/proj/helm-charts";
    expect(productChartRef()).toBe("oci://registry.example.com/proj/helm-charts/choreo-ai-gateway");
  });
});

describe("helmReleaseName", () => {
  // The chart's longest object name is <release>-aigw-gateway-runtime, which Kubernetes
  // limits to 63 characters: a release of at most 42.
  it("keeps a name of up to 41 characters", () => {
    expect(helmReleaseName("edge")).toBe("edge");
    expect(helmReleaseName("a".repeat(41))).toBe("a".repeat(41));
  });
  it("gives a longer name its first 33 characters and a fingerprint of the whole: 42 in all", () => {
    const name = `${"a".repeat(40)}-bcd`;
    const release = helmReleaseName(name);
    expect(release).toMatch(/^a{33}-[0-9a-f]{8}$/);
    expect(helmReleaseName(name)).toBe(release);
  });
  it("gives names that share their first 42 characters different releases", () => {
    expect(helmReleaseName(`${"a".repeat(42)}b`)).not.toBe(helmReleaseName(`${"a".repeat(42)}c`));
  });
  it("never maps a name onto another gateway's shortened release", () => {
    // A 42-character name spelled like a shortened one is shortened too.
    const shortened = helmReleaseName("a".repeat(54));
    expect(shortened).toHaveLength(42);
    expect(helmReleaseName(shortened)).not.toBe(shortened);
  });
});

describe("withPort", () => {
  it("adds 443 to an https URL without a port", () => {
    expect(withPort("https://acp-internal.example.com/")).toBe("https://acp-internal.example.com:443");
  });
  it("keeps an explicit 443", () => {
    expect(withPort("https://acp-internal.example.com:443")).toBe("https://acp-internal.example.com:443");
  });
  it("keeps a port", () => {
    expect(withPort("https://acp.example.com:9243")).toBe("https://acp.example.com:9243");
  });
});

describe("composeBundle", () => {
  it.each(["2.0.0-m1", "v2.0.0-m1"])("is the release's bundle for version %s", (version) => {
    expect(composeBundle(version)).toEqual({
      url: "https://github.com/wso2/agent-manager/releases/download/amp/v2.0.0-m1/choreo-ai-gateway-2.0.0-m1.tar.gz",
      dir: "choreo-ai-gateway-2.0.0-m1",
    });
  });

  it.each(["", "dev"])("is a placeholder for a dev build (%s)", (version) => {
    expect(composeBundle(version).url).toBe("<release-bundle-url>");
  });
});

describe("hostOf", () => {
  it("takes the host of a URL", () => {
    expect(hostOf("https://gw.example.com:8443/")).toBe("gw.example.com");
  });
  it("is empty for anything else", () => {
    expect(hostOf("not a url")).toBe("");
  });
});

describe("reconfigureToken", () => {
  it("revokes every active token before creating the new one", async () => {
    const calls: string[] = [];
    const list = vi.fn(async () => ["a", "b"]);
    const revoke = vi.fn(async (id: string) => {
      calls.push(`revoke:${id}`);
    });
    const create = vi.fn(async () => {
      calls.push("create");
      return "new-token";
    });

    await expect(reconfigureToken(list, revoke, create)).resolves.toBe("new-token");
    expect(calls).toEqual(["revoke:a", "revoke:b", "create"]);
  });

  it("neither revokes nor creates when listing the tokens fails", async () => {
    const revoke = vi.fn(async () => undefined);
    const create = vi.fn(async () => "new-token");
    await expect(
      reconfigureToken(
        async () => {
          throw new Error("list failed");
        },
        revoke,
        create,
      ),
    ).rejects.toThrow("list failed");
    expect(revoke).not.toHaveBeenCalled();
    expect(create).not.toHaveBeenCalled();
  });

  it("does not create a token when a revoke fails", async () => {
    const create = vi.fn(async () => "new-token");
    await expect(
      reconfigureToken(
        async () => ["a"],
        async () => {
          throw new Error("boom");
        },
        create,
      ),
    ).rejects.toThrow("boom");
    expect(create).not.toHaveBeenCalled();
  });
});

describe("isGatewayBaseUrl", () => {
  it.each([
    "https://gateway.example.com",
    "https://gateway.example.com/",
    " http://gw.example.com:8443 ",
    "https://10.0.0.5",
  ])("accepts %s", (value) => {
    expect(isGatewayBaseUrl(value)).toBe(true);
  });

  it.each([
    "http://:80",
    "ftp://gw.example.com",
    "gw.example.com",
    "https://",
    "https://user:pw@gw.example.com",
    "https://user@gw.example.com",
    "https://gw.example.com/base",
    "https://gw.example.com//",
    "https://gw.example.com?a=1",
    "https://gw.example.com?",
    "https://gw.example.com/?",
    "https://gw.example.com#top",
    "https://gw.example.com#",
    "",
  ])("rejects %s", (value) => {
    expect(isGatewayBaseUrl(value)).toBe(false);
  });
});

describe("activeTokens", () => {
  it("keeps only active tokens", () => {
    const active = { id: "a", prefix: "a", status: "active" as const, createdAt: "" };
    const revoked = { id: "r", prefix: "r", status: "revoked" as const, createdAt: "" };
    expect(activeTokens([active, revoked])).toEqual([active]);
  });
});
