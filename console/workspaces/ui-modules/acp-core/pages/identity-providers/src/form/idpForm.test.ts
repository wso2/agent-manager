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
import type { Idp, IdpConfiguration } from "@agent-management-platform/types";
import {
  defaultProvider,
  discoveredEndpoints,
  initialValues,
  credentialEndpointMoved,
  isSecretHeld,
  providerLabel,
  providerOptions,
  toCreateRequest,
  idpHandle,
  idpFormSchema,
  toUpdateRequest,
  validateIdpForm,
  type IdpFormValues,
} from "./idpForm";

const GRANTS = [
  { value: "authorization_code", label: "Authorization code" },
  { value: "client_credentials", label: "Client credentials" },
];

const PROVIDERS: IdpConfiguration[] = [
  { type: "custom", displayName: "Custom", grantTypes: GRANTS },
  { type: "thunderid", displayName: "ThunderID", grantTypes: GRANTS },
  { type: "asgardeo", displayName: "Asgardeo", grantTypes: GRANTS },
];

const platformIdp: Idp = {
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

const externalIdp: Idp = {
  id: "manual",
  displayName: "Manual",
  type: "provision",
  tokenEndpoint: "https://idp.example.com/oauth2/token",
  keyProperties: [],
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

/** A filled-in add form for a platform-managed identity provider. */
const newForm = (patch: Partial<IdpFormValues> = {}): IdpFormValues => ({
  ...initialValues(PROVIDERS),
  displayName: " Corporate ",
  tokenEndpoint: " https://idp.example.com/oauth2/token ",
  registrationEndpoint: "https://idp.example.com/dcr/register",
  clientId: "provisioner",
  clientSecret: "s3cret",
  ...patch,
});

describe("providers and types", () => {
  it("offers the providers Custom last, defaulting to ThunderID", () => {
    expect(providerOptions(PROVIDERS).map((p) => p.type)).toEqual(["thunderid", "asgardeo", "custom"]);
    expect(defaultProvider(PROVIDERS)).toBe("thunderid");
    expect(defaultProvider(PROVIDERS.filter((p) => p.type !== "thunderid"))).toBe("asgardeo");
    expect(defaultProvider([])).toBe("");
  });

  it("labels types, provision included", () => {
    expect(providerLabel("asgardeo", PROVIDERS)).toBe("Asgardeo");
    expect(providerLabel("provision", PROVIDERS)).toBe("Identity server managed");
    expect(providerLabel("unknown", PROVIDERS)).toBe("unknown");
    expect(providerLabel(undefined, PROVIDERS)).toBe("");
  });
});

describe("initialValues", () => {
  it("starts a new form platform managed, on ThunderID", () => {
    expect(initialValues(PROVIDERS)).toMatchObject({ managedBy: "platform-managed", type: "thunderid" });
  });

  it("fills an edit form from the stored identity provider but never its secrets", () => {
    const values = initialValues(PROVIDERS, platformIdp);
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
    expect(initialValues(PROVIDERS, externalIdp)).toMatchObject({ managedBy: "externally-managed", type: "" });
  });
});

describe("toCreateRequest", () => {
  it("sends the provider and provisioning when platform managed", () => {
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

describe("idpHandle", () => {
  it("derives the handle from the name", () => {
    expect(idpHandle("  Asgardeo (EU) prod ")).toBe("asgardeo-eu-prod");
    expect(idpHandle("!!!")).toMatch(/^identity-provider-[a-z0-9]+$/);
    expect(idpHandle("Discover")).toBe("discover-idp");
    expect(idpHandle("Discover prod")).toBe("discover-prod");
  });
});

describe("toUpdateRequest", () => {
  it("restates the stored type, and leaves out a blank secret", () => {
    const values = { ...initialValues(PROVIDERS, platformIdp), displayName: "Asgardeo EU" };
    const body = toUpdateRequest({ ...values, type: "custom", managedBy: "externally-managed" }, platformIdp);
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
    const values = { ...initialValues(PROVIDERS, platformIdp), clientSecret: "rotated" };
    expect(toUpdateRequest(values, platformIdp).provisioning?.auth.clientSecret).toBe("rotated");
  });

  it("sends a secret exactly as typed, spaces included", () => {
    const values = { ...initialValues(PROVIDERS, platformIdp), clientSecret: " rotated " };
    expect(toUpdateRequest(values, platformIdp).provisioning?.auth.clientSecret).toBe(" rotated ");
  });

  it("never sends provisioning for a provision identity provider", () => {
    const values = { ...initialValues(PROVIDERS, externalIdp), registrationEndpoint: "https://x" };
    expect(toUpdateRequest(values, externalIdp)).toEqual({
      displayName: "Manual",
      type: "provision",
      tokenEndpoint: "https://idp.example.com/oauth2/token",
    });
  });
});

describe("validation", () => {
  it("needs a name and an http(s) token endpoint", () => {
    const errors = validateIdpForm({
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
    expect(validateIdpForm(newForm({ authorizationEndpoint: "" }))).toEqual({});
    expect(validateIdpForm(newForm({ authorizationEndpoint: "ftp://x" }))).toEqual({
      authorizationEndpoint: "URL must use http or https",
    });
  });

  it("checks the type and registration fields only when managed in the platform", () => {
    const blank = { ...newForm(), type: "", registrationEndpoint: "", clientId: "", clientSecret: "" };
    expect(validateIdpForm({ ...blank, managedBy: "externally-managed" })).toEqual({});
    expect(Object.keys(validateIdpForm(blank)).sort()).toEqual([
      "clientId",
      "clientSecret",
      "registrationEndpoint",
      "type",
    ]);
  });

  it("needs each method's own credential", () => {
    expect(validateIdpForm(newForm({ authMethod: "basic" }))).toEqual({
      username: "Username is required to let the platform register OAuth2 clients.",
      password: "Password is required",
    });
    expect(validateIdpForm(newForm({ authMethod: "api_key" }))).toEqual({
      apiKey: "API key is required",
    });
  });

  it("lets a stored secret be left blank only while the method is unchanged", () => {
    const stored = platformIdp.provisioning;
    const values = initialValues(PROVIDERS, platformIdp);
    expect(isSecretHeld(stored, "client_credentials")).toBe(true);
    expect(validateIdpForm(values, stored)).toEqual({});

    const switched = { ...values, authMethod: "basic" as const, username: "admin" };
    expect(isSecretHeld(stored, "basic")).toBe(false);
    expect(validateIdpForm(switched, stored)).toEqual({ password: "Password is required" });
  });

  it("needs the secret again once an endpoint it reaches moves to another server", () => {
    const stored = platformIdp.provisioning;
    const token = platformIdp.tokenEndpoint;
    const values = initialValues(PROVIDERS, platformIdp);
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
      validateIdpForm({ ...values, tokenEndpoint: "https://elsewhere.example.com/token" }, stored, token),
    ).toEqual({ clientSecret: "Client secret is required" });
  });

  it("asks for a grant type when only some are allowed", () => {
    const some = newForm({ restrictGrantTypes: true, supportedGrantTypes: [] });
    expect(validateIdpForm(some)).toEqual({
      supportedGrantTypes: "Choose at least one grant type, or allow all of them.",
    });
    expect(validateIdpForm({ ...some, restrictGrantTypes: false })).toEqual({});
    // Allowing all sends no list, whatever was ticked before.
    const ticked = newForm({ restrictGrantTypes: false, supportedGrantTypes: ["password"] });
    const all = toCreateRequest(ticked);
    expect(all.provisioning?.supportedGrantTypes).toBeUndefined();
  });

  it("holds a stored password or API key for its own method", () => {
    const base = platformIdp.provisioning!;
    expect(isSecretHeld({ ...base, authMethod: "basic", hasPassword: true }, "basic")).toBe(true);
    expect(isSecretHeld({ ...base, authMethod: "basic", hasPassword: false }, "basic")).toBe(false);
    expect(isSecretHeld({ ...base, authMethod: "api_key", hasApiKey: true }, "api_key")).toBe(true);
    expect(isSecretHeld(undefined, "api_key")).toBe(false);
  });

  it("bounds the name in characters, as the service does", () => {
    expect(validateIdpForm(newForm({ displayName: "n".repeat(255) })).displayName).toBeUndefined();
    expect(validateIdpForm(newForm({ displayName: "é".repeat(255) })).displayName).toBeUndefined();
    expect(validateIdpForm(newForm({ displayName: "😀".repeat(255) })).displayName).toBeUndefined();
    expect(validateIdpForm(newForm({ displayName: "名".repeat(256) })).displayName).toBe(
      "Name must be at most 255 characters",
    );
  });

  it("bounds the description", () => {
    expect(validateIdpForm(newForm({ description: "d".repeat(1025) }))).toEqual({
      description: "Description must be at most 1024 characters",
    });
  });

  it("reports the same errors through the zod schema, by field", () => {
    const result = idpFormSchema().safeParse(newForm({ clientId: "" }));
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
    expect(filled).toEqual(["token", "authorization", "registration"]);
  });

  it("names only the endpoints the form shows", () => {
    const found = { tokenEndpoint: "https://idp/token", registrationEndpoint: "https://idp/register" };
    expect(discoveredEndpoints(found, "platform-managed").filled).toEqual(["token", "registration"]);
    expect(discoveredEndpoints(found, "externally-managed").filled).toEqual(["token"]);
    expect(
      discoveredEndpoints({ registrationEndpoint: "https://idp/register" }, "externally-managed").filled,
    ).toEqual([]);
  });

  it("leaves the endpoints the user typed meanwhile", () => {
    const found = { tokenEndpoint: "https://idp/token", registrationEndpoint: "https://idp/register" };
    const { patch, filled } = discoveredEndpoints(found, "platform-managed", new Set(["tokenEndpoint"]));
    expect(patch).toEqual({ registrationEndpoint: "https://idp/register" });
    expect(filled).toEqual(["registration"]);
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
    expect(filled).toEqual(["token"]);
    expect(cleared).toEqual(["registration"]);
  });
});
