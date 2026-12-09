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

import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  invalidatedKeys,
  renderHook,
  seed,
  testQueryClient,
  waitFor,
  type RenderedHook,
} from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({ pushSnackBar: vi.fn(), getToken: async () => "tok" }));
const api = vi.hoisted(() => ({
  listIdps: vi.fn(),
  getIdp: vi.fn(),
  createIdp: vi.fn(),
  updateIdp: vi.fn(),
  deleteIdp: vi.fn(),
  discoverIdpEndpoints: vi.fn(),
}));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("./telemetry", () => ({
  ConsoleAction: {},
  markSessionExpired: vi.fn(),
  useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/identity-providers", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../apis/identity-providers")>()),
  ...api,
}));

import * as hooks from "./identity-providers";

const doc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "IdentityProvider",
  metadata: { name: "prod", creationTimestamp: "2026-01-01T00:00:00Z" },
  spec: { displayName: "Prod", type: "provision", tokenEndpoint: "https://idp.example.com/token" },
  status: {
    credentialStored: false,
    keyProperties: [],
    createdBy: "alice",
    updateTimestamp: "2026-01-02T00:00:00Z",
  },
};
const params = { orgName: "o" };

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.resetAllMocks();
});

describe("identity provider queries", () => {
  it("lists the organization's identity providers as flat records", async () => {
    api.listIdps.mockResolvedValue({ count: 1, list: [doc] });
    const hook = await renderHook(() => hooks.useListIdps(params));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(api.listIdps).toHaveBeenCalledWith(params, ui.getToken);
    expect(hook.result.current.data?.list[0]).toMatchObject({
      id: "prod",
      displayName: "Prod",
      createdBy: "alice",
      updatedAt: "2026-01-02T00:00:00Z",
    });
  });

  it("reads one identity provider", async () => {
    api.getIdp.mockResolvedValue(doc);
    const hook = await renderHook(() => hooks.useGetIdp({ orgName: "o", idpId: "prod" }));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(hook.result.current.data?.tokenEndpoint).toBe("https://idp.example.com/token");
  });

  it.each([
    ["a list without an org", () => hooks.useListIdps({ orgName: "" }), "listIdps"],
    ["a read without an id", () => hooks.useGetIdp({ orgName: "o", idpId: "" }), "getIdp"],
  ] as const)("%s stays idle", async (_name, useHook, fn) => {
    const hook = await renderHook(useHook as () => { fetchStatus: string });
    rendered = hook as RenderedHook<unknown>;
    expect(hook.result.current.fetchStatus).toBe("idle");
    expect(api[fn]).not.toHaveBeenCalled();
  });
});

const SEEDED = [
  ["identity-providers", params],
  ["identity-provider", { orgName: "o", idpId: "prod" }],
] as const;
const body = {
  id: "prod",
  displayName: "Prod",
  type: "provision",
  tokenEndpoint: "https://idp.example.com/token",
};

describe.each([
  [
    "useCreateIdp",
    () => hooks.useCreateIdp(),
    { params, body },
    "createIdp",
    [params, body],
    doc,
    [["identity-providers", params]],
    false,
  ],
  [
    "useUpdateIdp",
    () => hooks.useUpdateIdp(),
    { params: { orgName: "o", idpId: "prod" }, body },
    "updateIdp",
    [{ orgName: "o", idpId: "prod" }, body],
    doc,
    SEEDED.map((k) => [...k]),
    false,
  ],
  [
    "useDeleteIdp",
    () => hooks.useDeleteIdp(),
    { orgName: "o", idpId: "prod" },
    "deleteIdp",
    [{ orgName: "o", idpId: "prod" }],
    undefined,
    SEEDED.map((k) => [...k]),
    true,
  ],
] as const)("%s", (_name, useHook, variables, fn, args, answer, invalidated, showsError) => {
  it("calls the API, says so and refreshes what it changed", async () => {
    api[fn].mockResolvedValue(answer);
    const client = testQueryClient();
    seed(client, SEEDED);
    const hook = await renderHook(
      useHook as () => { mutateAsync: (v: never) => Promise<unknown> },
      { client },
    );
    rendered = hook as RenderedHook<unknown>;
    await act(async () => {
      await hook.result.current.mutateAsync(variables as never);
    });
    expect(api[fn]).toHaveBeenCalledWith(...args, ui.getToken);
    expect(ui.pushSnackBar).toHaveBeenCalledWith(expect.objectContaining({ type: "success" }));
    expect(invalidatedKeys(client, SEEDED)).toEqual(invalidated);
  });

  it(showsError ? "shows a failure" : "leaves a failure to the form", async () => {
    api[fn].mockRejectedValue(Object.assign(new Error("HTTP error! status: 409"), { status: 409 }));
    const client = testQueryClient();
    seed(client, SEEDED);
    const hook = await renderHook(
      useHook as () => { mutateAsync: (v: never) => Promise<unknown> },
      { client },
    );
    rendered = hook as RenderedHook<unknown>;
    await act(async () => {
      await hook.result.current.mutateAsync(variables as never).catch(() => undefined);
    });
    if (showsError) {
      expect(ui.pushSnackBar).toHaveBeenCalledWith(expect.objectContaining({ type: "error" }));
    } else {
      expect(ui.pushSnackBar).not.toHaveBeenCalled();
    }
    expect(invalidatedKeys(client, SEEDED)).toEqual([]);
  });
});

describe("useDiscoverIdpEndpoints", () => {
  it("returns the endpoints without a notification either way", async () => {
    const endpoints = { tokenEndpoint: "https://idp.example.com/token" };
    api.discoverIdpEndpoints
      .mockResolvedValueOnce(endpoints)
      .mockRejectedValueOnce(new Error("unreachable"));
    const hook = await renderHook(() => hooks.useDiscoverIdpEndpoints());
    rendered = hook as RenderedHook<unknown>;
    const variables = { params, body: { url: "https://idp.example.com" } };
    let result: unknown;
    await act(async () => {
      result = await hook.result.current.mutateAsync(variables);
    });
    expect(result).toEqual(endpoints);
    expect(api.discoverIdpEndpoints).toHaveBeenCalledWith(params, variables.body, ui.getToken);
    await act(async () => {
      await hook.result.current.mutateAsync(variables).catch(() => undefined);
    });
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
  });
});
