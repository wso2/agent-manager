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
}));
vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof Utils>()),
  ...http,
}));

import { PORTAL_BASE } from "../../shared/utils";
import {
  createAPIPortal,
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
