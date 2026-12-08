/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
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
import {
  getOriginChangeWarningMessage,
  getUpstreamAuthValidationError,
  hasUpstreamOriginChanged,
  MASKED_CREDENTIAL_VALUE,
  nextCredentialStateForUrlChange,
} from "./upstreamAuthOrigin";

describe("hasUpstreamOriginChanged", () => {
  const savedUrl = "https://mcp.example.com/v1/mcp";

  it("returns false when not editable or no stored credential exists", () => {
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "https://evil.example.com/mcp",
        hasStoredCredential: true,
        isEditable: false,
      }),
    ).toBe(false);
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "https://evil.example.com/mcp",
        hasStoredCredential: false,
        isEditable: true,
      }),
    ).toBe(false);
  });

  it("returns false for partial/invalid URLs while the user is still typing", () => {
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "https://",
        hasStoredCredential: true,
        isEditable: true,
      }),
    ).toBe(false);
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "",
        hasStoredCredential: true,
        isEditable: true,
      }),
    ).toBe(false);
  });

  it("returns false for same-origin path, query, and default-port changes", () => {
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "https://MCP.EXAMPLE.COM:443/v2/mcp?foo=bar",
        hasStoredCredential: true,
        isEditable: true,
      }),
    ).toBe(false);
  });

  it("returns true when scheme, host, or port changes", () => {
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "https://other.example.com/v1/mcp",
        hasStoredCredential: true,
        isEditable: true,
      }),
    ).toBe(true);
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "http://mcp.example.com/v1/mcp",
        hasStoredCredential: true,
        isEditable: true,
      }),
    ).toBe(true);
    expect(
      hasUpstreamOriginChanged({
        savedUrl,
        currentUrl: "https://mcp.example.com:8443/v1/mcp",
        hasStoredCredential: true,
        isEditable: true,
      }),
    ).toBe(true);
  });
});

describe("nextCredentialStateForUrlChange", () => {
  const savedUrl = "https://mcp.example.com/v1/mcp";

  it("clears masked credential and requests expanding Advanced Configurations on cross-origin change", () => {
    expect(
      nextCredentialStateForUrlChange({
        savedUrl,
        nextUrl: "https://new-host.example.com/mcp",
        hasStoredCredential: true,
        isEditable: true,
        isCredentialMasked: true,
        isCredentialEdited: false,
        credentialValue: MASKED_CREDENTIAL_VALUE,
      }),
    ).toEqual({
      credentialValue: "",
      isCredentialMasked: false,
      expandAdvanced: true,
    });
  });

  it("expands Advanced Configurations on cross-origin change when credential was focused without typing", () => {
    expect(
      nextCredentialStateForUrlChange({
        savedUrl,
        nextUrl: "https://new-host.example.com/mcp",
        hasStoredCredential: true,
        isEditable: true,
        isCredentialMasked: false,
        isCredentialEdited: false,
        credentialValue: "",
      }),
    ).toEqual({
      credentialValue: "",
      isCredentialMasked: false,
      expandAdvanced: true,
    });
  });

  it("does not clobber a credential the user already started typing or an unedited non-empty value", () => {
    expect(
      nextCredentialStateForUrlChange({
        savedUrl,
        nextUrl: "https://new-host.example.com/mcp",
        hasStoredCredential: true,
        isEditable: true,
        isCredentialMasked: false,
        isCredentialEdited: true,
        credentialValue: "my-new-token",
      }),
    ).toBeNull();
    expect(
      nextCredentialStateForUrlChange({
        savedUrl,
        nextUrl: "https://new-host.example.com/mcp",
        hasStoredCredential: true,
        isEditable: true,
        isCredentialMasked: false,
        isCredentialEdited: false,
        credentialValue: "my-new-token",
      }),
    ).toBeNull();
  });

  it("restores the masked credential when reverting back to the original origin before editing", () => {
    expect(
      nextCredentialStateForUrlChange({
        savedUrl,
        nextUrl: "https://mcp.example.com/v2/mcp",
        hasStoredCredential: true,
        isEditable: true,
        isCredentialMasked: false,
        isCredentialEdited: false,
        credentialValue: "",
      }),
    ).toEqual({
      credentialValue: MASKED_CREDENTIAL_VALUE,
      isCredentialMasked: true,
      expandAdvanced: false,
    });
  });

  it("returns null for invalid/partial URLs to avoid premature clearing mid-typing", () => {
    for (const nextUrl of ["", "https://", "not-a-url"]) {
      expect(
        nextCredentialStateForUrlChange({
          savedUrl,
          nextUrl,
          hasStoredCredential: true,
          isEditable: true,
          isCredentialMasked: true,
          isCredentialEdited: false,
          credentialValue: MASKED_CREDENTIAL_VALUE,
        }),
      ).toBeNull();
    }
  });
});

