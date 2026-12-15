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
import {
  apiPortalErrorMessage,
  isListingHandleTakenError,
  deleteAgentDraftContent,
  deprecateAgent,
  getAgentListingCard,
  getAgentListingLandingPage,
  getAgentListingThumbnail,
  getAgentPublication,
  getAgentPublicationDraft,
  listAgentPublications,
  publishAgent,
  replaceAgentPublicationDraftCard,
  saveAgentDraftLandingPage,
  saveAgentDraftThumbnail,
  saveAgentPublicationDraft,
  unpublishAgent,
} from "./api-portals";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const httpError = (status: number) =>
  Object.assign(new Error(`HTTP error! status: ${status}`), { status });
const params = {
  orgName: "acme",
  portalHandle: "partners",
  projectName: "finance team",
  agentName: "invoice-triage",
};
// The organization comes from the token; the project is a query parameter, after the path.
const base = `${SERVICE_BASE}/api-portals/partners/agents/invoice-triage`;
const project = "?project=finance+team";
const searchParams = { project: "finance team" };

afterEach(() => vi.resetAllMocks());

describe("listAgentPublications", () => {
  it("names the agent by its project and name", async () => {
    http.httpGET.mockResolvedValue(json({ count: 0, list: [], cardStatus: "READY" }));
    await expect(
      listAgentPublications({ orgName: "acme", projectName: "finance team", agentName: "a/b" }),
    ).resolves.toEqual({ count: 0, list: [], cardStatus: "READY" });
    expect(http.httpGET).toHaveBeenCalledWith(
      `${SERVICE_BASE}/agents/a%2Fb/publications`,
      { searchParams, token: undefined },
    );
  });

  it("needs the project", async () => {
    await expect(
      listAgentPublications({ orgName: "acme", projectName: "", agentName: "a" }),
    ).rejects.toThrow();
    expect(http.httpGET).not.toHaveBeenCalled();
  });
});

describe("agent listings", () => {
  it("reads the draft and the live listing, null when there is none", async () => {
    http.httpGET.mockResolvedValueOnce(json({ displayName: "Invoice triage" }));
    await expect(getAgentPublicationDraft(params)).resolves.toEqual({
      displayName: "Invoice triage",
    });
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/draft`, { searchParams, token: undefined });
    http.httpGET.mockRejectedValueOnce(httpError(404));
    await expect(getAgentPublication(params)).resolves.toBeNull();
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/publication`, {
      searchParams,
      token: undefined,
    });
  });

  it("throws any other failure", async () => {
    http.httpGET.mockRejectedValue(httpError(501));
    await expect(getAgentPublicationDraft(params)).rejects.toMatchObject({ status: 501 });
  });

  it("reads a listing's Agent Card, null when it has none", async () => {
    http.httpGET.mockResolvedValueOnce(json({ name: "Triage" }));
    await expect(getAgentListingCard(params, "draft")).resolves.toEqual({ name: "Triage" });
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/draft/definition`, {
      searchParams,
      token: undefined,
    });
    http.httpGET.mockRejectedValueOnce(httpError(404));
    await expect(getAgentListingCard(params, "publication")).resolves.toBeNull();
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/publication/definition`, {
      searchParams,
      token: undefined,
    });
  });

  it("sends the Agent Card as it is", async () => {
    http.httpPUT.mockResolvedValue(new Response(null, { status: 204 }));
    const card = { name: "Triage", skills: [{ id: "s" }] };
    await replaceAgentPublicationDraftCard(params, card);
    expect(http.httpPUT).toHaveBeenCalledWith(`${base}/draft/definition`, card, {
      searchParams,
      token: undefined,
    });
  });

  it("posts the lifecycle actions", async () => {
    http.httpPOST.mockImplementation(async () => json({ status: "DEPRECATED" }));
    await expect(deprecateAgent(params)).resolves.toEqual({ status: "DEPRECATED" });
    expect(http.httpPOST).toHaveBeenLastCalledWith(`${base}/deprecate`, {}, {
      searchParams,
      token: undefined,
    });
    await publishAgent(params);
    expect(http.httpPOST).toHaveBeenLastCalledWith(`${base}/publish`, {}, {
      searchParams,
      token: undefined,
    });
    await unpublishAgent(params);
    expect(http.httpPOST).toHaveBeenLastCalledWith(`${base}/unpublish`, {}, {
      searchParams,
      token: undefined,
    });
  });
});

