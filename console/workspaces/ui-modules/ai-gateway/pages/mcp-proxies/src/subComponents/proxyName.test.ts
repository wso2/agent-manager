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
import { generatedProxyName, randomNameSuffix } from "./proxyName";

describe("generatedProxyName", () => {
  it("is the server's name, proxy and the suffix", () => {
    expect(generatedProxyName(" GitHub ", "abcde")).toBe("GitHub-proxy-abcde");
    expect(generatedProxyName("  ", "abcde")).toBe("");
  });

  it("keeps the suffix of a long name", () => {
    const name = generatedProxyName("a".repeat(100), "abcde");
    expect(name).toBe(`${"a".repeat(40)}-proxy-abcde`);
  });
});

describe("randomNameSuffix", () => {
  it("is five lowercase letters", () => {
    expect(randomNameSuffix()).toMatch(/^[a-z]{5}$/);
  });
});
