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
  listOAuth2Keys: vi.fn(),
  getOAuth2Key: vi.fn(),
  createOAuth2Key: vi.fn(),
  updateOAuth2Key: vi.fn(),
  deleteOAuth2Key: vi.fn(),
  generateOAuth2KeyToken: vi.fn(),
}));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../apis/oauth2-keys", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../apis/oauth2-keys")>()),
  ...api,
}));

import * as hooks from "./oauth2-keys";
import type { OAuth2KeyUpdateRequest } from "@agent-management-platform/types";

const doc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "OAuth2Key",
  metadata: { name: "orders", creationTimestamp: "2026-01-01T00:00:00Z" },
  spec: { identityProvider: "prod", properties: { client_name: "Orders" } },
  status: {
    displayName: "Orders",
    identityProviderDisplayName: "Prod",
    consumerKey: "client-1",
    createdBy: "alice",
    updateTimestamp: "2026-01-02T00:00:00Z",
  },
};
const params = { orgName: "o" };
const keyParams = { orgName: "o", keyId: "orders" };

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.resetAllMocks();
});

describe("OAuth2 key queries", () => {
  it("lists keys, filtered as asked, as flat records", async () => {
    api.listOAuth2Keys.mockResolvedValue({ count: 1, list: [doc] });
    const query = { identityProviderId: "prod" };
    const hook = await renderHook(() => hooks.useListOAuth2Keys(params, query));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(api.listOAuth2Keys).toHaveBeenCalledWith(params, ui.getToken, query);
    expect(hook.result.current.data?.list[0]).toMatchObject({
      id: "orders",
      consumerKey: "client-1",
      identityProviderId: "prod",
      createdBy: "alice",
      updatedAt: "2026-01-02T00:00:00Z",
    });
  });

  it("reads one key, leaving a failure to the drawer", async () => {
    api.getOAuth2Key.mockResolvedValueOnce(doc);
    const hook = await renderHook(() => hooks.useGetOAuth2Key(keyParams));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(hook.result.current.data?.properties).toEqual({ client_name: "Orders" });

    api.getOAuth2Key.mockRejectedValue(new Error("HTTP error! status: 502"));
    const failing = await renderHook(() => hooks.useGetOAuth2Key({ orgName: "o", keyId: "other" }));
    await waitFor(() => failing.result.current.isError);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
    failing.unmount();
  });

  it.each([
    ["a list without an org", () => hooks.useListOAuth2Keys({ orgName: "" }), "listOAuth2Keys"],
    [
      "a read without an id",
      () => hooks.useGetOAuth2Key({ orgName: "o", keyId: "" }),
      "getOAuth2Key",
    ],
  ] as const)("%s stays idle", async (_name, useHook, fn) => {
    const hook = await renderHook(useHook as () => { fetchStatus: string });
    rendered = hook as RenderedHook<unknown>;
    expect(hook.result.current.fetchStatus).toBe("idle");
    expect(api[fn]).not.toHaveBeenCalled();
  });
});

const SEEDED = [
  ["oauth2-keys", params, {}],
  ["oauth2-key", keyParams],
] as const;
// The client's input shape, which the API function maps to the wire's spec.identityProvider.
const body: OAuth2KeyUpdateRequest = { identityProviderId: "prod", properties: { client_name: "Orders" } };
const all = SEEDED.map((k) => [...k]);

