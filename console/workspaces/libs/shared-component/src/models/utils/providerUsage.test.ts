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
  joinNames,
  pathPatternMatches,
  providerRequestFor,
  targetLabel,
  targetsOnProvider,
} from "./providerUsage";

describe("providerRequestFor", () => {
  it("is the path the gateway's transformer calls on each kind of provider", () => {
    expect(providerRequestFor("openai", "gpt-4o")).toEqual({
      method: "POST",
      path: "/chat/completions",
    });
    expect(providerRequestFor("azure-openai", "prod-4o")?.path).toBe(
      "/openai/deployments/prod-4o/chat/completions",
    );
    expect(providerRequestFor("gemini", "")?.path).toBe("/v1beta/models/{model}:generateContent");
    expect(providerRequestFor("unknown", "x")).toBeUndefined();
  });
});

describe("accessControlAllows", () => {
  const chat = { method: "POST", path: "/chat/completions" };

  it("allows everything without access control, or with allow_all and no exception for it", () => {
    expect(accessControlAllows(undefined, chat)).toBe(true);
    expect(accessControlAllows({ mode: "allow_all", exceptions: [] }, chat)).toBe(true);
    expect(
      accessControlAllows(
        { mode: "allow_all", exceptions: [{ path: "/chat/*", methods: ["POST"] }] },
        chat,
      ),
    ).toBe(false);
  });

  it("allows only the exceptions of deny_all, by path pattern and method", () => {
    const deny = (path: string, methods: string[]) =>
      accessControlAllows({ mode: "deny_all", exceptions: [{ path, methods }] }, chat);
    expect(deny("/chat/completions", ["POST"])).toBe(true);
    expect(deny("/chat/completions", ["GET"])).toBe(false);
    expect(deny("/{resource}/completions", ["*"])).toBe(true);
    expect(deny("/embeddings", [])).toBe(false);
    expect(accessControlAllows({ mode: "deny_all" }, chat)).toBe(false);
  });
});

describe("pathPatternMatches", () => {
  it("reads * as anything and {param} as one segment", () => {
    expect(pathPatternMatches("/*", "/a/b")).toBe(true);
    expect(pathPatternMatches("/v1/*", "/v1/messages")).toBe(true);
    expect(pathPatternMatches("/models/{id}/chat", "/models/x/chat")).toBe(true);
    expect(pathPatternMatches("/models/{id}/chat", "/models/x/y/chat")).toBe(false);
  });
});

describe("targets on a provider", () => {
  const model = {
    metadata: { name: "router" },
    spec: {
      displayName: "Router",
      modelName: "router",
      targets: [
        { provider: "openai-prod", name: "gpt-4o", alias: "primary" },
        { provider: "anthropic", name: "claude" },
        { provider: "openai-prod", name: "gpt-4o-mini" },
      ],
    },
  } as unknown as ModelDocument;

  it("are the targets that name the provider's handle, labelled with their alias", () => {
    expect(targetsOnProvider(model, "openai-prod").map(targetLabel)).toEqual([
      "primary · gpt-4o",
      "gpt-4o-mini",
    ]);
    expect(targetsOnProvider(model, "nope")).toEqual([]);
  });
});

describe("joinNames", () => {
  it("joins names as a sentence does", () => {
    expect(joinNames([])).toBe("");
    expect(joinNames(["A"])).toBe("A");
    expect(joinNames(["A", "B"])).toBe("A and B");
    expect(joinNames(["A", "B", "C"])).toBe("A, B and C");
  });
});
