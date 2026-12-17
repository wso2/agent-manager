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
import { isIdentifyingClaim, validIdentityClaims } from "./identityToken";

describe("identifying claims", () => {
  it("counts trimmed Unicode code points at the value boundary", () => {
    const boundary = "😀".repeat(256);
    expect(isIdentifyingClaim("sub", `  ${boundary}  `)).toBe(true);
    expect(isIdentifyingClaim("sub", boundary + "😀")).toBe(false);
    expect(isIdentifyingClaim("sub", `\n\t${boundary}\r\n`)).toBe(true);
    expect(isIdentifyingClaim("sub", `\uFEFF${boundary}`)).toBe(false);
    expect(isIdentifyingClaim("sub", `\u200b${boundary}`)).toBe(false);
  });
  it("validates names, values, forbidden claims and duplicate rows", () => {
    const forbidden = "ISS aud Exp nbf iat jti scope ScP roles groups permissions".split(" ");
    for (const claim of [...forbidden, "bad name", "x".repeat(101)])
      expect(isIdentifyingClaim(claim, "a")).toBe(false);
    for (const value of ["", " ", "x".repeat(257), "x\ny", "x\u200b", [], 1])
      expect(isIdentifyingClaim("sub", value)).toBe(false);
    expect(isIdentifyingClaim("https://example.com/id", "agent")).toBe(true);
    expect(validIdentityClaims([])).toBe(false);
    expect(
      validIdentityClaims([
        { claim: "sub", value: "a" },
        { claim: "sub", value: "b" },
      ]),
    ).toBe(false);
    expect(
      validIdentityClaims(Array.from({ length: 11 }, (_, i) => ({ claim: `c${i}`, value: "a" }))),
    ).toBe(false);
    expect(validIdentityClaims([{ claim: "sub", value: "a" }])).toBe(true);
  });
});