describe("getOriginChangeWarningMessage", () => {
  it("returns null when origin has not changed", () => {
    expect(
      getOriginChangeWarningMessage({
        originChanged: false,
        effectiveAuthHeader: "Authorization",
        hasTypedCredential: false,
      }),
    ).toBeNull();
  });

  it("returns clear prompt when auth header is active and no replacement token is entered", () => {
    expect(
      getOriginChangeWarningMessage({
        originChanged: true,
        effectiveAuthHeader: "Authorization",
        hasTypedCredential: false,
      }),
    ).toContain("stored authentication token was cleared");
  });

  it("returns replacement notice when user typed a new token", () => {
    expect(
      getOriginChangeWarningMessage({
        originChanged: true,
        effectiveAuthHeader: "Authorization",
        hasTypedCredential: true,
      }),
    ).toContain("replace the previous server's stored authentication token");
  });

  it("returns removal notice when auth is unchecked or header cleared", () => {
    expect(
      getOriginChangeWarningMessage({
        originChanged: true,
        effectiveAuthHeader: "",
        hasTypedCredential: false,
      }),
    ).toContain("remove the stored authentication token");
  });
});

describe("getUpstreamAuthValidationError", () => {
  it("blocks saving on cross-origin when header is set without a new value", () => {
    expect(
      getUpstreamAuthValidationError({
        originChanged: true,
        hasStoredCredential: true,
        authEnabled: true,
        effectiveAuthHeader: "Authorization",
        typedCredential: "",
        isCredentialMasked: false,
        isCredentialEdited: false,
      }),
    ).toContain("new host");
  });

  it("allows saving on cross-origin when a replacement token is typed or auth is unchecked", () => {
    expect(
      getUpstreamAuthValidationError({
        originChanged: true,
        hasStoredCredential: true,
        authEnabled: true,
        effectiveAuthHeader: "Authorization",
        typedCredential: "Bearer new-secret",
        isCredentialMasked: false,
        isCredentialEdited: true,
      }),
    ).toBeNull();
    expect(
      getUpstreamAuthValidationError({
        originChanged: true,
        hasStoredCredential: true,
        authEnabled: false,
        effectiveAuthHeader: "",
        typedCredential: "",
        isCredentialMasked: false,
        isCredentialEdited: false,
      }),
    ).toBeNull();
  });

  it("allows saving on same-origin when keeping stored credential (masked or focused)", () => {
    expect(
      getUpstreamAuthValidationError({
        originChanged: false,
        hasStoredCredential: true,
        authEnabled: true,
        effectiveAuthHeader: "Authorization",
        typedCredential: "",
        isCredentialMasked: true,
        isCredentialEdited: false,
      }),
    ).toBeNull();
    expect(
      getUpstreamAuthValidationError({
        originChanged: false,
        hasStoredCredential: true,
        authEnabled: true,
        effectiveAuthHeader: "Authorization",
        typedCredential: "",
        isCredentialMasked: false,
        isCredentialEdited: false,
      }),
    ).toBeNull();
  });

  it("blocks saving when stored credential was actively cleared or a new header lacks a value", () => {
    expect(
      getUpstreamAuthValidationError({
        originChanged: false,
        hasStoredCredential: true,
        authEnabled: true,
        effectiveAuthHeader: "Authorization",
        typedCredential: "",
        isCredentialMasked: false,
        isCredentialEdited: true,
      }),
    ).toContain("Enter an authentication value");
    expect(
      getUpstreamAuthValidationError({
        originChanged: false,
        hasStoredCredential: false,
        authEnabled: true,
        effectiveAuthHeader: "Authorization",
        typedCredential: "",
        isCredentialMasked: false,
        isCredentialEdited: false,
      }),
    ).toContain("Enter an authentication value");
  });

  it("blocks saving when value is typed without a header name", () => {
    expect(
      getUpstreamAuthValidationError({
        originChanged: false,
        hasStoredCredential: false,
        authEnabled: true,
        effectiveAuthHeader: "",
        typedCredential: "Bearer secret",
        isCredentialMasked: false,
        isCredentialEdited: true,
      }),
    ).toBe("Enter an authentication header name.");
  });
});
