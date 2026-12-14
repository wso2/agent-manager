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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import {
  createIdentityProvider,
  deleteIdentityProvider,
  discoverIdentityProviderEndpoints,
  getIdentityProvider,
  listIdentityProviders,
  identityProviderFromDocument,
  updateIdentityProvider,
} from "./identity-providers";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

// The organization comes from the token, so it is not in the path.
const BASE = "/api/v1/identity-providers";
const API_VERSION = "ai-control-plane.choreolabs.com/v1";
const getToken = async () => "jwt";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const noContent = () => new Response(null, { status: 204 });

beforeEach(() => {
  vi.mocked(httpGET).mockReset().mockImplementation(async () => json({ count: 0, list: [] }));
  vi.mocked(httpPOST).mockReset().mockImplementation(async () => json({}, 201));
  vi.mocked(httpPUT).mockReset().mockImplementation(async () => json({}));
  vi.mocked(httpDELETE).mockReset().mockImplementation(async () => noContent());
});

describe("identity provider API", () => {
  it("lists identity providers", async () => {
    await listIdentityProviders({ orgName: "acme" }, getToken);
    expect(httpGET).toHaveBeenCalledWith(BASE, { token: "jwt" });
  });

  it("encodes the identity provider id in its path", async () => {
    await getIdentityProvider({ orgName: "acme", identityProviderId: "a b" }, getToken);
    expect(httpGET).toHaveBeenCalledWith(`${BASE}/a%20b`, { token: "jwt" });
  });

  it("creates and updates with IdentityProvider documents named by the handle", async () => {
    const spec = {
      displayName: "Asgardeo",
      type: "provision",
      tokenEndpoint: "https://idp.example.com/token",
    };
    await createIdentityProvider({ orgName: "acme" }, { id: "asgardeo", ...spec }, getToken);
    expect(httpPOST).toHaveBeenCalledWith(
      BASE,
      { apiVersion: API_VERSION, kind: "IdentityProvider", metadata: { name: "asgardeo" }, spec },
      { token: "jwt" },
    );

    await updateIdentityProvider({ orgName: "acme", identityProviderId: "identityProvider1" }, spec, getToken);
    expect(httpPUT).toHaveBeenCalledWith(
      `${BASE}/identityProvider1`,
      {
        apiVersion: API_VERSION,
        kind: "IdentityProvider",
        metadata: { name: "identityProvider1" },
        spec,
      },
      { token: "jwt" },
    );
  });

  it("flattens a document, reporting the stored secret under its method", () => {
    const idp = identityProviderFromDocument({
      apiVersion: API_VERSION,
      kind: "IdentityProvider",
      metadata: { name: "prod", creationTimestamp: "2026-01-01T00:00:00Z" },
      spec: {
        displayName: "Prod",
        type: "thunderid",
        tokenEndpoint: "https://idp.example.com/token",
        authorizationEndpoint: "https://idp.example.com/authorize",
        issuer: "https://idp.example.com",
        jwksUri: "https://idp.example.com/jwks",
        jwksSkipTlsVerify: true,
        provisioning: {
          registrationEndpoint: "https://idp.example.com/register",
          auth: { method: "basic", username: "admin" },
          supportedGrantTypes: ["client_credentials"],
        },
      },
      status: {
        credentialStored: true,
        keyProperties: [{ name: "client_name", label: "Name", type: "string", required: true }],
      },
    });
    expect(idp).toMatchObject({
      id: "prod",
      displayName: "Prod",
      type: "thunderid",
      authorizationEndpoint: "https://idp.example.com/authorize",
      issuer: "https://idp.example.com",
      jwksUri: "https://idp.example.com/jwks",
      jwksSkipTlsVerify: true,
    });
    expect(idp.keyProperties).toHaveLength(1);
    expect(idp.provisioning).toMatchObject({
      supportedGrantTypes: ["client_credentials"],
      authMethod: "basic",
      username: "admin",
      hasPassword: true,
      hasClientSecret: false,
      hasApiKey: false,
    });
  });

  it("deletes without reading a body from the 204", async () => {
    await expect(
      deleteIdentityProvider({ orgName: "acme", identityProviderId: "identityProvider1" }, getToken),
    ).resolves.toBeUndefined();
    expect(httpDELETE).toHaveBeenCalledWith(`${BASE}/identityProvider1`, { token: "jwt" });
  });

  it("posts the discovery URL", async () => {
    const url = "https://idp.example.com/.well-known/openid-configuration";
    await discoverIdentityProviderEndpoints({ orgName: "acme" }, { url }, getToken);
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/discover`, { url }, { token: "jwt" });
  });

  it("refuses a missing id before calling the API", async () => {
    await expect(
      getIdentityProvider({ orgName: "acme", identityProviderId: undefined }, getToken),
    ).rejects.toThrow();
    expect(httpGET).not.toHaveBeenCalled();
  });
});
