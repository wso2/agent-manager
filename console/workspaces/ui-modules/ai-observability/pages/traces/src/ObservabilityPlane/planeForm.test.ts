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
import { cleanAddresses, PLANE_ADDRESS_MAX_LENGTH, planeAddressesSchema } from "./planeForm";

const VALID = {
  otlpEndpoint: "https://otel.example.com",
  gatewayOtlpEndpoint: "https://gateway-otel.example.com:4319",
  queryUrl: "https://traces.example.com",
};

// The message for the one field that is changed, or undefined when the set is taken.
const problem = (field: keyof typeof VALID, value: string) => {
  const result = planeAddressesSchema.safeParse({ ...VALID, [field]: value });
  return result.success ? undefined : result.error.issues.find((i) => i.path[0] === field)?.message;
};

describe("planeAddressesSchema", () => {
  it("takes any address, and leaves its shape to the module, which names what is wrong", () => {
    expect(planeAddressesSchema.safeParse(VALID).success).toBe(true);
    expect(problem("gatewayOtlpEndpoint", "https://gateway-otel.example.com:443")).toBeUndefined();
    expect(problem("gatewayOtlpEndpoint", "http://gateway-otel.example.com:80")).toBeUndefined();
    expect(problem("queryUrl", "http://traces.example.com")).toBeUndefined();
  });

  it("asks for each address", () => {
    expect(problem("otlpEndpoint", "")).toBe("Enter the address.");
    expect(problem("queryUrl", "   ")).toBe("Enter the address.");
  });

  it("caps each address at the module's length", () => {
    const long = `https://otel.example.com/${"a".repeat(PLANE_ADDRESS_MAX_LENGTH)}`;
    expect(problem("otlpEndpoint", long)).toBe(`Use at most ${PLANE_ADDRESS_MAX_LENGTH} characters.`);
  });
});

describe("cleanAddresses", () => {
  it("trims each address and drops a trailing slash", () => {
    expect(
      cleanAddresses({
        otlpEndpoint: "  https://otel.example.com/ ",
        gatewayOtlpEndpoint: "https://gateway-otel.example.com:4319",
        queryUrl: "https://traces.example.com//",
      }),
    ).toEqual(VALID);
  });
});
