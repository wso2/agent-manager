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
  invalidatedKeys, renderHook, seed, waitFor, type RenderedHook,
} from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({
  pushSnackBar: vi.fn(),
  hubPresent: true,
  getToken: async () => "tok",
}));
const api = vi.hoisted(() => ({
  listAPIPortals: vi.fn(),
  getAPIPortal: vi.fn(),
  createAPIPortal: vi.fn(),
  updateAPIPortal: vi.fn(),
  deleteAPIPortal: vi.fn(),
  checkAPIPortalConnection: vi.fn(),
  getPortalWebhookSecret: vi.fn(),
  createWebhookSecret: vi.fn(),
  rotateWebhookSecret: vi.fn(),
  deleteWebhookSecret: vi.fn(),
  deleteWebhookSecretVersion: vi.fn(),
}));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
  useIsUIModuleInstalled: (id: string) => (id === "ai-hub" ? ui.hubPresent : true),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/api-portals", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../apis/api-portals")>()),
  ...api,
}));

import * as hooks from "./api-portals";

let rendered: RenderedHook<unknown> | undefined;
async function render<T>(useHook: () => T) {
  const hook = await renderHook(useHook);
  rendered = hook as RenderedHook<unknown>;
  return hook;
}

afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.resetAllMocks();
  ui.hubPresent = true;
});

const org = { orgName: "acme" };
const portalParams = { orgName: "acme", portalHandle: "partners" };
const secretParams = { orgName: "acme", secretId: "s1" };
const portalSecretParams = { orgName: "acme", portalId: "u1" };

// An ApiPortal document as the API serves it, and the flat portal the hooks hand the UI.
const portalDoc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "ApiPortal",
  metadata: { name: "partners", uid: "u1" },
  spec: { displayName: "Partners", url: "https://p.example.com" },
  status: { state: "active" },
};

describe("queries", () => {
  it("useListAPIPortals turns the documents into the flat list", async () => {
    api.listAPIPortals.mockResolvedValue({ count: 1, list: [portalDoc], pagination: { total: 1 } });
    const hook = await render(() => hooks.useListAPIPortals(org));
    await waitFor(() => hook.result.current.data !== undefined);
    expect(api.listAPIPortals).toHaveBeenCalledWith(org, ui.getToken);
    expect(hook.result.current.data?.portals[0]).toMatchObject({ handle: "partners", name: "Partners" });
  });

  it("useGetAPIPortal turns the document into the flat portal", async () => {
    api.getAPIPortal.mockResolvedValue(portalDoc);
    const hook = await render(() => hooks.useGetAPIPortal(portalParams));
    await waitFor(() => hook.result.current.data !== undefined);
    expect(api.getAPIPortal).toHaveBeenCalledWith(portalParams, ui.getToken);
    expect(hook.result.current.data).toMatchObject({ handle: "partners", status: "active" });
  });

  it("useAPIPortalConnection reads the check once, and does not retry a refusal", async () => {
    api.checkAPIPortalConnection.mockResolvedValue({ ok: false, failure: "unauthorized", message: "refused" });
    const hook = await render(() => hooks.useAPIPortalConnection(portalParams));
    await waitFor(() => hook.result.current.data !== undefined);
    expect(hook.result.current.data).toEqual({ ok: false, failure: "unauthorized", message: "refused" });
    expect(api.checkAPIPortalConnection).toHaveBeenCalledTimes(1);
  });

  it("usePortalWebhookSecret finds the portal's secret by the portal's id", async () => {
    api.getPortalWebhookSecret.mockResolvedValue(null);
    const hook = await render(() => hooks.usePortalWebhookSecret(portalSecretParams));
    await waitFor(() => hook.result.current.isSuccess);
    expect(hook.result.current.data).toBeNull();
    expect(api.getPortalWebhookSecret).toHaveBeenCalledWith(portalSecretParams, ui.getToken);
  });

  it.each([
    ["useListAPIPortals without an org", () => hooks.useListAPIPortals({} as never), "listAPIPortals"],
    ["useListAPIPortals when switched off",
      () => hooks.useListAPIPortals(org, { enabled: false }), "listAPIPortals"],
    ["useGetAPIPortal without a handle",
      () => hooks.useGetAPIPortal({ orgName: "acme", portalHandle: "" }), "getAPIPortal"],
    ["useAPIPortalConnection without a handle",
      () => hooks.useAPIPortalConnection({ orgName: "acme", portalHandle: "" }), "checkAPIPortalConnection"],
    ["usePortalWebhookSecret without a portal id",
      () => hooks.usePortalWebhookSecret({ orgName: "acme", portalId: "" }), "getPortalWebhookSecret"],
    ["usePortalWebhookSecret when switched off",
      () => hooks.usePortalWebhookSecret(portalSecretParams, false), "getPortalWebhookSecret"],
  ] as [string, () => { fetchStatus: string }, keyof typeof api][])("%s stays idle", async (_n, useHook, fn) => {
    const hook = await render(useHook);
    expect(hook.result.current.fetchStatus).toBe("idle");
    expect(api[fn]).not.toHaveBeenCalled();
  });

  it("reads nothing while the AI Hub module is not installed", async () => {
    ui.hubPresent = false;
    const hook = await render(() => hooks.useListAPIPortals(org));
    expect(hook.result.current.fetchStatus).toBe("idle");
    expect(api.listAPIPortals).not.toHaveBeenCalled();
  });
});

