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
import { sharedKeyError, webhookTargetUrl } from "./apiPortalSetup";

describe("sharedKeyError", () => {
  it("asks for a key only when one is required", () => {
    expect(sharedKeyError("  ")).toBe("Enter the key you created in the portal");
    expect(sharedKeyError("", false)).toBeUndefined();
  });

  it("accepts 64 hexadecimal characters in either case, trimmed", () => {
    expect(sharedKeyError(` ${"aB".repeat(32)} `)).toBeUndefined();
  });

  it("refuses anything else", () => {
    expect(sharedKeyError("not-a-key")).toBe("A key is 64 hexadecimal characters (0-9, a-f)");
    expect(sharedKeyError("g".repeat(64))).toBe("A key is 64 hexadecimal characters (0-9, a-f)");
  });
});

describe("webhookTargetUrl", () => {
  it("is the AI Hub receiver on this control plane's internal server", () => {
    expect(webhookTargetUrl("https://amp.internal:9243")).toBe(
      "https://amp.internal:9243/m/ai-hub/webhooks/events",
    );
    expect(webhookTargetUrl(" https://amp.internal:9243// ")).toBe(
      "https://amp.internal:9243/m/ai-hub/webhooks/events",
    );
  });

  it("keeps a placeholder for the address when none is configured", () => {
    expect(webhookTargetUrl()).toBe("<agent-manager-internal-url>/m/ai-hub/webhooks/events");
    expect(webhookTargetUrl("  ")).toBe("<agent-manager-internal-url>/m/ai-hub/webhooks/events");
  });
});
