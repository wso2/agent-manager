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

import { afterEach, describe, expect, it, vi } from "vitest";
import type { APIPortalDocument } from "@agent-management-platform/types";
import type * as Utils from "../../shared/utils";

const http = vi.hoisted(() => ({
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));
vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof Utils>()),
  ...http,
}));

import { PORTAL_BASE } from "../../shared/utils";
import {
  checkAPIPortalConnection,
  createAPIPortal,
  createWebhookSecret,
  deleteAPIPortal,
  deleteWebhookSecret,
  deleteWebhookSecretVersion,
  getAPIPortal,
  getWebhookSecret,
  rotateWebhookSecret,
  updateAPIPortal,
  documentFromPortalCreate,
  documentFromPortalUpdate,
  listAPIPortals,
  portalFromDocument,
  portalListFromDocuments,
} from "./api-portals";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

afterEach(() => vi.resetAllMocks());

describe("API portal documents", () => {
  const doc = {
    apiVersion: "ai-control-plane.choreolabs.com/v1" as const,
    kind: "ApiPortal" as const,
    metadata: {
      name: "partners",
      uid: "6f1c",
      createdBy: "admin",
      creationTimestamp: "2026-11-26T10:00:00Z",
      updateTimestamp: "2026-11-26T11:00:00Z",
    },
    spec: {
      displayName: "Partners",
      description: "For partners",
      url: "https://p.internal",
      publicUrl: "https://p.example.com",
      orgHandle: "default",
    },
    status: { state: "active" as const },
  };

  it("reads a document as the flat portal", () => {
    expect(portalFromDocument(doc)).toEqual({
      id: "6f1c",
      handle: "partners",
      name: "Partners",
      description: "For partners",
      url: "https://p.internal",
      publicUrl: "https://p.example.com",
      orgHandle: "default",
      status: "active",
      createdBy: "admin",
      createdAt: "2026-11-26T10:00:00Z",
      updatedAt: "2026-11-26T11:00:00Z",
    });
    expect(portalListFromDocuments({ count: 1, list: [doc] })).toMatchObject({
      count: 1,
      portals: [{ handle: "partners" }],
    });
  });

  it("registers with metadata.name as the handle", () => {
    expect(
      documentFromPortalCreate({
        name: "Partners",
        handle: "partners",
        url: "https://p.internal",
        sharedKey: "ab",
      }),
    ).toEqual({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "ApiPortal",
      metadata: { name: "partners" },
      spec: { displayName: "Partners", url: "https://p.internal", sharedKey: "ab" },
    });
  });

  it("sends only the changed fields on update", () => {
    expect(documentFromPortalUpdate("partners", { sharedKey: "cd" })).toEqual({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "ApiPortal",
      metadata: { name: "partners" },
      spec: { sharedKey: "cd" },
    });
    expect(documentFromPortalUpdate("partners", { name: "New" }).spec).toEqual({
      displayName: "New",
    });
  });

  it("calls the routes without the organization in the path", async () => {
    // A Response body is read once, so each call gets its own.
    http.httpGET.mockImplementation(async () => json({ count: 0, list: [] }));
    await listAPIPortals({ orgName: "acme" });
    expect(http.httpGET).toHaveBeenCalledWith(`${PORTAL_BASE}/api-portals`, {
      searchParams: { limit: "100" },
      token: undefined,
    });

    http.httpPOST.mockResolvedValue(json(doc, 201));
    await createAPIPortal({ orgName: "acme" }, doc);
    expect(http.httpPOST).toHaveBeenCalledWith(`${PORTAL_BASE}/api-portals`, doc, {
      token: undefined,
    });
  });
});

