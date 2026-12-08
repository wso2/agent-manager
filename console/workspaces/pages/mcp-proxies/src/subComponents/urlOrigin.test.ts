/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { describe, expect, it } from "vitest";
import { hasSameOrigin, isValidHttpUrl } from "./urlOrigin";

describe("isValidHttpUrl", () => {
  it("returns false for empty, undefined, or whitespace inputs", () => {
    expect(isValidHttpUrl(undefined)).toBe(false);
    expect(isValidHttpUrl("")).toBe(false);
    expect(isValidHttpUrl("   ")).toBe(false);
  });

  it("returns false for unparsable or scheme-relative URLs", () => {
    expect(isValidHttpUrl("not a url")).toBe(false);
    expect(isValidHttpUrl("//api.example.com/mcp")).toBe(false);
  });

  it("returns false for non-http(s) schemes", () => {
    expect(isValidHttpUrl("ftp://example.com/mcp")).toBe(false);
    expect(isValidHttpUrl("javascript:alert(1)")).toBe(false);
    expect(isValidHttpUrl("file:///etc/passwd")).toBe(false);
  });

  it("returns true for valid http and https URLs", () => {
    expect(isValidHttpUrl("https://api.example.com/mcp")).toBe(true);
    expect(isValidHttpUrl("  http://localhost:8080/mcp  ")).toBe(true);
    expect(isValidHttpUrl("https://[::1]:8443/mcp")).toBe(true);
  });
});

describe("hasSameOrigin", () => {
  it("returns true for equal origins across path, query, fragment, casing, whitespace, and default ports", () => {
    expect(
      hasSameOrigin(
        "https://api.example.com/v1/mcp",
        "https://API.EXAMPLE.COM:443/v2/mcp?x=1#frag",
      ),
    ).toBe(true);
    expect(
      hasSameOrigin(
        "  http://api.example.com:80/mcp  ",
        "http://api.example.com/other",
      ),
    ).toBe(true);
    expect(
      hasSameOrigin("https://[::1]:8443/a", "https://[::1]:8443/b"),
    ).toBe(true);
  });

  it("returns false when scheme, host, subdomain, or non-default port differs", () => {
    expect(
      hasSameOrigin("http://api.example.com/mcp", "https://api.example.com/mcp"),
    ).toBe(false);
    expect(
      hasSameOrigin(
        "https://api.example.com/mcp",
        "https://attacker.example.com/mcp",
      ),
    ).toBe(false);
    expect(
      hasSameOrigin("https://a.example.com/mcp", "https://b.example.com/mcp"),
    ).toBe(false);
    expect(
      hasSameOrigin(
        "https://api.example.com:8443/mcp",
        "https://api.example.com/mcp",
      ),
    ).toBe(false);
  });

  it("returns false for empty, malformed, scheme-relative, or non-http(s) URLs", () => {
    expect(hasSameOrigin(undefined, "https://api.example.com/mcp")).toBe(false);
    expect(hasSameOrigin("", "https://api.example.com/mcp")).toBe(false);
    expect(hasSameOrigin("   ", "https://api.example.com/mcp")).toBe(false);
    expect(hasSameOrigin("not a url", "https://api.example.com/mcp")).toBe(
      false,
    );
    expect(
      hasSameOrigin("//api.example.com/v1", "//api.example.com/v2"),
    ).toBe(false);
    expect(
      hasSameOrigin("javascript:alert(1)", "javascript:alert(2)"),
    ).toBe(false);
    expect(
      hasSameOrigin("ftp://example.com/a", "ftp://example.com/b"),
    ).toBe(false);
    expect(hasSameOrigin("file:///a", "file:///b")).toBe(false);
  });
});
