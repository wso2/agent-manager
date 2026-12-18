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
import { buildCallSnippet } from "./callSnippet";
import { checkExpiry, checkKeyName } from "./apiKeys";

describe("buildCallSnippet", () => {
  it("calls chat completions with a bearer key", () => {
    const s = buildCallSnippet({
      baseUrl: "http://gw/openai/v1/",
      format: "openai",
      modelName: "m",
      requiresKey: true,
    });
    expect(s).toContain("curl http://gw/openai/v1/chat/completions");
    expect(s).toContain("Authorization: Bearer $MODEL_API_KEY");
    expect(s).toContain('"model":"m"');
  });
  it("sends no key when the endpoint checks none, and uses the format's path", () => {
    const s = buildCallSnippet({
      baseUrl: "http://gw/a",
      format: "anthropic",
      modelName: "m",
      requiresKey: false,
    });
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
});

describe("checkExpiry", () => {
  const now = new Date(2026, 11, 18, 9, 0);
  it("accepts no expiry, today and later days", () => {
    expect(checkExpiry(null, now)).toBeUndefined();
    expect(checkExpiry(new Date(2026, 11, 18), now)).toBeUndefined();
    expect(checkExpiry(new Date(2026, 11, 19), now)).toBeUndefined();
  });
  it("refuses a day that ended while the dialog was open, and an invalid date", () => {
    expect(checkExpiry(new Date(2026, 11, 17), now)).toBe("Choose today or a later day.");
    expect(checkExpiry(new Date(Number.NaN), now)).toBe("Enter a valid date.");
  });
});
