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
import { INPUT_LIMITS } from "@agent-management-platform/types";
import { generateConfigName, randomNameSuffix } from "./envConfig";

describe("generateConfigName", () => {
  it("turns the name into a handle and adds the suffix", () => {
    expect(generateConfigName("OpenAI GPT-4 (prod)", "llm", "kxqe", [])).toBe(
      "openai-gpt-4-prod-kxqe",
    );
  });

  it("falls back when the name has no usable characters", () => {
    expect(generateConfigName("***", "mcp", "abcd", [])).toBe("mcp-abcd");
  });

  it("draws another suffix when the name is taken", () => {
    const name = generateConfigName("openai", "llm", "aaaa", ["openai-aaaa"]);
    expect(name).toMatch(/^openai-[a-z]{4}$/);
    expect(name).not.toBe("openai-aaaa");
  });

  it("keeps a long name within the name limit", () => {
    const name = generateConfigName("x".repeat(300), "llm", "abcd", []);
    expect(name.length).toBeLessThanOrEqual(INPUT_LIMITS.NAME);
    expect(name.endsWith("-abcd")).toBe(true);
  });
});

describe("randomNameSuffix", () => {
  it("is four lowercase letters", () => {
    expect(randomNameSuffix()).toMatch(/^[a-z]{4}$/);
    expect(randomNameSuffix(() => 0)).toBe("aaaa");
  });
});