type Mutation = { mutateAsync: (v: unknown) => Promise<unknown> };

describe("mutations", () => {
  const keys = [
    ["api-portals", org], ["api-portal", portalParams], ["api-portal-connection", portalParams],
    ["webhook-secret", secretParams],
  ] as const;

  async function mutate<V>(useHook: () => { mutateAsync: (v: V) => Promise<unknown> }, vars: V) {
    const hook = await render(useHook);
    seed(hook.client, keys);
    let out: unknown;
    await act(async () => {
      out = await hook.result.current.mutateAsync(vars);
    });
    return { out, invalidated: invalidatedKeys(hook.client, keys), client: hook.client };
  }

  it("useCreateAPIPortal sends the document, refreshes the list, and starts the new portal afresh", async () => {
    api.createAPIPortal.mockResolvedValue(portalDoc);
    const { out, invalidated, client } = await mutate(hooks.useCreateAPIPortal, {
      params: org,
      body: { handle: "partners", name: "Partners", url: "https://p.example.com", sharedKey: "k" },
    });
    expect(api.createAPIPortal.mock.calls[0][1]).toMatchObject({
      kind: "ApiPortal", metadata: { name: "partners" }, spec: { sharedKey: "k" },
    });
    expect(out).toMatchObject({ handle: "partners" });
    expect(invalidated).toEqual([["api-portals", org]]);
    // A handle reused soon after a delete never shows the old portal or its connection.
    expect(client.getQueryData(["api-portal", portalParams])).toMatchObject({ id: "u1" });
    expect(client.getQueryData(["api-portal-connection", portalParams])).toBeUndefined();
  });

  it("useUpdateAPIPortal refreshes the list and the portal, and drops its old connection check", async () => {
    api.updateAPIPortal.mockResolvedValue(portalDoc);
    const { invalidated, client } = await mutate(hooks.useUpdateAPIPortal, {
      params: portalParams, body: { name: "Partners EU" },
    });
    expect(api.updateAPIPortal.mock.calls[0][1]).toMatchObject({ metadata: { name: "partners" } });
    expect(invalidated).toEqual([["api-portals", org], ["api-portal", portalParams]]);
    // A check made with the old URL or key is gone, so the page checks the new one.
    expect(client.getQueryData(["api-portal-connection", portalParams])).toBeUndefined();
  });

  it("useDeleteAPIPortal refreshes the list and the webhook secret, and forgets the portal", async () => {
    api.deleteAPIPortal.mockResolvedValue(undefined);
    const { invalidated, client } = await mutate(hooks.useDeleteAPIPortal, portalParams);
    expect(api.deleteAPIPortal).toHaveBeenCalledWith(portalParams, ui.getToken);
    expect(invalidated).toEqual([["api-portals", org], ["webhook-secret", secretParams]]);
    expect(client.getQueryData(["api-portal", portalParams])).toBeUndefined();
    expect(client.getQueryData(["api-portal-connection", portalParams])).toBeUndefined();
  });

  it.each([
    ["useCreateWebhookSecret", hooks.useCreateWebhookSecret, "createWebhookSecret",
      { orgName: "acme", id: "s1" }],
    ["useRotateWebhookSecret", hooks.useRotateWebhookSecret, "rotateWebhookSecret", secretParams],
    ["useDeleteWebhookSecret", hooks.useDeleteWebhookSecret, "deleteWebhookSecret", secretParams],
    ["useDeleteWebhookSecretVersion", hooks.useDeleteWebhookSecretVersion, "deleteWebhookSecretVersion",
      { ...secretParams, version: 1 }],
  ] as [string, () => Mutation, keyof typeof api, unknown][])(
    "%s calls the API and refreshes the secret",
    async (_n, useHook, fn, vars) => {
      api[fn].mockResolvedValue({ id: "s1" });
      const { invalidated } = await mutate(useHook, vars);
      expect(api[fn]).toHaveBeenCalledWith(vars, ui.getToken);
      expect(invalidated).toEqual([["webhook-secret", secretParams]]);
    },
  );

  it("useRotateWebhookSecret explains a secret that has all its versions", async () => {
    api.rotateWebhookSecret.mockRejectedValue(
      Object.assign(new Error("limit"), { body: { code: "WEBHOOK_SECRET_VERSION_LIMIT" } }),
    );
    const hook = await render(hooks.useRotateWebhookSecret);
    await act(async () => {
      await hook.result.current.mutateAsync(secretParams).catch(() => undefined);
    });
    await waitFor(() => ui.pushSnackBar.mock.calls.length > 0);
    expect(ui.pushSnackBar.mock.calls[0][0]).toMatchObject({
      message: expect.stringContaining("Delete an old version, then rotate"),
    });
  });
});

describe("useCreateWebhookSecret", () => {
  it("explains a secret id taken by something else", async () => {
    api.createWebhookSecret.mockRejectedValue(
      Object.assign(new Error("exists"), { body: { code: "WEBHOOK_SECRET_EXISTS" } }),
    );
    const hook = await render(hooks.useCreateWebhookSecret);
    await act(async () => {
      await hook.result.current.mutateAsync({ id: "partners", referenceId: "u1" }).catch(() => undefined);
    });
    await waitFor(() => ui.pushSnackBar.mock.calls.length > 0);
    expect(ui.pushSnackBar.mock.calls[0][0]).toMatchObject({
      message: expect.stringContaining("already exists for something else"),
    });
  });
});
