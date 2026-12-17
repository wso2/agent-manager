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
import type * as Utils from "../../shared/utils";

const http = vi.hoisted(() => ({
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
  httpPUTRaw: vi.fn(),
}));
vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof Utils>()),
  ...http,
}));

import { SERVICE_BASE } from "../../shared/utils";
import type { APIPortalDocument } from "@agent-management-platform/types";
import {
  apiPortalErrorMessage,
  createAPIPortal,
  createWebhookSecret,
  deleteAPIPortal,
  deleteMCPProxyDraftContent,
  deleteWebhookSecret,
  deleteWebhookSecretVersion,
  deprecateMCPProxy,
  documentFromPortalCreate,
  documentFromPortalUpdate,
  getAPIPortal,
  getMCPProxyListingLandingPage,
  getMCPProxyListingSyncedDefinition,
  getMCPProxyListingThumbnail,
  getMCPProxyPublication,
  getMCPProxyPublicationDraft,
  getMCPProxyPublicationDefinition,
  getMCPProxyPublicationDraftDefinition,
  getPortalWebhookSecret,
  isListingChangedError,
  listAPIPortals,
  listMCPProxyPublications,
  portalFromDocument,
  publishMCPProxy,
  portalListFromDocuments,
  replaceMCPProxyPublicationDraftDefinition,
  replaceMCPProxyPublicationDraftSyncedDefinition,
  rotateWebhookSecret,
  saveMCPProxyDraftLandingPage,
  saveMCPProxyDraftThumbnail,
  saveMCPProxyPublicationDraft,
  unpublishMCPProxy,
  updateAPIPortal,
} from "./api-portals";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
// What httpGET throws for a non-OK status: an Error carrying the status, no body.
const httpError = (status: number) =>
  Object.assign(new Error(`HTTP error! status: ${status}`), { status });
const params = { orgName: "acme", portalHandle: "partners", proxyId: "deepwiki" };
// The organization comes from the token, so it is not in the path.
const base = `${SERVICE_BASE}/ai-hubs/partners/mcp-proxies/deepwiki`;

afterEach(() => vi.resetAllMocks());

describe("getMCPProxyPublicationDraft", () => {
  it("reads the draft", async () => {
    http.httpGET.mockResolvedValue(json({ displayName: "DeepWiki" }));
    await expect(getMCPProxyPublicationDraft(params)).resolves.toEqual({ displayName: "DeepWiki" });
    expect(http.httpGET).toHaveBeenCalledWith(`${base}/draft`, { token: undefined });
  });

  it("returns null when there is no draft", async () => {
    http.httpGET.mockRejectedValue(httpError(404));
    await expect(getMCPProxyPublicationDraft(params)).resolves.toBeNull();
  });

  it("throws any other failure", async () => {
    http.httpGET.mockRejectedValue(httpError(500));
    await expect(getMCPProxyPublicationDraft(params)).rejects.toMatchObject({ status: 500 });
  });
});

describe("getMCPProxyPublication", () => {
  it("returns null when it isn't published", async () => {
    http.httpGET.mockRejectedValue(httpError(404));
    await expect(getMCPProxyPublication(params)).resolves.toBeNull();
    expect(http.httpGET).toHaveBeenCalledWith(`${base}/publication`, { token: undefined });
  });
});

describe("definitions", () => {
  it("returns null when the draft or the live listing has none yet", async () => {
    http.httpGET.mockRejectedValue(httpError(404));
    await expect(getMCPProxyPublicationDraftDefinition(params)).resolves.toBeNull();
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/draft/definition`, { token: undefined });
    await expect(getMCPProxyPublicationDefinition(params)).resolves.toBeNull();
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/publication/definition`, {
      token: undefined,
    });
    await expect(getMCPProxyListingSyncedDefinition(params, "draft")).resolves.toBeNull();
  });

  it("throws any other failure", async () => {
    http.httpGET.mockRejectedValue(httpError(501));
    await expect(getMCPProxyPublicationDraftDefinition(params)).rejects.toMatchObject({
      status: 501,
    });
  });
});

describe("synced definitions", () => {
  it("reads the draft's or the live listing's", async () => {
    http.httpGET.mockImplementation(async () => json({ tools: [{ name: "ask" }] }));
    await expect(getMCPProxyListingSyncedDefinition(params, "draft")).resolves.toEqual({
      tools: [{ name: "ask" }],
    });
    expect(http.httpGET).toHaveBeenCalledWith(`${base}/draft/synced-definition`, {
      token: undefined,
    });
    await getMCPProxyListingSyncedDefinition(params, "publication");
    expect(http.httpGET).toHaveBeenCalledWith(`${base}/publication/synced-definition`, {
      token: undefined,
    });
  });

  it("records the draft's", async () => {
    http.httpPUT.mockResolvedValue(new Response(null, { status: 204 }));
    const body = { tools: [], resources: [], prompts: [] };
    await replaceMCPProxyPublicationDraftSyncedDefinition(params, body);
    expect(http.httpPUT).toHaveBeenCalledWith(`${base}/draft/synced-definition`, body, {
      token: undefined,
    });
  });
});