describe("portal and webhook secret routes", () => {
  const token = async () => "tok";
  const portal = { orgName: "acme", portalHandle: "partners" };
  const secret = { orgName: "acme", secretId: "s1" };
  const base = `${PORTAL_BASE}/api-portals/partners`;
  const secretBase = `${PORTAL_BASE}/webhook-secrets/s1`;
  const refusal = { code: "API_PORTAL_NOT_FOUND", message: "API portal not found" };

  it("calls each route with the caller's token and returns what it answers", async () => {
    http.httpGET.mockImplementation(async () => json({ kind: "ApiPortal" }));
    http.httpPUT.mockImplementation(async () => json({ kind: "ApiPortal" }));
    http.httpPOST.mockImplementation(async () => json({ ok: true }));
    http.httpDELETE.mockImplementation(async () => new Response(null, { status: 204 }));
    const doc: APIPortalDocument = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "ApiPortal",
      metadata: { name: "partners" },
      spec: {},
    };

    expect(await getAPIPortal(portal, token)).toEqual({ kind: "ApiPortal" });
    expect(http.httpGET).toHaveBeenLastCalledWith(base, { token: "tok" });
    expect(await updateAPIPortal(portal, doc, token)).toEqual({ kind: "ApiPortal" });
    expect(http.httpPUT).toHaveBeenLastCalledWith(base, doc, { token: "tok" });
    await deleteAPIPortal(portal, token);
    expect(http.httpDELETE).toHaveBeenLastCalledWith(base, { token: "tok" });
    expect(await checkAPIPortalConnection(portal, token)).toEqual({ ok: true });
    expect(http.httpPOST).toHaveBeenLastCalledWith(`${base}/check-connection`, {}, { token: "tok" });

    expect(await getWebhookSecret(secret, token)).toEqual({ kind: "ApiPortal" });
    expect(http.httpGET).toHaveBeenLastCalledWith(secretBase, { token: "tok" });
    await createWebhookSecret({ id: "s1" }, token);
    expect(http.httpPOST).toHaveBeenLastCalledWith(`${PORTAL_BASE}/webhook-secrets`, { id: "s1" }, { token: "tok" });
    await rotateWebhookSecret(secret, token);
    expect(http.httpPOST).toHaveBeenLastCalledWith(`${secretBase}/rotate`, {}, { token: "tok" });
    await deleteWebhookSecret(secret, token);
    expect(http.httpDELETE).toHaveBeenLastCalledWith(secretBase, { token: "tok" });
    await deleteWebhookSecretVersion({ ...secret, version: 2 }, token);
    expect(http.httpDELETE).toHaveBeenLastCalledWith(`${secretBase}/versions/2`, { token: "tok" });
  });

  it("passes on the HTTP helpers' error when a route refuses", async () => {
    // The helpers reject a non-OK response themselves, with its status and parsed body.
    const refused = Object.assign(new Error(refusal.message), { status: 409, body: refusal });
    for (const helper of [http.httpGET, http.httpPUT, http.httpPOST, http.httpDELETE]) {
      helper.mockRejectedValue(refused);
    }
    const doc: APIPortalDocument = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "ApiPortal",
      metadata: { name: "partners" },
      spec: {},
    };

    for (const call of [
      () => getAPIPortal(portal),
      () => createAPIPortal({ orgName: "acme" }, doc),
      () => updateAPIPortal(portal, doc),
      () => deleteAPIPortal(portal),
      () => checkAPIPortalConnection(portal),
      () => getWebhookSecret(secret),
      () => createWebhookSecret({ id: "s1" }),
      () => rotateWebhookSecret(secret),
      () => deleteWebhookSecret(secret),
      () => deleteWebhookSecretVersion({ ...secret, version: 1 }),
    ]) {
      await expect(call()).rejects.toBe(refused);
    }
  });

  it("reads a secret that doesn't exist as null, and passes other failures on", async () => {
    const httpError = (status: number) => Object.assign(new Error(`HTTP error! status: ${status}`), { status });
    http.httpGET.mockRejectedValueOnce(httpError(404));
    expect(await getWebhookSecret(secret)).toBeNull();
    http.httpGET.mockRejectedValueOnce(httpError(500));
    await expect(getWebhookSecret(secret)).rejects.toMatchObject({ status: 500 });
  });
});
