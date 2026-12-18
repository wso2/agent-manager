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
  prerequisiteAction,
  isForceableEdit,
  NAME_TAKEN_CODES,
  plural,
  refusalFromError,
  refusalTitle,
} from "./refusals";

const binding = {
  agentName: "support-agent",
  projectName: "care",
  configurationName: "llm",
  model: "router",
  endpoint: "openai",
};

describe("refusalFromError", () => {
  it("reads bound agents", () => {
    const r = refusalFromError({
      code: "MODEL_IN_USE",
      message: "in use",
      additionalData: { affectedBindings: [binding] },
    });
    expect(r).toEqual({
      kind: "bindings",
      code: "MODEL_IN_USE",
      message: "in use",
      bindings: [binding],
    });
    expect(isForceableEdit(r)).toBe(true);
  });
  it("reads the Models an endpoint change concerns", () => {
    const r = refusalFromError({
      body: {
        code: "MODEL_ENDPOINT_UNSERVABLE",
        message: "x",
        additionalData: { models: [{ model: "router", reason: "no transformer" }] },
      },
    });
    expect(r.kind).toBe("models");
    expect(isForceableEdit(r)).toBe(false);
  });
  it("falls back to the message", () => {
    expect(refusalFromError({ code: "PROVIDER_ROUTE_CLOSED", message: "closed" })).toEqual({
      kind: "message",
      code: "PROVIDER_ROUTE_CLOSED",
      message: "closed",
    });
    expect(refusalFromError(new Error("boom"))).toMatchObject({ kind: "message", message: "boom" });
  });
});

describe("plural", () => {
  it("counts", () => {
    expect(plural(1, "agent")).toBe("1 agent");
    expect(plural(3, "agent")).toBe("3 agents");
  });
});

describe("refusalTitle", () => {
  it("names the server's codes", () => {
    expect(refusalTitle("MODEL_NAME_IN_USE", "x")).toBe("That model name is already used");
    expect(refusalTitle("RESERVED_CONTEXT", "x")).toBe("That base path is reserved");
    expect(refusalTitle("MODEL_ENDPOINT_CONTEXT_TAKEN", "x")).toBe(
      "That base path is already used on the gateway",
    );
    expect(refusalTitle("LLM_PROVIDER_USED_BY_MODELS", "x")).toBe("Models use this LLM provider");
    expect(refusalTitle("PROVIDER_USED_BY_MODELS", "x")).toBe("Models use this LLM provider");
    expect(refusalTitle("SOMETHING_ELSE", "fallback")).toBe("fallback");
  });
  it("points a taken model name at the name fields", () => {
    expect(NAME_TAKEN_CODES).toContain("MODEL_NAME_IN_USE");
    expect(NAME_TAKEN_CODES).not.toContain("MODEL_NAME_TAKEN");
  });
});

describe("prerequisiteAction", () => {
  const refusal = (additionalData?: Record<string, unknown>, code = "PREREQUISITE_NOT_DEPLOYED") => ({
    body: { code, message: "the gateway lacks something the model needs", additionalData },
  });

  it("names the providers, or the endpoint, to deploy and the gateway", () => {
    expect(prerequisiteAction(refusal({ gateway: "default", providers: ["a", "b"] }))).toBe(
      "Deploy the LLM providers (a, b) to the default gateway and try again.",
    );
    expect(prerequisiteAction(refusal({ gateway: "edge", providers: ["a"] }))).toBe(
      "Deploy the LLM provider (a) to the edge gateway and try again.",
    );
    expect(prerequisiteAction(refusal({ gateway: "edge", endpoints: ["partners"] }))).toBe(
      "Deploy the model endpoint (partners) to the edge gateway and try again.",
    );
  });

  it("is undefined for another code, or without the details", () => {
    expect(prerequisiteAction(refusal({ gateway: "edge", providers: ["a"] }, "CONTEXT_IN_USE"))).toBeUndefined();
    expect(prerequisiteAction(refusal())).toBeUndefined();
    expect(prerequisiteAction(refusal({ providers: ["a"] }))).toBeUndefined();
    expect(prerequisiteAction(new Error("down"))).toBeUndefined();
  });
});