describe("replaceMCPProxyPublicationDraftDefinition", () => {
  it("sends the definition and throws a refusal", async () => {
    // httpPUT throws the service's message, with its status and body.
    http.httpPUT.mockRejectedValue(
      Object.assign(httpError(400), { body: { code: "DEFINITION_INVALID" } }),
    );
    const body = { tools: [] };
    await expect(replaceMCPProxyPublicationDraftDefinition(params, body)).rejects.toMatchObject({
      status: 400,
      body: { code: "DEFINITION_INVALID" },
    });
    expect(http.httpPUT).toHaveBeenCalledWith(`${base}/draft/definition`, body, {
      token: undefined,
    });
  });
});

describe("changing an MCP proxy listing's status", () => {
  it.each([
    ["PUBLISH", publishMCPProxy],
    ["UNPUBLISH", unpublishMCPProxy],
    ["DEPRECATE", deprecateMCPProxy],
  ])("posts %s to change-status", async (action, call) => {
    http.httpPOST.mockResolvedValue(json({ status: "PUBLISHED" }));
    await call(params);
    expect(http.httpPOST).toHaveBeenCalledWith(`${base}/change-status`, {}, {
      searchParams: { action },
      token: undefined,
    });
  });

  it("returns the deprecated listing", async () => {
    http.httpPOST.mockResolvedValue(json({ status: "DEPRECATED" }));
    await expect(deprecateMCPProxy(params)).resolves.toEqual({ status: "DEPRECATED" });
  });
});

describe("listing content", () => {
  it("reads a thumbnail as a Blob, and null when there is none", async () => {
    http.httpGET.mockResolvedValueOnce(
      new Response("png", { headers: { "Content-Type": "image/png" } }),
    );
    const blob = await getMCPProxyListingThumbnail(params, "publication");
    expect(blob?.type).toBe("image/png");
    expect(http.httpGET).toHaveBeenCalledWith(`${base}/publication/thumbnail`, { token: undefined });

    http.httpGET.mockRejectedValueOnce(httpError(404));
    await expect(getMCPProxyListingThumbnail(params, "draft")).resolves.toBeNull();
  });

  it("reads a landing page as text", async () => {
    http.httpGET.mockResolvedValue(new Response("# Hi"));
    await expect(getMCPProxyListingLandingPage(params, "draft")).resolves.toBe("# Hi");
    expect(http.httpGET).toHaveBeenCalledWith(`${base}/draft/landing-page`, { token: undefined });
  });

  it("uploads a thumbnail as the multipart part file", async () => {
    http.httpPUTRaw.mockResolvedValue(new Response(null, { status: 204 }));
    await saveMCPProxyDraftThumbnail(params, new Blob(["png"], { type: "image/png" }), "icon.png");
    const [path, body, opts] = http.httpPUTRaw.mock.calls[0];
    expect(path).toBe(`${base}/draft/thumbnail`);
    expect(body).toBeInstanceOf(FormData);
    expect(((body as FormData).get("file") as File).name).toBe("icon.png");
    expect(opts).toEqual({ token: undefined });
  });

  it("sends the landing page as Markdown", async () => {
    http.httpPUTRaw.mockResolvedValue(new Response(null, { status: 204 }));
    await saveMCPProxyDraftLandingPage(params, "# Hi");
    expect(http.httpPUTRaw).toHaveBeenCalledWith(`${base}/draft/landing-page`, "# Hi", {
      token: undefined,
      contentType: "text/markdown; charset=utf-8",
    });
  });

  it("removes content", async () => {
    http.httpDELETE.mockResolvedValue(new Response(null, { status: 204 }));
    await deleteMCPProxyDraftContent(params, "thumbnail");
    expect(http.httpDELETE).toHaveBeenCalledWith(`${base}/draft/thumbnail`, { token: undefined });
  });
});

