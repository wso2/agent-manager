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
  buildCreateLLMProviderRequest,
  buildLLMProviderGatewayConfig,
  mapLLMProviderTemplatesToCards,
  toProviderId,
} from "./llmProviderPayload";
import { addLLMProviderSchema, editLLMProviderSchema } from "./schema";
import type { AddLLMProviderFormValues, TemplateCard } from "./AddLLMProviderForm";
import type { LLMProviderTemplateResponse } from "@agent-management-platform/types";

const baseValues: AddLLMProviderFormValues = {
  templateId: "openai",
  displayName: " Prod OpenAI ",
  description: "",
  context: "",
  upstreamUrl: " https://api.openai.com/v1 ",
  apiKey: "",
  resilienceTimeout: "",
  resilienceIdleTimeout: "",
  gatewayIds: [],
};

const bearerTemplate: TemplateCard = {
  id: "openai",
  handle: "openai-handle",
  name: "OpenAI",
  authType: "api-key",
  authHeader: "X-Key",
  authValuePrefix: "Bearer ",
};

describe("toProviderId", () => {
  it.each([
    ["My Provider", "my-provider"],
    ["  --Weird__Name!!  ", "weird-name"],
    ["!!!", ""],
  ])("%j -> %j", (input, expected) => {
    expect(toProviderId(input)).toBe(expected);
  });
});

describe("mapLLMProviderTemplatesToCards", () => {
  it("maps template metadata onto cards", () => {
    const cards = mapLLMProviderTemplatesToCards([
      {
        id: "openai",
        name: "OpenAI",
        description: "desc",
        metadata: {
          logoUrl: "logo.png",
          endpointUrl: "https://api",
          auth: { type: "api-key", header: "Authorization", valuePrefix: "Bearer " },
        },
      } as unknown as LLMProviderTemplateResponse,
      { id: "bare", name: "Bare" } as unknown as LLMProviderTemplateResponse,
    ]);
    expect(cards).toEqual([
      {
        id: "openai",
        handle: "openai",
        name: "OpenAI",
        description: "desc",
        image: "logo.png",
        hasTemplateUrl: true,
        endpointUrl: "https://api",
        hasTemplateAuthType: true,
        hasTemplateAuthHeader: true,
        authType: "api-key",
        authHeader: "Authorization",
        authValuePrefix: "Bearer ",
      },
      expect.objectContaining({
        id: "bare",
        hasTemplateUrl: false,
        hasTemplateAuthType: false,
        hasTemplateAuthHeader: false,
        image: undefined,
      }),
    ]);
  });

  it("returns an empty list when there are no templates", () => {
    expect(mapLLMProviderTemplatesToCards(undefined)).toEqual([]);
  });
});

describe("buildCreateLLMProviderRequest · API version", () => {
  it("sends the upstream's API version when the form has one", () => {
    const req = buildCreateLLMProviderRequest({ ...baseValues, apiVersion: " 2024-10-21 " }, []);
    expect(req.upstream.main?.apiVersion).toBe("2024-10-21");
    const without = buildCreateLLMProviderRequest(baseValues, []);
    expect(without.upstream.main).not.toHaveProperty("apiVersion");
  });
});

describe("buildCreateLLMProviderRequest", () => {
  it("builds the core provider: name, template and connection", () => {
    expect(buildCreateLLMProviderRequest(baseValues, [bearerTemplate])).toEqual({
      id: "prod-openai",
      name: "Prod OpenAI",
      template: "openai-handle",
      upstream: { main: { url: "https://api.openai.com/v1", auth: undefined } },
      description: undefined,
    });
  });

  it("prefixes the API key and leaves every gateway setting out", () => {
    const req = buildCreateLLMProviderRequest(
      { ...baseValues, apiKey: " sk-1 ", context: " /prod ", description: " main ", gatewayIds: ["gw-1"] },
      [bearerTemplate],
    );
    expect(req.upstream.main?.auth).toEqual({ type: "api-key", header: "X-Key", value: "Bearer sk-1" });
    expect(req.description).toBe("main");
    for (const key of ["context", "gateways", "security", "policies", "resilience", "accessControl"]) {
      expect(req, key).not.toHaveProperty(key);
    }
  });

  it("falls back to defaults when the template is unknown or the name is unusable", () => {
    const req = buildCreateLLMProviderRequest({ ...baseValues, displayName: "!!!", apiKey: "raw" }, []);
    expect(req.id).toBe("llm-provider");
    expect(req.name).toBe("!!!");
    expect(req.template).toBe("openai");
    expect(req.upstream.main?.auth).toEqual({ type: "api-key", header: "Authorization", value: "raw" });
  });

  it("uses the template name when it has no handle", () => {
    const req = buildCreateLLMProviderRequest(baseValues, [{ ...bearerTemplate, handle: "" }]);
    expect(req.template).toBe("OpenAI");
  });
});

