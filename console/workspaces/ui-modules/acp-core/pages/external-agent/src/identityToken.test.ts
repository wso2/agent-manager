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

import { describe, expect, it, vi } from "vitest";
import {
  decodeIdentityToken,
  isIdentifyingClaim,
  validIdentityClaims,
  IDENTITY_TOKEN_LIMIT,
} from "./identityToken";
const issuer = "https://idp.example.com";
const part = (value: unknown) => Buffer.from(JSON.stringify(value)).toString("base64url");
const token = (payload: unknown, header: unknown = { alg: "none" }) =>
  `${part(header)}.${part(payload)}.c2ln`;

describe("local identity token decoding", () => {
  it("keeps eligible strings and suggests generic identifiers first", () => {
    const network = vi.spyOn(globalThis, "fetch");
    expect(
      decodeIdentityToken(
        token({
          iss: issuer,
          custom: "héllo 世界",
          sub: "agent",
          oid: "object",
          SCOPE: "read",
          roles: "admin",
          exp: "today",
          count: 1,
          nested: {},
          array: ["a"],
          empty: "",
        }),
        issuer,
      ),
    ).toEqual([
      { claim: "sub", value: "agent" },
      { claim: "oid", value: "object" },
      { claim: "custom", value: "héllo 世界" },
    ]);
    expect(network).not.toHaveBeenCalled();
    network.mockRestore();
  });
  it.each([
    "",
    "a.b",
    "a.b.c.d",
    "a.!.c",
    "a=.b.c",
    "a.b.c",
    `${part({})}.${part([])}.c2ln`,
    token(null),
    token({}, []),
    `${part({})}.__4.c2ln`,
  ])("rejects malformed input %#", (raw) => {
    expect(() => decodeIdentityToken(raw, issuer)).toThrow();
  });
  it("requires exact issuer and caps input", () => {
    expect(() => decodeIdentityToken(token({ iss: issuer + "/" }), issuer)).toThrow(/exactly/);
    expect(() => decodeIdentityToken(token({ sub: "agent" }), issuer)).toThrow(/exactly/);
    expect(() => decodeIdentityToken(token({ iss: issuer }), "")).toThrow(/exactly/);
    expect(() => decodeIdentityToken("a".repeat(IDENTITY_TOKEN_LIMIT + 1), issuer)).toThrow(
      /16 KiB/,
    );
  });
  it("counts trimmed Unicode code points at the value boundary", () => {
    const boundary = "😀".repeat(256);
    expect(isIdentifyingClaim("sub", `  ${boundary}  `)).toBe(true);
    expect(isIdentifyingClaim("sub", boundary + "😀")).toBe(false);
    expect(isIdentifyingClaim("sub", `\n\t${boundary}\r\n`)).toBe(true);
    expect(isIdentifyingClaim("sub", `\uFEFF${boundary}`)).toBe(false);
    expect(isIdentifyingClaim("sub", `\u200b${boundary}`)).toBe(false);
    expect(decodeIdentityToken(token({ iss: issuer, sub: boundary }), issuer)).toEqual([
      { claim: "sub", value: boundary },
    ]);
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
