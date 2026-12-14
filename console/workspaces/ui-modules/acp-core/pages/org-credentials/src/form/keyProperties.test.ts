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
import type { IdentityProviderKeyProperty } from "@agent-management-platform/types";
import {
  initialKeyPropertyValues,
  isKeyPropertyRequired,
  keyPropertyErrors,
  keyPropertyText,
  keyPropertyValuesFrom,
  oauth2KeyHandle,
  tokenBlockedReason,
  toKeyProperties,
} from "./keyProperties";

const PROPERTIES: IdentityProviderKeyProperty[] = [
  { name: "client_name", label: "Application name", type: "string", required: true },
  {
    name: "token_endpoint_auth_method",
    label: "Client authentication method",
    type: "select",
    required: false,
    options: [
      { value: "client_secret_basic", label: "Basic" },
      { value: "private_key_jwt", label: "Private key" },
    ],
  },
  {
    name: "jwks_uri",
    label: "JWKS URL",
    type: "uri",
    required: false,
    requiredWhen: { property: "token_endpoint_auth_method", anyOf: ["private_key_jwt"] },
  },
  { name: "scope", label: "Scopes", type: "string_list", required: false },
  {
    name: "ext_application_token_lifetime",
    label: "Token lifetime",
    type: "number",
    required: false,
  },
  { name: "ext_public_client", label: "Public client", type: "boolean", required: false },
];

describe("OAuth2 key properties", () => {
  it("starts every property empty", () => {
    expect(initialKeyPropertyValues(PROPERTIES)).toEqual({
      client_name: "",
      token_endpoint_auth_method: "",
      jwks_uri: "",
      scope: [],
      ext_application_token_lifetime: "",
      ext_public_client: false,
    });
  });

  it("asks for required properties, and for conditional ones only when their condition holds", () => {
    const values = initialKeyPropertyValues(PROPERTIES);
    expect(Object.keys(keyPropertyErrors(PROPERTIES, values))).toEqual(["client_name"]);

    values.client_name = "Orders";
    values.token_endpoint_auth_method = "private_key_jwt";
    expect(isKeyPropertyRequired(PROPERTIES[2], values)).toBe(true);
    expect(keyPropertyErrors(PROPERTIES, values)).toEqual({ jwks_uri: "JWKS URL is required" });

    values.token_endpoint_auth_method = "client_secret_basic";
    expect(keyPropertyErrors(PROPERTIES, values)).toEqual({});
  });

  it("checks numbers and URLs", () => {
    const values = { ...initialKeyPropertyValues(PROPERTIES), client_name: "Orders" };
    expect(
      keyPropertyErrors(PROPERTIES, {
        ...values,
        ext_application_token_lifetime: "soon",
        jwks_uri: "nope",
      }),
    ).toEqual({
      ext_application_token_lifetime: "Token lifetime must be a number",
      jwks_uri: "JWKS URL must be a URL",
    });
  });

  it("sends trimmed values and leaves empty ones out, but always sends a switch", () => {
    expect(
      toKeyProperties(PROPERTIES, {
        ...initialKeyPropertyValues(PROPERTIES),
        client_name: "  Orders ",
        scope: ["orders:read", " "],
        ext_application_token_lifetime: "3600",
        ext_public_client: true,
      }),
    ).toEqual({
      client_name: "Orders",
      scope: ["orders:read"],
      ext_application_token_lifetime: 3600,
      ext_public_client: true,
    });
    expect(
      toKeyProperties(PROPERTIES, { ...initialKeyPropertyValues(PROPERTIES), client_name: "x" }),
    ).toEqual({ client_name: "x", ext_public_client: false });
  });

  it("fills an edit form from the client as the identity provider holds it", () => {
    expect(
      keyPropertyValuesFrom(PROPERTIES, {
        client_name: "Orders",
        scope: ["read"],
        ext_application_token_lifetime: 600,
        ext_public_client: true,
        unknown: "dropped",
      }),
    ).toEqual({
      client_name: "Orders",
      token_endpoint_auth_method: "",
      jwks_uri: "",
      scope: ["read"],
      ext_application_token_lifetime: "600",
      ext_public_client: true,
    });
  });
});