describe("changes based on a revision", () => {
  const nothing = { tools: [], resources: [], prompts: [] };
  const changes = {
    "the details": (from?: string | null) =>
      saveMCPProxyPublicationDraft(
        params, { displayName: "D", version: "v1" }, undefined, from,
      ),
    "the tools": (from?: string | null) =>
      replaceMCPProxyPublicationDraftDefinition(params, nothing, undefined, from),
    "the synced tools": (from?: string | null) =>
      replaceMCPProxyPublicationDraftSyncedDefinition(params, nothing, undefined, from),
    "the thumbnail": (from?: string | null) =>
      saveMCPProxyDraftThumbnail(params, new Blob(["x"]), "a.png", undefined, from),
    "the landing page": (from?: string | null) =>
      saveMCPProxyDraftLandingPage(params, "# Hi", undefined, from),
    "removing content": (from?: string | null) =>
      deleteMCPProxyDraftContent(params, "thumbnail", undefined, from),
    publishing: (from?: string | null) =>
      publishMCPProxy(params, undefined, from),
    unpublishing: (from?: string | null) =>
      unpublishMCPProxy(params, undefined, from),
    deprecating: (from?: string | null) =>
      deprecateMCPProxy(params, undefined, from),
  };

  it.each(Object.entries(changes))("sends it with %s", async (_what, change) => {
    const sent: unknown[] = [];
    const answer = (...args: unknown[]) => {
      sent.push((args[args.length - 1] as { headers?: unknown }).headers);
      return Promise.resolve(json({}));
    };
    http.httpPUT.mockImplementation(answer);
    http.httpPUTRaw.mockImplementation(answer);
    http.httpDELETE.mockImplementation(answer);
    http.httpPOST.mockImplementation(answer);
    await change("2026-12-14T09:30:00.1Z");
    await change(null);
    await change();
    expect(sent).toEqual([
      { "If-Match": '"2026-12-14T09:30:00.1Z"' },
      { "If-None-Match": "*" },
      undefined,
    ]);
  });

  it("returns the revision a change left, for the next one", async () => {
    const res = (headers = {}) => new Response(null, { status: 204, headers });
    http.httpPUT.mockResolvedValueOnce(res({ ETag: '"2026-12-14T09:31:00Z"' }));
    expect(await changes["the tools"]()).toBe("2026-12-14T09:31:00Z");
    http.httpPUT.mockResolvedValueOnce(res());
    expect(await changes["the tools"]()).toBeUndefined();
  });

  it("tells a listing someone else changed from other refusals", () => {
    expect(isListingChangedError({ body: { code: "PUBLICATION_CHANGED" } })).toBe(true);
    expect(isListingChangedError({ body: { code: "PUBLICATION_DRAFT_CHANGED" } })).toBe(true);
    expect(isListingChangedError({ body: { code: "CONFLICT" } })).toBe(false);
    expect(isListingChangedError(new Error("offline"))).toBe(false);
    expect(isListingChangedError(null)).toBe(false);
  });
});