describe.each([
  [
    "useCreateOAuth2Key",
    () => hooks.useCreateOAuth2Key(),
    { params, body: { id: "orders", ...body } },
    "createOAuth2Key",
    [params, { id: "orders", ...body }],
    doc,
    [all[0]],
    false,
  ],
  [
    "useUpdateOAuth2Key",
    () => hooks.useUpdateOAuth2Key(),
    { params: keyParams, body },
    "updateOAuth2Key",
    [keyParams, body],
    doc,
    all,
    false,
  ],
  [
    "useDeleteOAuth2Key",
    () => hooks.useDeleteOAuth2Key(),
    keyParams,
    "deleteOAuth2Key",
    [keyParams],
    undefined,
    all,
    false,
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

  it(showsError ? "shows a failure" : "leaves a failure to the page", async () => {
    api[fn].mockRejectedValue(Object.assign(new Error("HTTP error! status: 502"), { status: 502 }));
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

describe("useDeleteOAuth2Key", () => {
  it("refreshes the list when the key is already gone, so its row leaves", async () => {
    api.deleteOAuth2Key.mockRejectedValue(Object.assign(new Error("HTTP error! status: 404"), { status: 404 }));
    const client = testQueryClient();
    seed(client, SEEDED);
    const hook = await renderHook(() => hooks.useDeleteOAuth2Key(), { client });
    rendered = hook as RenderedHook<unknown>;
    await act(async () => {
      await hook.result.current.mutateAsync(keyParams).catch(() => undefined);
    });
    expect(invalidatedKeys(client, SEEDED)).toEqual(all);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
  });
});

describe.each([
  [
    "useCreateOAuth2Key",
    () => hooks.useCreateOAuth2Key(),
    { params, body: { id: "orders", ...body } },
    "createOAuth2Key",
  ],
] as const)("%s", (_name, useHook, variables, fn) => {
  it("drops a response that may carry a consumer secret once it is let go", async () => {
    api[fn].mockResolvedValue({ ...doc, status: { ...doc.status, consumerSecret: "s3cret" } });
    const hook = await renderHook(
      useHook as () => { mutateAsync: (v: never) => Promise<unknown>; reset: () => void },
    );
    rendered = hook as RenderedHook<unknown>;
    await act(async () => {
      await hook.result.current.mutateAsync(variables as never);
    });
    expect(hook.client.getMutationCache().getAll()).toHaveLength(1);
    await act(async () => hook.result.current.reset());
    await waitFor(() => hook.client.getMutationCache().getAll().length === 0);
    expect(hook.client.getMutationCache().getAll()).toHaveLength(0);
  });
});

describe("useGenerateOAuth2KeyToken", () => {
  it("returns the token without a notification either way", async () => {
    const token = { accessToken: "at", tokenType: "Bearer", expiresIn: 600 };
    api.generateOAuth2KeyToken
      .mockResolvedValueOnce(token)
      .mockRejectedValueOnce(new Error("HTTP error! status: 400"));
    const hook = await renderHook(() => hooks.useGenerateOAuth2KeyToken());
    rendered = hook as RenderedHook<unknown>;
    const variables = { params: keyParams, body: { consumerSecret: "s" } };
    let result: unknown;
    await act(async () => {
      result = await hook.result.current.mutateAsync(variables);
    });
    expect(result).toEqual(token);
    expect(api.generateOAuth2KeyToken).toHaveBeenCalledWith(keyParams, variables.body, ui.getToken);
    await act(async () => {
      await hook.result.current.mutateAsync(variables).catch(() => undefined);
    });
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
  });

  it("drops the secret and the token from the cache once the result is let go", async () => {
    api.generateOAuth2KeyToken.mockResolvedValueOnce({ accessToken: "at", tokenType: "Bearer" });
    const hook = await renderHook(() => hooks.useGenerateOAuth2KeyToken());
    rendered = hook as RenderedHook<unknown>;
    await act(async () => {
      await hook.result.current.mutateAsync({ params: keyParams, body: { consumerSecret: "s" } });
    });
    expect(hook.client.getMutationCache().getAll()).toHaveLength(1);
    await act(async () => hook.result.current.reset());
    await waitFor(() => hook.client.getMutationCache().getAll().length === 0);
    expect(hook.client.getMutationCache().getAll()).toHaveLength(0);
  });

  it("drops a request let go while pending from the cache once it settles", async () => {
    let answer: (value: unknown) => void = () => undefined;
    api.generateOAuth2KeyToken.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
    const hook = await renderHook(() => hooks.useGenerateOAuth2KeyToken());
    rendered = hook as RenderedHook<unknown>;
    let pending: Promise<unknown> = Promise.resolve();
    await act(async () => {
      pending = hook.result.current.mutateAsync({ params: keyParams, body: { consumerSecret: "s" } });
    });
    // Cancelled from the dialog: nothing observes it, but it has not answered yet.
    await act(async () => hook.result.current.reset());
    expect(hook.client.getMutationCache().getAll()).toHaveLength(1);
    await act(async () => {
      answer({ accessToken: "at", tokenType: "Bearer" });
      await pending;
    });
    await waitFor(() => hook.client.getMutationCache().getAll().length === 0);
    expect(hook.client.getMutationCache().getAll()).toHaveLength(0);
  });

  it("drops a failed request's secret from the cache once it is let go", async () => {
    api.generateOAuth2KeyToken.mockRejectedValueOnce(new Error("HTTP error! status: 400"));
    const hook = await renderHook(() => hooks.useGenerateOAuth2KeyToken());
    rendered = hook as RenderedHook<unknown>;
    await act(async () => {
      await hook.result.current
        .mutateAsync({ params: keyParams, body: { consumerSecret: "s" } })
        .catch(() => undefined);
    });
    await act(async () => hook.result.current.reset());
    await waitFor(() => hook.client.getMutationCache().getAll().length === 0);
    expect(hook.client.getMutationCache().getAll()).toHaveLength(0);
  });
});
