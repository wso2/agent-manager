/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { describe, expect, it } from "vitest";
import type { KeyManager, KeyManagerConfiguration } from "@agent-management-platform/types";
import {
  defaultType,
  discoveredEndpoints,
  initialValues,
  credentialEndpointMoved,
  isSecretHeld,
  typeLabel,
  typeOptions,
  toCreateRequest,
  keyManagerHandle,
  keyManagerFormSchema,
  toUpdateRequest,
  validateKeyManagerForm,
  type KeyManagerFormValues,
} from "./keyManagerForm";

const GRANTS = [
  { value: "authorization_code", label: "Authorization code" },
  { value: "client_credentials", label: "Client credentials" },
];

const TYPES: KeyManagerConfiguration[] = [
  { type: "custom", displayName: "Custom", grantTypes: GRANTS },
  { type: "thunderid", displayName: "ThunderID", grantTypes: GRANTS },
  { type: "asgardeo", displayName: "Asgardeo", grantTypes: GRANTS },
];

const registeringKeyManager: KeyManager = {
  name: "asgardeo-prod",
  displayName: "Asgardeo",
  description: "Production apps",
  type: "asgardeo",
  tokenEndpoint: "https://idp.example.com/oauth2/token",
  authorizationEndpoint: "https://idp.example.com/oauth2/authorize",
  keyProperties: [],
  provisioning: {
    registrationEndpoint: "https://idp.example.com/dcr/register",
    auth: { method: "client_credentials", clientId: "provisioner", scopes: ["internal_dcr_create"] },
    supportedGrantTypes: ["client_credentials"],
  },
  credentialStored: true,
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

const provisionKeyManager: KeyManager = {
  name: "manual",
  displayName: "Manual",
  type: "provision",
  tokenEndpoint: "https://idp.example.com/oauth2/token",
  credentialStored: false,
  keyProperties: [],
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

/** A filled-in add form for a platform-managed key manager. */
const newForm = (patch: Partial<KeyManagerFormValues> = {}): KeyManagerFormValues => ({
  ...initialValues(TYPES),
  displayName: " Corporate ",
  tokenEndpoint: " https://idp.example.com/oauth2/token ",
  registrationEndpoint: "https://idp.example.com/dcr/register",
  clientId: "provisioner",
  clientSecret: "s3cret",
  ...patch,
});

describe("types", () => {
  it("offers the types Custom last, defaulting to ThunderID", () => {
    expect(typeOptions(TYPES).map((p) => p.type)).toEqual(["thunderid", "asgardeo", "custom"]);
    expect(defaultType(TYPES)).toBe("thunderid");
    expect(defaultType(TYPES.filter((p) => p.type !== "thunderid"))).toBe("asgardeo");
    expect(defaultType([])).toBe("");
  });

  it("labels types, provision included", () => {
    expect(typeLabel("asgardeo", TYPES)).toBe("Asgardeo");
    expect(typeLabel("provision", TYPES)).toBe("Identity server managed");
    expect(typeLabel("unknown", TYPES)).toBe("unknown");
    expect(typeLabel(undefined, TYPES)).toBe("");
  });
});

describe("initialValues", () => {
  it("starts a new form platform managed, on ThunderID", () => {
    expect(initialValues(TYPES)).toMatchObject({ managedBy: "platform-managed", type: "thunderid" });
  });

  it("fills an edit form from the stored key manager but never its secrets", () => {
    const values = initialValues(TYPES, registeringKeyManager);
    expect(values).toMatchObject({
      displayName: "Asgardeo",
      description: "Production apps",
      managedBy: "platform-managed",
      type: "asgardeo",
      authorizationEndpoint: "https://idp.example.com/oauth2/authorize",
      supportedGrantTypes: ["client_credentials"],
      authMethod: "client_credentials",
      clientId: "provisioner",
      scopes: ["internal_dcr_create"],
    });
    expect([values.clientSecret, values.password, values.apiKey]).toEqual(["", "", ""]);
    expect(initialValues(TYPES, provisionKeyManager)).toMatchObject({ managedBy: "externally-managed", type: "" });
  });
});

describe("toCreateRequest", () => {
  it("sends the type and provisioning when platform managed", () => {
    const body = toCreateRequest(
      newForm({
        scopes: ["a", "b"],
        resource: "https://idp.example.com/api",
        description: " EU apps ",
        authorizationEndpoint: " https://idp.example.com/oauth2/authorize ",
        restrictGrantTypes: true,
        supportedGrantTypes: ["client_credentials"],
      }),
    );
    expect(body).toEqual({
      name: "corporate",
      displayName: "Corporate",
      description: "EU apps",
      type: "thunderid",
      tokenEndpoint: "https://idp.example.com/oauth2/token",
      authorizationEndpoint: "https://idp.example.com/oauth2/authorize",
      provisioning: {
        registrationEndpoint: "https://idp.example.com/dcr/register",
        supportedGrantTypes: ["client_credentials"],
        auth: {
          method: "client_credentials",
          clientId: "provisioner",
          clientSecret: "s3cret",
          scopes: ["a", "b"],
          resource: "https://idp.example.com/api",
        },
      },
    });
  });

  it("sends the provision type and no provisioning when managed in the identity server", () => {
    const body = toCreateRequest(newForm({ managedBy: "externally-managed" }));
    expect(body).toEqual({
      name: "corporate",
      displayName: "Corporate",
      type: "provision",
      tokenEndpoint: "https://idp.example.com/oauth2/token",
    });
  });

  it("sends how gateways trust its tokens, whoever manages its clients", () => {
    const trust = {
      issuer: " https://idp.example.com ",
      jwksUri: " https://idp.example.com/jwks ",
      jwksSkipTlsVerify: true,
    };
    for (const managedBy of ["platform-managed", "externally-managed"] as const) {
      expect(toCreateRequest(newForm({ managedBy, ...trust }))).toMatchObject({
        issuer: "https://idp.example.com",
        jwksUri: "https://idp.example.com/jwks",
        jwksSkipTlsVerify: true,
      });
    }
    // Skipping TLS verification is about the JWKS fetch, so it goes with the JWKS URI.
    const bare = toCreateRequest(newForm({ jwksSkipTlsVerify: true }));
    expect(bare.issuer).toBeUndefined();
    expect(bare.jwksUri).toBeUndefined();
    expect(bare.jwksSkipTlsVerify).toBeUndefined();
  });

  it("allows every grant when none is ticked", () => {
    expect(toCreateRequest(newForm()).provisioning?.supportedGrantTypes).toBeUndefined();
  });

  it("sends only the selected authentication method's fields", () => {
    const basic = toCreateRequest(
      newForm({ authMethod: "basic", username: " admin ", password: "pw", apiKey: "stray" }),
    );
    expect(basic.provisioning?.auth).toEqual({ method: "basic", username: "admin", password: "pw" });

    const apiKey = toCreateRequest(newForm({ authMethod: "api_key", apiKey: "k", scheme: "Bearer" }));
    expect(apiKey.provisioning?.auth).toEqual({ method: "api_key", scheme: "Bearer", apiKey: "k" });
  });
});

describe("keyManagerHandle", () => {
  it("derives the handle from the name", () => {
    expect(keyManagerHandle("  Asgardeo (EU) prod ")).toBe("asgardeo-eu-prod");
    expect(keyManagerHandle("!!!")).toMatch(/^key-manager-[a-z0-9]+$/);
    expect(keyManagerHandle("Discover")).toBe("discover-km");
    expect(keyManagerHandle("Discover prod")).toBe("discover-prod");
  });
});

describe("toUpdateRequest", () => {
  it("keeps a provision key manager's authorization endpoint, which the form does not show", () => {
    const stored = {
      ...provisionKeyManager,
      authorizationEndpoint: "https://idp.example.com/authorize",
    };
    const values = { ...initialValues(TYPES, stored), description: "Edited" };
    const body = toUpdateRequest(values, stored);
    expect(body.authorizationEndpoint).toBe("https://idp.example.com/authorize");
    const none = toUpdateRequest(values, provisionKeyManager);
    expect(none.authorizationEndpoint).toBeUndefined();
  });

  it("restates the stored type, and leaves out a blank secret", () => {
    const values = { ...initialValues(TYPES, registeringKeyManager), displayName: "Asgardeo EU" };
    const body = toUpdateRequest({ ...values, type: "custom", managedBy: "externally-managed" }, registeringKeyManager);
    expect(body).toEqual({
      name: "asgardeo-prod",
      displayName: "Asgardeo EU",
      description: "Production apps",
      type: "asgardeo",
      tokenEndpoint: "https://idp.example.com/oauth2/token",
      authorizationEndpoint: "https://idp.example.com/oauth2/authorize",
      provisioning: {
        registrationEndpoint: "https://idp.example.com/dcr/register",
        supportedGrantTypes: ["client_credentials"],
        auth: {
          method: "client_credentials",
          clientId: "provisioner",
          scopes: ["internal_dcr_create"],
        },
      },
    });
  });

  it("sends a newly typed secret", () => {
    const values = { ...initialValues(TYPES, registeringKeyManager), clientSecret: "rotated" };
    expect(toUpdateRequest(values, registeringKeyManager).provisioning?.auth.clientSecret).toBe("rotated");
  });

  it("sends a secret exactly as typed, spaces included", () => {
    const values = { ...initialValues(TYPES, registeringKeyManager), clientSecret: " rotated " };
    expect(toUpdateRequest(values, registeringKeyManager).provisioning?.auth.clientSecret).toBe(" rotated ");
  });

  it("never sends provisioning for a provision key manager", () => {
    const values = { ...initialValues(TYPES, provisionKeyManager), registrationEndpoint: "https://x" };
    expect(toUpdateRequest(values, provisionKeyManager)).toEqual({
      name: "manual",
      displayName: "Manual",
      type: "provision",
      tokenEndpoint: "https://idp.example.com/oauth2/token",
    });
  });
});

describe("validation", () => {
  it("needs a name and an http(s) token endpoint", () => {
    const errors = validateKeyManagerForm({
      ...newForm({ managedBy: "externally-managed" }),
      displayName: " ",
      tokenEndpoint: "ftp://idp.example.com",
    });
    expect(errors).toEqual({
      displayName: "Name is required",
      tokenEndpoint: "URL must use http or https",
    });
  });

  it("checks an authorization endpoint only when one is given", () => {
    expect(validateKeyManagerForm(newForm({ authorizationEndpoint: "" }))).toEqual({});
    expect(validateKeyManagerForm(newForm({ authorizationEndpoint: "ftp://x" }))).toEqual({
      authorizationEndpoint: "URL must use http or https",
    });
  });

  it("checks a JWKS URI only when one is given, and bounds the issuer", () => {
    const external = newForm({ managedBy: "externally-managed" });
    expect(validateKeyManagerForm({ ...external, jwksUri: "" })).toEqual({});
    expect(validateKeyManagerForm({ ...external, jwksUri: "ftp://x" })).toEqual({
      jwksUri: "URL must use http or https",
    });
    expect(validateKeyManagerForm({ ...external, issuer: "agent-manager" })).toEqual({});
    expect(validateKeyManagerForm({ ...external, issuer: "é".repeat(2049) })).toEqual({
      issuer: "Issuer must be at most 2048 characters",
    });
  });

  it("checks the type and registration fields only when managed in the platform", () => {
    const blank = { ...newForm(), type: "", registrationEndpoint: "", clientId: "", clientSecret: "" };
    expect(validateKeyManagerForm({ ...blank, managedBy: "externally-managed" })).toEqual({});
    expect(Object.keys(validateKeyManagerForm(blank)).sort()).toEqual([
      "clientId",
      "clientSecret",
      "registrationEndpoint",
      "type",
    ]);
  });

  it("needs each method's own credential", () => {
    expect(validateKeyManagerForm(newForm({ authMethod: "basic" }))).toEqual({
      username: "Username is required to let the platform register OAuth2 clients.",
      password: "Password is required",
    });
    expect(validateKeyManagerForm(newForm({ authMethod: "api_key" }))).toEqual({
      apiKey: "API key is required",
    });
  });

  it("lets a stored secret be left blank only while the method is unchanged", () => {
    const stored = registeringKeyManager;
    const values = initialValues(TYPES, registeringKeyManager);
    expect(isSecretHeld(stored, "client_credentials")).toBe(true);
    expect(validateKeyManagerForm(values, stored)).toEqual({});

    const switched = { ...values, authMethod: "basic" as const, username: "admin" };
    expect(isSecretHeld(stored, "basic")).toBe(false);
    expect(validateKeyManagerForm(switched, stored)).toEqual({ password: "Password is required" });
  });

  it("needs the secret again once an endpoint it reaches moves to another server", () => {
    const stored = registeringKeyManager;
    const values = initialValues(TYPES, registeringKeyManager);
    const moved = (patch: Partial<typeof values>) =>
      credentialEndpointMoved(stored, { ...values, ...patch });
    expect(moved({})).toBe(false);
    expect(moved({ tokenEndpoint: "https://idp.example.com:443/oauth2/v2/token" })).toBe(false);
    expect(moved({ registrationEndpoint: "https://idp.example.com/dcr" })).toBe(false);
    expect(moved({ tokenEndpoint: "https://elsewhere.example.com/token" })).toBe(true);
    expect(moved({ registrationEndpoint: "https://elsewhere.example.com/register" })).toBe(true);
    // A password or an API key goes only to the registration endpoint.
    expect(
      moved({ authMethod: "basic", tokenEndpoint: "https://elsewhere.example.com/token" }),
    ).toBe(false);
    expect(
      validateKeyManagerForm({ ...values, tokenEndpoint: "https://elsewhere.example.com/token" }, stored),
    ).toEqual({ clientSecret: "Client secret is required" });
  });

  it("asks for a grant type when only some are allowed", () => {
    const some = newForm({ restrictGrantTypes: true, supportedGrantTypes: [] });
    expect(validateKeyManagerForm(some)).toEqual({
      supportedGrantTypes: "Choose at least one grant type, or allow all of them.",
    });
    expect(validateKeyManagerForm({ ...some, restrictGrantTypes: false })).toEqual({});
    // Allowing all sends no list, whatever was ticked before.
    const ticked = newForm({ restrictGrantTypes: false, supportedGrantTypes: ["password"] });
    const all = toCreateRequest(ticked);
    expect(all.provisioning?.supportedGrantTypes).toBeUndefined();
  });

  it("holds a stored password or API key for its own method", () => {
    const withAuth = (auth: NonNullable<KeyManager["provisioning"]>["auth"], credentialStored = true) => ({
      ...registeringKeyManager,
      provisioning: { ...registeringKeyManager.provisioning!, auth },
      credentialStored,
    });
    expect(isSecretHeld(withAuth({ method: "basic", username: "admin" }), "basic")).toBe(true);
    expect(isSecretHeld(withAuth({ method: "basic", username: "admin" }, false), "basic")).toBe(false);
    expect(isSecretHeld(withAuth({ method: "api_key" }), "api_key")).toBe(true);
    expect(isSecretHeld(undefined, "api_key")).toBe(false);
  });

  it("bounds the name in characters, as the service does", () => {
    expect(validateKeyManagerForm(newForm({ displayName: "n".repeat(255) })).displayName).toBeUndefined();
    expect(validateKeyManagerForm(newForm({ displayName: "é".repeat(255) })).displayName).toBeUndefined();
    expect(validateKeyManagerForm(newForm({ displayName: "😀".repeat(255) })).displayName).toBeUndefined();
    expect(validateKeyManagerForm(newForm({ displayName: "名".repeat(256) })).displayName).toBe(
      "Name must be at most 255 characters",
    );
  });

  it("bounds the description", () => {
    expect(validateKeyManagerForm(newForm({ description: "d".repeat(1025) }))).toEqual({
      description: "Description must be at most 1024 characters",
    });
  });

  it("reports the same errors through the zod schema, by field", () => {
    const result = keyManagerFormSchema().safeParse(newForm({ clientId: "" }));
    expect(result.success).toBe(false);
    expect(result.error?.issues.map((i) => [i.path[0], i.message])).toEqual([
      ["clientId", "Client ID is required to let the platform register OAuth2 clients."],
    ]);
  });
});

describe("discovery", () => {
  it("fills only the endpoints the document declared", () => {
    const { patch, filled } = discoveredEndpoints(
      {
        tokenEndpoint: "https://idp/token",
        authorizationEndpoint: "https://idp/authorize",
        registrationEndpoint: "https://idp/register",
      },
      "platform-managed",
    );
    expect(patch).toEqual({
      tokenEndpoint: "https://idp/token",
      authorizationEndpoint: "https://idp/authorize",
      registrationEndpoint: "https://idp/register",
    });
    expect(filled).toEqual(["token endpoint", "authorization endpoint", "registration endpoint"]);
  });

  it("fills the issuer and JWKS URI whoever manages the clients", () => {
    const found = { issuer: "https://idp", jwksUri: "https://idp/jwks" };
    for (const managedBy of ["platform-managed", "externally-managed"] as const) {
      const { patch, filled } = discoveredEndpoints(found, managedBy);
      expect(patch).toEqual({ issuer: "https://idp", jwksUri: "https://idp/jwks" });
      expect(filled).toEqual(["issuer", "JWKS URI"]);
    }
  });

  it("names only the endpoints the form shows", () => {
    const found = { tokenEndpoint: "https://idp/token", registrationEndpoint: "https://idp/register" };
    expect(discoveredEndpoints(found, "platform-managed").filled).toEqual([
      "token endpoint",
      "registration endpoint",
    ]);
    expect(discoveredEndpoints(found, "externally-managed").filled).toEqual(["token endpoint"]);
    expect(
      discoveredEndpoints({ registrationEndpoint: "https://idp/register" }, "externally-managed").filled,
    ).toEqual([]);
  });

  it("leaves the endpoints the user typed meanwhile", () => {
    const found = { tokenEndpoint: "https://idp/token", registrationEndpoint: "https://idp/register" };
    const { patch, filled } = discoveredEndpoints(found, "platform-managed", new Set(["tokenEndpoint"]));
    expect(patch).toEqual({ registrationEndpoint: "https://idp/register" });
    expect(filled).toEqual(["registration endpoint"]);
  });

  it("clears what an earlier discovery filled in and this one leaves out, but not what was typed", () => {
    const previous = {
      tokenEndpoint: "https://a/token",
      registrationEndpoint: "https://a/register",
      authorizationEndpoint: "https://a/authorize",
    };
    const current = { ...previous, authorizationEndpoint: "https://mine/authorize" };
    const { patch, filled, cleared } = discoveredEndpoints(
      { tokenEndpoint: "https://b/token" },
      "platform-managed",
      new Set(),
      previous,
      current,
    );
    expect(patch).toEqual({ tokenEndpoint: "https://b/token", registrationEndpoint: "" });
    expect(filled).toEqual(["token endpoint"]);
    expect(cleared).toEqual(["registration endpoint"]);
  });
});
