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
import type { IdentityProvider, IdentityProviderConfiguration } from "@agent-management-platform/types";
import {
  agentIdClaimsError,
  defaultType,
  discoveredEndpoints,
  initialValues,
  credentialEndpointMoved,
  isSecretHeld,
  typeLabel,
  typeOptions,
  toCreateRequest,
  identityProviderHandle,
  identityProviderFormSchema,
  toUpdateRequest,
  validateIdentityProviderForm,
  type IdentityProviderFormValues,
} from "./identityProviderForm";

const GRANTS = [
  { value: "authorization_code", label: "Authorization code" },
  { value: "client_credentials", label: "Client credentials" },
];

const TYPES: IdentityProviderConfiguration[] = [
  { type: "custom", displayName: "Custom", grantTypes: GRANTS },
  { type: "thunderid", displayName: "ThunderID", grantTypes: GRANTS },
  { type: "asgardeo", displayName: "Asgardeo", grantTypes: GRANTS },
];

const registeringIdentityProvider: IdentityProvider = {
  id: "asgardeo-prod",
  displayName: "Asgardeo",
  description: "Production apps",
  type: "asgardeo",
  tokenEndpoint: "https://idp.example.com/oauth2/token",
  authorizationEndpoint: "https://idp.example.com/oauth2/authorize",
  keyProperties: [],
  provisioning: {
    registrationEndpoint: "https://idp.example.com/dcr/register",
    authMethod: "client_credentials",
    clientId: "provisioner",
    scopes: ["internal_dcr_create"],
    supportedGrantTypes: ["client_credentials"],
    hasClientSecret: true,
    hasPassword: false,
    hasApiKey: false,
  },
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

const provisionIdentityProvider: IdentityProvider = {
  id: "manual",
  displayName: "Manual",
  type: "provision",
  tokenEndpoint: "https://idp.example.com/oauth2/token",
  keyProperties: [],
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

/** A filled-in add form for a platform-managed identity provider. */
const newForm = (patch: Partial<IdentityProviderFormValues> = {}): IdentityProviderFormValues => ({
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

  it("fills an edit form from the stored identity provider but never its secrets", () => {
    const values = initialValues(TYPES, registeringIdentityProvider);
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
    expect(initialValues(TYPES, provisionIdentityProvider)).toMatchObject({ managedBy: "externally-managed", type: "" });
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
      id: "corporate",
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
      id: "corporate",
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

  it("sends agentId only when enabled, whoever manages its clients", () => {
    const agentId = {
      agentIdEnabled: true,
      agentIdClaims: ["oid", "tid"],
      issuer: "https://login.example.com/t/v2.0",
    };
    for (const managedBy of ["platform-managed", "externally-managed"] as const) {
      expect(toCreateRequest(newForm({ managedBy, ...agentId })).agentId).toEqual({
        enabled: true,
        claims: ["oid", "tid"],
      });
    }
    // Claims typed and then switched off are not sent, so the provider is not used for agents.
    expect(toCreateRequest(newForm({ ...agentId, agentIdEnabled: false })).agentId).toBeUndefined();
    expect(toCreateRequest(newForm()).agentId).toBeUndefined();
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

describe("identityProviderHandle", () => {
  it("derives the handle from the name", () => {
    expect(identityProviderHandle("  Asgardeo (EU) prod ")).toBe("asgardeo-eu-prod");
    expect(identityProviderHandle("!!!")).toMatch(/^identity-provider-[a-z0-9]+$/);
    expect(identityProviderHandle("Discover")).toBe("discover-idp");
    expect(identityProviderHandle("Discover prod")).toBe("discover-prod");
  });
});

describe("toUpdateRequest", () => {
  it("keeps a provision identity provider's authorization endpoint, which the form does not show", () => {
    const stored = {
      ...provisionIdentityProvider,
      authorizationEndpoint: "https://idp.example.com/authorize",
    };
    const values = { ...initialValues(TYPES, stored), description: "Edited" };
    const body = toUpdateRequest(values, stored);
    expect(body.authorizationEndpoint).toBe("https://idp.example.com/authorize");
    const none = toUpdateRequest(values, provisionIdentityProvider);
    expect(none.authorizationEndpoint).toBeUndefined();
  });

  it("restates the stored type, and leaves out a blank secret", () => {
    const values = { ...initialValues(TYPES, registeringIdentityProvider), displayName: "Asgardeo EU" };
    const body = toUpdateRequest({ ...values, type: "custom", managedBy: "externally-managed" }, registeringIdentityProvider);
    expect(body).toEqual({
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
    const values = { ...initialValues(TYPES, registeringIdentityProvider), clientSecret: "rotated" };
    expect(toUpdateRequest(values, registeringIdentityProvider).provisioning?.auth.clientSecret).toBe("rotated");
  });

  it("sends a secret exactly as typed, spaces included", () => {
    const values = { ...initialValues(TYPES, registeringIdentityProvider), clientSecret: " rotated " };
    expect(toUpdateRequest(values, registeringIdentityProvider).provisioning?.auth.clientSecret).toBe(" rotated ");
  });

  it("never sends provisioning for a provision identity provider", () => {
    const values = { ...initialValues(TYPES, provisionIdentityProvider), registrationEndpoint: "https://x" };
    expect(toUpdateRequest(values, provisionIdentityProvider)).toEqual({
      displayName: "Manual",
      type: "provision",
      tokenEndpoint: "https://idp.example.com/oauth2/token",
    });
  });
});

describe("agent identity", () => {
  const entra: IdentityProvider = {
    ...provisionIdentityProvider,
    issuer: "https://login.example.com/t/v2.0",
    agentId: { enabled: true, claims: ["oid", "tid"] },
  };

  it("starts off, and fills an edit form from what is stored", () => {
    expect(initialValues(TYPES)).toMatchObject({ agentIdEnabled: false, agentIdClaims: [] });
    expect(initialValues(TYPES, provisionIdentityProvider)).toMatchObject({
      agentIdEnabled: false,
      agentIdClaims: [],
    });
    expect(initialValues(TYPES, entra)).toMatchObject({
      agentIdEnabled: true,
      agentIdClaims: ["oid", "tid"],
    });
  });

  it("round-trips through an update, and turns off by leaving agentId out", () => {
    const form = initialValues(TYPES, entra);
    expect(toUpdateRequest(form, entra).agentId).toEqual({ enabled: true, claims: ["oid", "tid"] });
    expect(toUpdateRequest({ ...form, agentIdEnabled: false }, entra).agentId).toBeUndefined();
  });

  it("needs an issuer and valid claim names once enabled", () => {
    const external = newForm({ managedBy: "externally-managed" });
    expect(validateIdentityProviderForm({ ...external, agentIdClaims: [] })).toEqual({});
    const enabled = { ...external, agentIdEnabled: true };
    expect(validateIdentityProviderForm({ ...enabled, agentIdClaims: ["oid"] })).toEqual({
      issuer: "Issuer is required to use this identity provider for agent identity",
    });
    const withIssuer = { ...enabled, issuer: "https://login.example.com/t/v2.0" };
    expect(validateIdentityProviderForm({ ...withIssuer, agentIdClaims: ["oid", "tid"] })).toEqual({});
    expect(validateIdentityProviderForm({ ...withIssuer, agentIdClaims: [] })).toEqual({
      agentIdClaims: "Add at least one claim that identifies an agent, such as oid",
    });
  });

  it("holds the issuer to the agent identity rules once enabled", () => {
    const enabled = newForm({
      managedBy: "externally-managed", agentIdEnabled: true, agentIdClaims: ["oid"],
    });
    const errorFor = (issuer: string) =>
      validateIdentityProviderForm({ ...enabled, issuer }).issuer;
    expect(errorFor("https://login.example.com/t/v2.0")).toBeUndefined();
    for (const issuer of [
      "http://login.example.com",
      "https://user@login.example.com",
      "https://login.example.com?tenant=a",
      "https://login.example.com#x",
      "https://login.example.com/a b",
      "https://login.example.com/" + "é".repeat(300),
    ]) {
      expect(errorFor(issuer), issuer).toMatch(/must be an https URL/);
    }
    // Without agent identity the looser issuer rule stays, so an existing provider still saves.
    expect(
      validateIdentityProviderForm({ ...enabled, agentIdEnabled: false, issuer: "agent-manager" }),
    ).toEqual({});
  });

  it("checks claim names as the service does", () => {
    expect(agentIdClaimsError(["oid", "tid"])).toBeUndefined();
    expect(agentIdClaimsError(["https://x/claim", "a.b:c_d-e"])).toBeUndefined();
    expect(agentIdClaimsError([])).toMatch(/at least one/);
    expect(agentIdClaimsError(Array.from({ length: 11 }, (_, i) => `c${i}`))).toMatch(/at most 10/);
    expect(agentIdClaimsError(["oid tid"])).toMatch(/not a valid claim name/);
    expect(agentIdClaimsError(["x".repeat(101)])).toMatch(/not a valid claim name/);
    expect(agentIdClaimsError(["Scope"])).toMatch(/Scope claim cannot identify an agent/);
    expect(agentIdClaimsError(["exp"])).toMatch(/exp claim cannot identify an agent/);
  });
});

describe("validation", () => {
  it("needs a name and an http(s) token endpoint", () => {
    const errors = validateIdentityProviderForm({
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
    expect(validateIdentityProviderForm(newForm({ authorizationEndpoint: "" }))).toEqual({});
    expect(validateIdentityProviderForm(newForm({ authorizationEndpoint: "ftp://x" }))).toEqual({
      authorizationEndpoint: "URL must use http or https",
    });
  });

  it("checks a JWKS URI only when one is given, and bounds the issuer", () => {
    const external = newForm({ managedBy: "externally-managed" });
    expect(validateIdentityProviderForm({ ...external, jwksUri: "" })).toEqual({});
    expect(validateIdentityProviderForm({ ...external, jwksUri: "ftp://x" })).toEqual({
      jwksUri: "URL must use http or https",
    });
    expect(validateIdentityProviderForm({ ...external, issuer: "agent-manager" })).toEqual({});
    expect(validateIdentityProviderForm({ ...external, issuer: "é".repeat(2049) })).toEqual({
      issuer: "Issuer must be at most 2048 characters",
    });
  });

  it("checks the type and registration fields only when managed in the platform", () => {
    const blank = { ...newForm(), type: "", registrationEndpoint: "", clientId: "", clientSecret: "" };
    expect(validateIdentityProviderForm({ ...blank, managedBy: "externally-managed" })).toEqual({});
    expect(Object.keys(validateIdentityProviderForm(blank)).sort()).toEqual([
      "clientId",
      "clientSecret",
      "registrationEndpoint",
      "type",
    ]);
  });

  it("needs each method's own credential", () => {
    expect(validateIdentityProviderForm(newForm({ authMethod: "basic" }))).toEqual({
      username: "Username is required to let the platform register OAuth2 clients.",
      password: "Password is required",
    });
    expect(validateIdentityProviderForm(newForm({ authMethod: "api_key" }))).toEqual({
      apiKey: "API key is required",
    });
  });

  it("lets a stored secret be left blank only while the method is unchanged", () => {
    const stored = registeringIdentityProvider.provisioning;
    const values = initialValues(TYPES, registeringIdentityProvider);
    expect(isSecretHeld(stored, "client_credentials")).toBe(true);
    expect(validateIdentityProviderForm(values, stored)).toEqual({});

    const switched = { ...values, authMethod: "basic" as const, username: "admin" };
    expect(isSecretHeld(stored, "basic")).toBe(false);
    expect(validateIdentityProviderForm(switched, stored)).toEqual({ password: "Password is required" });
  });

  it("needs the secret again once an endpoint it reaches moves to another server", () => {
    const stored = registeringIdentityProvider.provisioning;
    const token = registeringIdentityProvider.tokenEndpoint;
    const values = initialValues(TYPES, registeringIdentityProvider);
    const moved = (patch: Partial<typeof values>) =>
      credentialEndpointMoved(stored, token, { ...values, ...patch });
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
      validateIdentityProviderForm({ ...values, tokenEndpoint: "https://elsewhere.example.com/token" }, stored, token),
    ).toEqual({ clientSecret: "Client secret is required" });
  });

  it("asks for a grant type when only some are allowed", () => {
    const some = newForm({ restrictGrantTypes: true, supportedGrantTypes: [] });
    expect(validateIdentityProviderForm(some)).toEqual({
      supportedGrantTypes: "Choose at least one grant type, or allow all of them.",
    });
    expect(validateIdentityProviderForm({ ...some, restrictGrantTypes: false })).toEqual({});
    // Allowing all sends no list, whatever was ticked before.
    const ticked = newForm({ restrictGrantTypes: false, supportedGrantTypes: ["password"] });
    const all = toCreateRequest(ticked);
    expect(all.provisioning?.supportedGrantTypes).toBeUndefined();
  });

  it("holds a stored password or API key for its own method", () => {
    const base = registeringIdentityProvider.provisioning!;
    expect(isSecretHeld({ ...base, authMethod: "basic", hasPassword: true }, "basic")).toBe(true);
    expect(isSecretHeld({ ...base, authMethod: "basic", hasPassword: false }, "basic")).toBe(false);
    expect(isSecretHeld({ ...base, authMethod: "api_key", hasApiKey: true }, "api_key")).toBe(true);
    expect(isSecretHeld(undefined, "api_key")).toBe(false);
  });

  it("bounds the name in characters, as the service does", () => {
    expect(validateIdentityProviderForm(newForm({ displayName: "n".repeat(255) })).displayName).toBeUndefined();
    expect(validateIdentityProviderForm(newForm({ displayName: "é".repeat(255) })).displayName).toBeUndefined();
    expect(validateIdentityProviderForm(newForm({ displayName: "😀".repeat(255) })).displayName).toBeUndefined();
    expect(validateIdentityProviderForm(newForm({ displayName: "名".repeat(256) })).displayName).toBe(
      "Name must be at most 255 characters",
    );
  });

  it("bounds the description", () => {
    expect(validateIdentityProviderForm(newForm({ description: "d".repeat(1025) }))).toEqual({
      description: "Description must be at most 1024 characters",
    });
  });

  it("reports the same errors through the zod schema, by field", () => {
    const result = identityProviderFormSchema().safeParse(newForm({ clientId: "" }));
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
