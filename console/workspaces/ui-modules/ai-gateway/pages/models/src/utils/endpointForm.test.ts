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
  DEFAULT_OPENAI_TRANSFORMERS,
  defaultTransformers,
  emptyEndpointForm,
  endpointSpecFromForm,
  gatewayOrigin,
  isDefaultTransformerSet,
  validateEndpointForm,
} from "./endpointForm";
import { buildCallSnippet } from "./callSnippet";
import { checkKeyName, keysNotNeeded } from "./apiKeys";

const valid = () => ({
  ...emptyEndpointForm(),
  displayName: "Partners",
  identifier: "partners",
  context: "/partners/v1",
});

describe("validateEndpointForm", () => {
  it("accepts a complete form", () => {
    expect(validateEndpointForm(valid())).toEqual({});
  });
  it("refuses the reserved name and context and long paths", () => {
    expect(validateEndpointForm({ ...valid(), identifier: "openai" }).identifier).toBeDefined();
    expect(validateEndpointForm({ ...valid(), context: "/openai/v1" }).context).toBeDefined();
    expect(validateEndpointForm({ ...valid(), context: `/${"a".repeat(200)}` }).context).toBeDefined();
    expect(validateEndpointForm({ ...valid(), context: "partners/" }).context).toBeDefined();
  });
});

describe("transformers", () => {
  it("starts an OpenAI endpoint with the five defaults and others with none", () => {
    expect(defaultTransformers("openai")).toHaveLength(5);
    expect(defaultTransformers("anthropic")).toEqual([]);
    expect(isDefaultTransformerSet("openai", [...DEFAULT_OPENAI_TRANSFORMERS].reverse())).toBe(true);
    expect(isDefaultTransformerSet("openai", DEFAULT_OPENAI_TRANSFORMERS.slice(1))).toBe(false);
  });
  it("sends security and leaves gateways out unless given", () => {
    const spec = endpointSpecFromForm({ ...valid(), securityEnabled: false });
    expect(spec.security).toEqual({ enabled: false });
    expect(spec).not.toHaveProperty("gateways");
  });
  it("reads the gateway host from a base URL", () => {
    expect(gatewayOrigin("http://gw:19080/openai/v1", "/openai/v1")).toBe("http://gw:19080");
  });
});

describe("buildCallSnippet", () => {
  it("calls chat completions with a bearer key", () => {
    const s = buildCallSnippet({ baseUrl: "http://gw/openai/v1/", format: "openai", modelName: "m", requiresKey: true });
    expect(s).toContain("curl http://gw/openai/v1/chat/completions");
    expect(s).toContain("Authorization: Bearer $MODEL_API_KEY");
    expect(s).toContain('"model":"m"');
  });
  it("sends no key when the endpoint checks none, and uses the format's path", () => {
    const s = buildCallSnippet({ baseUrl: "http://gw/a", format: "anthropic", modelName: "m", requiresKey: false });
    expect(s).toContain("http://gw/a/v1/messages");
    expect(s).not.toContain("Authorization");
  });
});

describe("API key helpers", () => {
  const keys = [
    { name: "billing", maskedApiKey: "x", status: "active", createdAt: "" },
    {
      name: "agent-a-c-default",
      maskedApiKey: "x",
      status: "active",
      createdAt: "",
      managedBy: { agentName: "a", configurationName: "c" },
    },
  ];
  it("checks names", () => {
    expect(checkKeyName("", keys).error).toBeDefined();
    expect(checkKeyName("Bad Name", keys).error).toBeDefined();
    expect(checkKeyName("agent-a-c-default", keys).error).toMatch(/agent/);
    expect(checkKeyName("billing", keys)).toEqual({ replaces: "billing" });
    expect(checkKeyName("new-key", keys)).toEqual({});
  });
  it("knows when no endpoint checks keys", () => {
    const off = { spec: { security: { enabled: false } } };
    const on = { spec: { security: { enabled: true } } };
    const byName = new Map([["a", off], ["b", on]]) as never;
    expect(keysNotNeeded(["a"], byName)).toBe(true);
    expect(keysNotNeeded(["a", "b"], byName)).toBe(false);
    expect(keysNotNeeded(["missing"], byName)).toBe(false);
  });
});