describe("buildLLMProviderGatewayConfig", () => {
  it("is undefined when no gateway was chosen, so the provider stays undeployed", () => {
    expect(buildLLMProviderGatewayConfig(baseValues, [])).toBeUndefined();
  });

  it("saves a Models-only provider's config with no route, security, guardrails or placement", () => {
    const config = buildLLMProviderGatewayConfig(
      { ...baseValues, exposure: "none", apiKey: "sk-1", context: "/x", gatewayIds: ["gw-1"] },
      [{ name: "pii", version: "v1" }] as never,
    );
    expect(config).toEqual({ exposure: "none", resilience: undefined });
  });

  it("names a route exposure when the form chose one", () => {
    const config = buildLLMProviderGatewayConfig(
      { ...baseValues, exposure: "route", gatewayIds: ["gw-1"] },
      [],
    );
    expect(config).toMatchObject({ exposure: "route", gateways: ["gw-1"] });
  });

  it("carries the whole config the user chose: placement, context, timeouts, guardrails, access", () => {
    const config = buildLLMProviderGatewayConfig(
      { ...baseValues, apiKey: "sk-1", context: " /prod ", resilienceTimeout: "5s", gatewayIds: ["gw-1"] },
      [
        { name: "pii", version: "v1", settings: { mask: true } },
        { name: "len", version: "v2" },
      ] as never,
    );
    expect(config).toEqual({
      context: "/prod",
      resilience: { timeout: "5s", idleTimeout: undefined },
      security: { enabled: true, apiKey: { enabled: true, in: "header" } },
      policies: [
        { name: "pii", version: "v1", paths: [{ path: "/*", methods: ["*"], params: { mask: true } }] },
        { name: "len", version: "v2", paths: [{ path: "/*", methods: ["*"], params: {} }] },
      ],
      // The server's default for an unset config is deny_all; the form's choice is allow_all.
      accessControl: { exceptions: [], mode: "allow_all" },
      gateways: ["gw-1"],
    });
  });
});

describe("addLLMProviderSchema", () => {
  const valid = { ...baseValues, displayName: "Prod", upstreamUrl: "https://x.io" };
  const firstError = (values: Partial<AddLLMProviderFormValues>) => {
    const res = addLLMProviderSchema.safeParse({ ...valid, ...values });
    return res.success ? undefined : res.error.issues[0].message;
  };

  it("accepts a valid form", () => {
    expect(firstError({})).toBeUndefined();
    expect(firstError({ context: "/a/b", resilienceTimeout: "500ms", resilienceIdleTimeout: "1.5h" })).toBeUndefined();
  });

  it.each([
    [{ templateId: " " }, "Select a provider template"],
    [{ displayName: "" }, "Display name is required"],
    [{ displayName: "x".repeat(121) }, "Display name must be at most 120 characters"],
    [{ description: "x".repeat(513) }, "Description cannot exceed 512 characters"],
    [{ context: "/" }, expect.stringContaining("root path (/) is invalid")],
    [{ context: "no-slash" }, expect.stringContaining("Context must start with /")],
    [{ context: "/OpenAI/v1" }, "Can't be /openai/v1: the default model endpoint uses it."],
    [{ apiVersion: "x".repeat(65) }, "API version must be at most 64 characters"],
    [{ upstreamUrl: "not a url" }, "Enter a valid URL"],
    [{ resilienceTimeout: "5" }, "Enter a duration like 5s, 500ms, or 1m"],
    [{ resilienceIdleTimeout: "soon" }, "Enter a duration like 5s, 500ms, or 1m"],
  ])("rejects %j", (values, message) => {
    expect(firstError(values as Partial<AddLLMProviderFormValues>)).toEqual(message);
  });
});

describe("editLLMProviderSchema", () => {
  it.each([
    [{ name: "ok" }, true],
    [{ name: "" }, false],
    [{ name: "a" }, false],
    [{ name: "ok", description: "x".repeat(513) }, false],
  ])("%j valid=%s", (values, ok) => {
    expect(editLLMProviderSchema.safeParse(values).success).toBe(ok);
  });
});