describe("agent listing content", () => {
  it("reads a thumbnail and a landing page", async () => {
    http.httpGET.mockResolvedValueOnce(
      new Response("png", { headers: { "Content-Type": "image/png" } }),
    );
    expect((await getAgentListingThumbnail(params, "publication"))?.type).toBe("image/png");
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/publication/thumbnail`, {
      searchParams,
      token: undefined,
    });
    http.httpGET.mockResolvedValueOnce(new Response("# Hi"));
    await expect(getAgentListingLandingPage(params, "draft")).resolves.toBe("# Hi");
    expect(http.httpGET).toHaveBeenLastCalledWith(`${base}/draft/landing-page`, {
      searchParams,
      token: undefined,
    });
  });

  it("uploads, sends and removes content", async () => {
    http.httpPUTRaw.mockResolvedValue(new Response(null, { status: 204 }));
    http.httpDELETE.mockResolvedValue(new Response(null, { status: 204 }));
    await saveAgentDraftThumbnail(params, new Blob(["png"], { type: "image/png" }), "icon.png");
    const [path, body] = http.httpPUTRaw.mock.calls[0];
    expect(path).toBe(`${base}/draft/thumbnail${project}`);
    expect(((body as FormData).get("file") as File).name).toBe("icon.png");
    await saveAgentDraftLandingPage(params, "# Hi");
    expect(http.httpPUTRaw).toHaveBeenLastCalledWith(
      `${base}/draft/landing-page${project}`,
      "# Hi",
      { token: undefined, contentType: "text/markdown; charset=utf-8" },
    );
    await deleteAgentDraftContent(params, "landing-page");
    expect(http.httpDELETE).toHaveBeenCalledWith(`${base}/draft/landing-page`, {
      searchParams,
      token: undefined,
    });
  });
});

describe("agent changes based on a revision", () => {
  const changes = {
    "the details": (from?: string | null) =>
      saveAgentPublicationDraft(params, { displayName: "D", version: "v1" }, undefined, from),
    "the card": (from?: string | null) =>
      replaceAgentPublicationDraftCard(params, { name: "D" }, undefined, from),
    "the thumbnail": (from?: string | null) =>
      saveAgentDraftThumbnail(params, new Blob(["x"]), "a.png", undefined, from),
    "the landing page": (from?: string | null) =>
      saveAgentDraftLandingPage(params, "# Hi", undefined, from),
    "removing content": (from?: string | null) =>
      deleteAgentDraftContent(params, "thumbnail", undefined, from),
    publishing: (from?: string | null) => publishAgent(params, undefined, from),
    unpublishing: (from?: string | null) => unpublishAgent(params, undefined, from),
    deprecating: (from?: string | null) => deprecateAgent(params, undefined, from),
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

  it("returns the revision the card change left", async () => {
    http.httpPUT.mockResolvedValueOnce(
      new Response(null, { status: 204, headers: { ETag: '"2026-12-14T09:31:00Z"' } }),
    );
    expect(await changes["the card"]()).toBe("2026-12-14T09:31:00Z");
  });
});

describe("a listing handle another agent holds", () => {
  const taken = { status: 409, body: { code: "API_PORTAL_LISTING_HANDLE_TAKEN" } };

  it("is told from other refusals", () => {
    expect(isListingHandleTakenError(taken)).toBe(true);
    expect(isListingHandleTakenError({ body: { code: "PUBLICATION_CHANGED" } })).toBe(false);
    expect(isListingHandleTakenError(new Error("offline"))).toBe(false);
    expect(isListingHandleTakenError(null)).toBe(false);
  });

  it("is said in the console's words", () => {
    expect(apiPortalErrorMessage(taken)).toBe(
      "Another agent's listing on this AI Hub uses this name. Publish again to get a new one.",
    );
  });
});