describe("grant types and callback URLs", () => {
  const GRANTS: IdentityProviderKeyProperty = {
    name: "grant_types",
    label: "Grant types",
    type: "multiselect",
    required: true,
    options: [
      { value: "authorization_code", label: "Authorization code" },
      { value: "client_credentials", label: "Client credentials" },
    ],
    default: ["client_credentials"],
  };
  const REDIRECTS: IdentityProviderKeyProperty = {
    name: "redirect_uris",
    label: "Callback URLs",
    type: "string_list",
    required: false,
    requiredWhen: { property: "grant_types", anyOf: ["authorization_code"] },
  };

  it("starts with the default grant, and asks for callback URLs with the authorization code grant", () => {
    const values = initialKeyPropertyValues([GRANTS, REDIRECTS]);
    expect(values).toEqual({ grant_types: ["client_credentials"], redirect_uris: [] });
    expect(keyPropertyErrors([GRANTS, REDIRECTS], values)).toEqual({});
    const browser = { ...values, grant_types: ["authorization_code"] };
    expect(isKeyPropertyRequired(REDIRECTS, browser)).toBe(true);
    expect(keyPropertyErrors([GRANTS, REDIRECTS], browser)).toEqual({
      redirect_uris: "Callback URLs is required",
    });
  });

  it("counts a list of only blank rows as empty, since blank rows are not sent", () => {
    const values = { grant_types: ["authorization_code"], redirect_uris: ["  ", ""] };
    expect(keyPropertyErrors([GRANTS, REDIRECTS], values)).toEqual({
      redirect_uris: "Callback URLs is required",
    });
  });

  it("needs each callback URL to be a full URL with no fragment", () => {
    const values = { grant_types: ["authorization_code"], redirect_uris: ["/cb", ""] };
    expect(keyPropertyErrors([GRANTS, REDIRECTS], values)).toEqual({
      redirect_uris: "Enter each as a full URL with no fragment, e.g. https://app.example.com/callback",
    });
    expect(
      keyPropertyErrors([GRANTS, REDIRECTS], { ...values, redirect_uris: ["https://app.example.com/cb", ""] }),
    ).toEqual({});
  });

  it("keeps a stored grant the identity provider no longer offers, and asks to clear it", () => {
    const stored = keyPropertyValuesFrom([GRANTS], { grant_types: ["client_credentials", "implicit"] });
    expect(stored.grant_types).toEqual(["client_credentials", "implicit"]);
    expect(keyPropertyErrors([GRANTS], stored)).toEqual({
      grant_types: "implicit is no longer offered by the identity provider. Clear it to save.",
    });
    expect(keyPropertyErrors([GRANTS], { grant_types: ["client_credentials"] })).toEqual({});
  });

  it("reads chosen grants back by their labels", () => {
    expect(keyPropertyText(["authorization_code", "client_credentials"], GRANTS)).toBe(
      "Authorization code, Client credentials",
    );
    expect(keyPropertyText(true)).toBe("Yes");
  });
});

describe("tokenBlockedReason", () => {
  it("explains a client that cannot get a token here, before asking", () => {
    expect(tokenBlockedReason({ token_endpoint_auth_method: "none" })).toMatch(/public client/);
    expect(tokenBlockedReason({ ext_public_client: true })).toMatch(/public client/);
    expect(tokenBlockedReason({ token_endpoint_auth_method: "private_key_jwt" })).toMatch(/private key/);
    expect(tokenBlockedReason({ token_endpoint_auth_method: "client_secret_jwt" })).toMatch(/signed JWT/);
    expect(tokenBlockedReason({ grant_types: ["authorization_code"] })).toMatch(/client credentials grant/);
    expect(tokenBlockedReason({ grant_types: ["client_credentials"] })).toBeUndefined();
    expect(tokenBlockedReason(undefined)).toBeUndefined();
  });
});

describe("a property with a declared default", () => {
  const TOKEN_TYPE: IdentityProviderKeyProperty = {
    name: "token_type_extension",
    label: "Access token type",
    type: "select",
    required: false,
    options: [
      { value: "JWT", label: "JWT" },
      { value: "Default", label: "Opaque" },
    ],
    default: "JWT",
  };

  it("starts with the default selected, and sends it unless changed", () => {
    const values = initialKeyPropertyValues([TOKEN_TYPE]);
    expect(values).toEqual({ token_type_extension: "JWT" });
    expect(toKeyProperties([TOKEN_TYPE], values)).toEqual({ token_type_extension: "JWT" });
    expect(toKeyProperties([TOKEN_TYPE], { token_type_extension: "Default" })).toEqual({
      token_type_extension: "Default",
    });
  });

  it("reads back a chosen option by its label", () => {
    expect(keyPropertyText("Default", TOKEN_TYPE)).toBe("Opaque");
    expect(keyPropertyText("JWT", TOKEN_TYPE)).toBe("JWT");
    expect(keyPropertyText("Something else", TOKEN_TYPE)).toBe("Something else");
    expect(keyPropertyText(["read", "write"])).toBe("read, write");
    expect(keyPropertyText(600)).toBe("600");
  });
});

describe("oauth2KeyHandle", () => {
  it("names the key after its client, or its consumer key when recorded", () => {
    expect(oauth2KeyHandle({ client_name: "Orders Service" })).toBe("orders-service");
    expect(oauth2KeyHandle({ consumerKey: "abc_123" })).toBe("abc123");
    expect(oauth2KeyHandle({})).toMatch(/^oauth2-key-[a-z0-9]+$/);
  });
});
