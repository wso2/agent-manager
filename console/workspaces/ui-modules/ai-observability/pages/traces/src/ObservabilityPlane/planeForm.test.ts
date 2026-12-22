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

import { describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  // config.js sets the runtime config in the app; the module reads it when it loads.
  const w = window as unknown as { __RUNTIME_CONFIG__?: Record<string, unknown> };
  w.__RUNTIME_CONFIG__ ??= {};
});

import {
  composeBundle,
  coreLines,
  gatewayFromOtlp,
  planeCommands,
  planeSchema,
} from "./planeForm";

describe("composeBundle", () => {
  // Releases are tagged <dist>/v<version>, and the bundle is <dist>-<version>.tar.gz.
  it.each([
    ["2.0.0", "2.0.0"],
    ["v2.0.0", "2.0.0"],
    ["2.0.0-alpha", "2.0.0-alpha"],
    ["2.0.0-rc2", "2.0.0-rc2"],
    ["2.1.0-m3", "2.1.0-m3"],
  ])("names version %s's release by its tag", (version, bare) => {
    expect(composeBundle(version, "choreo-ai-gateway")).toEqual({
      url: `https://github.com/wso2/agent-manager/releases/download/choreo-ai-gateway/v${bare}/choreo-ai-gateway-${bare}.tar.gz`,
      dir: `choreo-ai-gateway-${bare}`,
    });
  });

  it("has no bundle for a dev build, or with no version or product", () => {
    expect(composeBundle("dev", "choreo-ai-gateway")).toBeNull();
    expect(composeBundle("0.0.0-dev", "choreo-ai-gateway")).toBeNull();
    expect(composeBundle("", "choreo-ai-gateway")).toBeNull();
    expect(composeBundle("2.0.0", "")).toBeNull();
  });
});

describe("gatewayFromOtlp", () => {
  it("is the agents' scheme and host on the collector's gRPC port", () => {
    expect(gatewayFromOtlp("https://otel.example.com")).toBe("https://otel.example.com:4319");
    expect(gatewayFromOtlp("http://localhost:4318/")).toBe("http://localhost:4319");
    expect(gatewayFromOtlp(" http://10.0.0.5:4318 ")).toBe("http://10.0.0.5:4319");
    expect(gatewayFromOtlp("http://[::1]:4318")).toBe("http://[::1]:4319");
  });

  it("is empty until the agents' address is an http(s) URL", () => {
    expect(gatewayFromOtlp("")).toBe("");
    expect(gatewayFromOtlp("otel.example")).toBe("");
    expect(gatewayFromOtlp("ftp://otel.example.com")).toBe("");
  });
});

describe("planeSchema", () => {
  it("requires the gateways' address", () => {
    const base = { name: "p", otlpEndpoint: "https://o", controllerUrl: "https://q" };
    expect(planeSchema.safeParse({ ...base, gatewayOtlpEndpoint: "" }).success).toBe(false);
    expect(planeSchema.safeParse({ ...base, gatewayOtlpEndpoint: "https://o:4319" }).success).toBe(true);
  });
});

describe("coreLines", () => {
  const channel = "/api/internal/v1/ws/observability/connect";
  const keys = "/auth/external/jwks.json";

  it("is core_host alone when one host name serves ACP over HTTPS and its internal port", () => {
    expect(
      coreLines("https://acp.example.com", "https://acp.example.com:9243", "https://acp.example.com"),
    ).toEqual(["  core_host: acp.example.com"]);
  });

  it("names each address when ACP's internal host name is another one", () => {
    expect(
      coreLines(
        "https://acp.example.com",
        "https://acp-internal.example.com:9243",
        "https://acp.example.com",
      ),
    ).toEqual([
      `  channel_url: wss://acp-internal.example.com:9243${channel}`,
      `  keys_url: https://acp.example.com${keys}`,
      "  allowed_origins: https://acp.example.com",
    ]);
  });

  it("names this machine as containers reach it, and leaves its self-signed certificate unchecked", () => {
    expect(
      coreLines("http://localhost:9000", "https://localhost:9243", "http://localhost:9000"),
    ).toEqual([
      `  channel_url: wss://host.docker.internal:9243${channel}`,
      `  keys_url: http://host.docker.internal:9000${keys}`,
      "  allowed_origins: http://localhost:9000",
      "  core_insecure_skip_verify: true",
    ]);
  });

  it("takes ACP's host name for an internal address left on this machine", () => {
    expect(
      coreLines("https://acp.example.com", "https://localhost:9243", "https://acp.example.com"),
    ).toEqual(["  core_host: acp.example.com"]);
    expect(
      coreLines(
        "https://acp.example.com:8443",
        "https://localhost:9243",
        "https://acp.example.com:8443",
      ),
    ).toEqual([
      `  channel_url: wss://acp.example.com:9243${channel}`,
      `  keys_url: https://acp.example.com:8443${keys}`,
      "  allowed_origins: https://acp.example.com:8443",
    ]);
  });

  it("falls back to core_host when ACP's internal address isn't known", () => {
    expect(coreLines("https://acp.example.com:8443", "", "https://acp.example.com:8443")).toEqual([
      "  core_host: acp.example.com",
    ]);
  });
});

describe("planeCommands", () => {
  it("fills the ClickHouse line once its URL is typed", () => {
    expect(planeCommands().yaml).toContain("  url: <your ClickHouse's https URL>");
    expect(planeCommands(" https://clickhouse.example.com:8443 ").yaml).toContain(
      "  url: https://clickhouse.example.com:8443\n",
    );
  });
});