describe("API portal documents", () => {
  const doc = {
    apiVersion: "ai-control-plane.choreolabs.com/v1" as const,
    kind: "ApiPortal" as const,
    metadata: {
      name: "partners",
      uid: "6f1c",
      creationTimestamp: "2026-11-26T10:00:00Z",
    },
    spec: {
      displayName: "Partners",
      description: "For partners",
      url: "https://p.internal",
      publicUrl: "https://p.example.com/api-portal/default",
    },
    status: { state: "active" as const, createdBy: "admin", updateTimestamp: "2026-11-26T11:00:00Z" },
  };

  it("reads a document as the flat portal", () => {
    expect(portalFromDocument(doc)).toEqual({
      id: "6f1c",
      handle: "partners",
      name: "Partners",
      description: "For partners",
      url: "https://p.internal",
      publicUrl: "https://p.example.com/api-portal/default",
      status: "active",
      createdBy: "admin",
      createdAt: "2026-11-26T10:00:00Z",
      updatedAt: "2026-11-26T11:00:00Z",
    });
    const page = { count: 1, list: [doc], pagination: { total: 7, limit: 1, offset: 0 } };
    expect(portalListFromDocuments(page)).toMatchObject({
      count: 1,
      total: 7,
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
    expect(http.httpGET).toHaveBeenCalledWith(`${SERVICE_BASE}/ai-hubs`, {
      searchParams: { limit: "100" },
      token: undefined,
    });
    // The search goes to the server, trimmed; a blank one is left out.
    await listAPIPortals({ orgName: "acme", query: " eu " });
    expect(http.httpGET).toHaveBeenLastCalledWith(`${SERVICE_BASE}/ai-hubs`, {
      searchParams: { limit: "100", query: "eu" },
      token: undefined,
    });
    await listAPIPortals({ orgName: "acme", query: "  " });
    expect(http.httpGET).toHaveBeenLastCalledWith(`${SERVICE_BASE}/ai-hubs`, {
      searchParams: { limit: "100" },
      token: undefined,
    });
    // A page and an order go to the server as asked.
    await listAPIPortals({ orgName: "acme", limit: 10, offset: 20, sortBy: "name", sortOrder: "asc" });
    expect(http.httpGET).toHaveBeenLastCalledWith(`${SERVICE_BASE}/ai-hubs`, {
      searchParams: { limit: "10", offset: "20", sortBy: "name", sortOrder: "asc" },
      token: undefined,
    });

    http.httpPOST.mockResolvedValue(json(doc, 201));
    await createAPIPortal({ orgName: "acme" }, doc);
    expect(http.httpPOST).toHaveBeenCalledWith(`${SERVICE_BASE}/ai-hubs`, doc, {
      token: undefined,
    });

    await listMCPProxyPublications({ orgName: "acme", proxyId: "deepwiki" });
    expect(http.httpGET).toHaveBeenLastCalledWith(
      `${SERVICE_BASE}/mcp-proxies/deepwiki/publications`,
      { token: undefined },
    );
  });
});

describe("portal and webhook secret routes", () => {
  const token = async () => "tok";
  const portal = { orgName: "acme", portalHandle: "partners" };
  const secret = { orgName: "acme", secretId: "s1" };
  const portalBase = `${SERVICE_BASE}/ai-hubs/partners`;
  const secretBase = `${SERVICE_BASE}/webhook-secrets/s1`;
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
    expect(http.httpGET).toHaveBeenLastCalledWith(portalBase, { token: "tok" });
    expect(await updateAPIPortal(portal, doc, token)).toEqual({ kind: "ApiPortal" });
    expect(http.httpPUT).toHaveBeenLastCalledWith(portalBase, doc, { token: "tok" });
    await deleteAPIPortal(portal, token);
    expect(http.httpDELETE).toHaveBeenLastCalledWith(portalBase, { token: "tok" });

    http.httpGET.mockImplementation(async () => json({ list: [], count: 0 }));
    expect(await getPortalWebhookSecret({ orgName: "acme", portalId: "uid-1" }, token)).toBeNull();
    expect(http.httpGET).toHaveBeenLastCalledWith(`${SERVICE_BASE}/webhook-secrets`, {
      searchParams: { referenceId: "uid-1" },
      token: "tok",
    });
    await createWebhookSecret({ id: "s1", referenceId: "uid-1" }, token);
    expect(http.httpPOST).toHaveBeenLastCalledWith(
      `${SERVICE_BASE}/webhook-secrets`,
      { id: "s1", referenceId: "uid-1" },
      { token: "tok" },
    );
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
      () => getPortalWebhookSecret({ orgName: "acme", portalId: "uid-1" }),
      () => createWebhookSecret({ id: "s1" }),
      () => rotateWebhookSecret(secret),
      () => deleteWebhookSecret(secret),
      () => deleteWebhookSecretVersion({ ...secret, version: 1 }),
    ]) {
      await expect(call()).rejects.toBe(refused);
    }
  });

  it("finds a portal's secret by its reference, the newest when there are several", async () => {
    const at = (id: string, createdAt: string) => ({ id, createdAt, versions: [] });
    http.httpGET.mockImplementation(async () =>
      json({ list: [at("old", "2026-12-01T00:00:00Z"), at("new", "2026-12-09T00:00:00Z")], count: 2 }),
    );
    expect(await getPortalWebhookSecret({ orgName: "acme", portalId: "uid-1" })).toMatchObject({ id: "new" });
    // The server trims trailing zeros from the fraction: compared as text, ":05Z" would win.
    http.httpGET.mockImplementation(async () =>
      json({ list: [at("new", "2026-12-09T00:00:05.3Z"), at("old", "2026-12-09T00:00:05Z")], count: 2 }),
    );
    expect(await getPortalWebhookSecret({ orgName: "acme", portalId: "uid-1" })).toMatchObject({ id: "new" });
    await expect(getPortalWebhookSecret({ orgName: "acme", portalId: "" })).rejects.toThrow(
      "Missing required parameter: portalId",
    );
  });
});

describe("apiPortalErrorMessage", () => {
  it("says the portal errors in the console's words, and nothing for others", () => {
    const err = (code: string) => Object.assign(new Error("server text"), { body: { code } });
    expect(apiPortalErrorMessage(err("API_PORTAL_EXISTS"))).toBe(
      "An AI Hub with this handle already exists. Choose another handle.",
    );
    expect(apiPortalErrorMessage(err("API_PORTAL_URL_TAKEN"))).toContain("already added as an AI Hub");
    expect(apiPortalErrorMessage(err("API_PORTAL_UNAVAILABLE"))).toContain("Access Key");
    expect(apiPortalErrorMessage(err("CONFLICT"))).toContain("changed at the same time");
    expect(apiPortalErrorMessage(err("INVALID_INPUT"))).toBeUndefined();
    expect(apiPortalErrorMessage(new Error("network"))).toBeUndefined();
    expect(apiPortalErrorMessage(null)).toBeUndefined();
  });
});
