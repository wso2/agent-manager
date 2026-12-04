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
import type { ModelDocument } from "@agent-management-platform/types";
import {
  accessControlAllows,
  describePlacement,
  joinNames,
  pathPatternMatches,
  providerRequestFor,
  targetLabel,
  targetsOnProvider,
} from "./modelUsage";

describe("providerRequestFor", () => {
  it.each([
    ["openai", "gpt-4o", "/chat/completions"],
    ["anthropic", "claude-sonnet-4-5", "/v1/messages"],
    ["azure-openai", "gpt4o-eu", "/openai/deployments/gpt4o-eu/chat/completions"],
    ["gemini", "gemini-2.0-flash", "/v1beta/models/gemini-2.0-flash:generateContent"],
    ["awsbedrock", "anthropic.claude-3", "/model/anthropic.claude-3/converse"],
    ["mistralai", "mistral-large", "/v1/chat/completions"],
  ])("derives the %s path", (template, model, path) => {
    expect(providerRequestFor(template, model)).toEqual({ method: "POST", path });
  });

  it("knows nothing about other templates", () => {
    expect(providerRequestFor("custom", "m")).toBeUndefined();
    expect(providerRequestFor(undefined, "m")).toBeUndefined();
  });
});

describe("pathPatternMatches", () => {
  it("matches templated segments and wildcards", () => {
    expect(pathPatternMatches("/chat/completions", "/chat/completions")).toBe(true);
    expect(pathPatternMatches("/chat/completions", "/embeddings")).toBe(false);
    expect(
      pathPatternMatches(
        "/openai/deployments/{deployment-id}/chat/completions",
        "/openai/deployments/gpt4o/chat/completions",
      ),
    ).toBe(true);
    expect(
      pathPatternMatches("/models/{model}:generateContent", "/models/gemini:generateContent"),
    ).toBe(true);
    expect(pathPatternMatches("/v1/*", "/v1/messages")).toBe(true);
    expect(pathPatternMatches("/*", "/anything")).toBe(true);
  });
});

describe("accessControlAllows", () => {
  const req = { method: "POST", path: "/v1/messages" };
  it("allows everything without access control", () => {
    expect(accessControlAllows(undefined, req)).toBe(true);
  });
  it("treats exceptions of allow_all as denied paths", () => {
    expect(accessControlAllows({ mode: "allow_all", exceptions: [] }, req)).toBe(true);
    expect(
      accessControlAllows(
        { mode: "allow_all", exceptions: [{ path: "/v1/messages", methods: ["POST"] }] },
        req,
      ),
    ).toBe(false);
  });
  it("treats exceptions of deny_all as allowed paths", () => {
    expect(accessControlAllows({ mode: "deny_all", exceptions: [] }, req)).toBe(false);
    expect(
      accessControlAllows(
        { mode: "deny_all", exceptions: [{ path: "/v1/messages", methods: ["GET"] }] },
        req,
      ),
    ).toBe(false);
    expect(
      accessControlAllows(
        { mode: "deny_all", exceptions: [{ path: "/v1/messages", methods: ["*"] }] },
        req,
      ),
    ).toBe(true);
  });
});

describe("targets", () => {
  const model = {
    spec: {
      targets: [
        { provider: "anthropic-prod", name: "claude-sonnet-4-5", alias: "claude" },
        { provider: "openai-prod", name: "gpt-4o" },
      ],
    },
  } as unknown as ModelDocument;

  it("picks the targets on a provider", () => {
    expect(targetsOnProvider(model, ["anthropic-prod"]).map(targetLabel)).toEqual([
      "claude · claude-sonnet-4-5",
    ]);
    expect(targetsOnProvider(model, ["openai-prod"]).map(targetLabel)).toEqual(["gpt-4o"]);
  });
});

describe("describePlacement", () => {
  it("labels a deployment per gateway", () => {
    expect(
      describePlacement({ gatewayId: "g", gatewayName: "Default", status: "DEPLOYED" }),
    ).toEqual({ label: "Default · Deployed", color: "success", detail: undefined });
  });
  it("splits a failure reason at the first colon", () => {
    expect(
      describePlacement({
        gatewayId: "g",
        gatewayName: "Default",
        status: "FAILED",
        reason: "MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer",
      }),
    ).toEqual({
      label: "Default · Failed",
      color: "error",
      detail: "spec.endpoints[1]: no transformer",
    });
  });
  it("warns about endpoints a deployed Model is not served on", () => {
    const d = describePlacement({
      gatewayId: "g",
      gatewayName: "Default",
      status: "DEPLOYED",
      reason: "NOT_SERVED_ON_ENDPOINTS: partners: no transformer; eu: closed",
    });
    expect(d.color).toBe("warning");
    expect(d.label).toBe("Default · Deployed · not served on partners, eu");
  });
});

describe("joinNames", () => {
  it("joins names for a sentence", () => {
    expect(joinNames(["A"])).toBe("A");
    expect(joinNames(["A", "B"])).toBe("A and B");
    expect(joinNames(["A", "B", "C"])).toBe("A, B and C");
  });
});
