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
  cleanAddresses,
  PLANE_ADDRESS_MAX_LENGTH,
  planeAddressesSchema,
  planeErrorMessage,
} from "./planeForm";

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
  it("takes three good addresses", () => {
    expect(planeAddressesSchema.safeParse(VALID).success).toBe(true);
    expect(problem("otlpEndpoint", "http://10.0.0.5:4318/otel")).toBeUndefined();
  });

  it.each([
    ["otlpEndpoint", "", "Enter the address."],
    ["otlpEndpoint", "otel.example.com", "Enter an http or https address, such as https://otel.example.com."],
    ["otlpEndpoint", "ftp://otel.example.com", "Enter an http or https address, such as https://otel.example.com."],
    ["otlpEndpoint", "https://user:pw@otel.example.com", "Leave the user name and password out of the address."],
    ["otlpEndpoint", "https://otel.example.com?a=1", "Leave out the parts after ? or #."],
    ["otlpEndpoint", "https://otel.example.com/v1/traces", "Leave out /v1/traces."],
    ["gatewayOtlpEndpoint", "https://gateway-otel.example.com", "Enter http(s)://host:port, with no path."],
    ["gatewayOtlpEndpoint", "https://gateway-otel.example.com:4319/x", "Enter http(s)://host:port, with no path."],
    ["queryUrl", "http://traces.example.com", "Use https: browsers send the user's sign-in token to this address."],
  ] as const)("refuses %s %j", (field, value, message) => {
    expect(problem(field, value)).toBe(message);
  });

  it("takes plain http for the traces address only on this machine", () => {
    expect(problem("queryUrl", "http://localhost:9098")).toBeUndefined();
    expect(problem("queryUrl", "http://127.0.0.1:9098")).toBeUndefined();
    expect(problem("queryUrl", "http://[::1]:9098")).toBeUndefined();
    expect(problem("queryUrl", "http://query.localhost:9098")).toBeUndefined();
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

describe("planeErrorMessage", () => {
  it("names the field as the page does", () => {
    expect(planeErrorMessage(new Error("gatewayOtlpEndpoint must be host:port"), "x")).toBe(
      '"AI gateways send spans to" must be host:port',
    );
    expect(planeErrorMessage(new Error("otlpEndpoint is required"), "x")).toBe(
      '"Agents send spans to" is required',
    );
  });

  it("starts the message with a capital letter", () => {
    expect(planeErrorMessage(new Error("the plane is connected already"), "x")).toBe(
      "The plane is connected already",
    );
  });

  it("falls back when the error says nothing useful", () => {
    expect(planeErrorMessage(new Error("HTTP error! status: 500"), "Try again.")).toBe("Try again.");
    expect(planeErrorMessage(new Error(""), "Try again.")).toBe("Try again.");
    expect(planeErrorMessage(undefined, "Try again.")).toBe("Try again.");
  });
});
