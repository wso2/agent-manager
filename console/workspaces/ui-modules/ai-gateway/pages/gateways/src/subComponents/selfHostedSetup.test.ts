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
  delete runtimeConfig.ampChartRegistry;
  delete runtimeConfig.ampRegistry;
});

const HELM = {
  gateway: "edge",
  release: "edge",
  namespace: "gateways",
  cpUrl: "https://amp.example.com:9243",
  jwksUrl: "https://amp.example.com/auth/external/jwks.json",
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
    const a = `${"a".repeat(44)}e55mxqgvg2hoy23r`;
    const b = `${"a".repeat(44)}eepv6t9i7w5tbvhe`;
    expect(helmReleaseName(a)).toBe(helmReleaseName(b));
    const release = helmReleaseName(b);
    const { secret } = helmCommands({ ...HELM, gateway: b, release });
    expect(secret).toContain(`[ "$owner" != '${b}' ]`);
    expect(secret).toContain(`--from-literal=gateway='${b}'`);
  });

  it("installs the product chart in gateway mode at the release's version with the gateway's settings", () => {
    const { install } = helmCommands(HELM);
    expect(install).toContain(
      "helm install edge oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version 2.0.0-m1 -n 'gateways'",
    );
    expect(install).toContain("--set mode=gateway");
    expect(install).toContain("--set gateway.controlPlane.url='https://amp.example.com:9243'");
    expect(install).toContain("--set gateway.controlPlane.token.existingSecret=edge-token");
    expect(install).toContain(
      "--set gateway.amp.jwksUrl='https://amp.example.com/auth/external/jwks.json'",
    );
    expect(install).toContain("--set gateway.listener.host='gw.example.com'");
    expect(install).not.toContain("thunder");
    expect(install).not.toContain("tok-123");
  });

  it("adds ThunderID only when given", () => {
    const { install } = helmCommands({
      ...HELM,
      thunderIssuer: "https://thunder.example.com",
      thunderJwksUrl: "https://thunder.example.com/oauth2/jwks",
    });
    expect(install).toContain("--set gateway.thunder.issuer='https://thunder.example.com'");
    expect(install).toContain("--set gateway.thunder.jwksUrl='https://thunder.example.com/oauth2/jwks'");
  });

  it("adds the CA Secret only when given", () => {
    expect(helmCommands(HELM).install).not.toContain("caSecret");
    expect(helmCommands({ ...HELM, caSecret: "amp-ca" }).install).toContain(
      "--set gateway.controlPlane.caSecret='amp-ca'",
    );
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
  cpUrl: "https://amp.example.com:9243",
  jwksUrl: "https://amp.example.com/auth/external/jwks.json",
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
    expect(dockerCommands(DOCKER).configure).toContain("COMPOSE_PROJECT_NAME=amp-gateway-edge");
    expect(dockerCommands({ ...DOCKER, name: "Edge.West_1" }).configure).toContain(
      "COMPOSE_PROJECT_NAME=amp-gateway-edge-west_1",
    );
  });

  it("writes .env with the gateway's settings", () => {
    const { configure } = dockerCommands(DOCKER);
    expect(configure).toContain("cat > .env << 'ENVFILE'");
    expect(configure).toContain("GATEWAY_CONTROLPLANE_URL=https://amp.example.com:9243");
    expect(configure).toContain("GATEWAY_TOKEN=tok-123");
    expect(configure).toContain(
      "GATEWAY_AMP_JWKS_URL=https://amp.example.com/auth/external/jwks.json",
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
    runtimeConfig.ampChartRegistry = "registry.example.com/proj/helm-charts";
    expect(productChartRef()).toBe("oci://registry.example.com/proj/helm-charts/choreo-ai-gateway");
  });
});

describe("helmReleaseName", () => {
  it("keeps a name of up to 44 characters", () => {
    expect(helmReleaseName("edge")).toBe("edge");
    expect(helmReleaseName("a".repeat(44))).toBe("a".repeat(44));
  });
  it("gives a longer name its first 44 characters and a fingerprint of the whole: 53 in all", () => {
    const name = `${"a".repeat(52)}-bcd`;
    const release = helmReleaseName(name);
    expect(release).toMatch(/^a{44}-[0-9a-f]{8}$/);
    expect(helmReleaseName(name)).toBe(release);
  });
  it("gives names that share their first 53 characters different releases", () => {
    expect(helmReleaseName(`${"a".repeat(53)}b`)).not.toBe(helmReleaseName(`${"a".repeat(53)}c`));
  });
  it("never maps a name onto another gateway's shortened release", () => {
    // A 53-character name spelled like a shortened one is shortened too.
    const shortened = helmReleaseName("a".repeat(54));
    expect(shortened).toHaveLength(53);
    expect(helmReleaseName(shortened)).not.toBe(shortened);
  });
});

describe("withPort", () => {
  it("adds 443 to an https URL without a port", () => {
    expect(withPort("https://amp-internal.example.com/")).toBe("https://amp-internal.example.com:443");
  });
  it("keeps an explicit 443", () => {
    expect(withPort("https://amp-internal.example.com:443")).toBe("https://amp-internal.example.com:443");
  });
  it("keeps a port", () => {
    expect(withPort("https://amp.example.com:9243")).toBe("https://amp.example.com:9243");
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
