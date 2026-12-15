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
import type { AgentPublicationCardStatus } from "@agent-management-platform/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  invalidatedKeys, renderHook, seed, waitFor, type RenderedHook,
} from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({ getToken: async () => "tok" }));
const api = vi.hoisted(() => ({
  listAgentPublications: vi.fn(),
  getAgentListingCard: vi.fn(),
  saveAgentPublicationDraft: vi.fn(),
  replaceAgentPublicationDraftCard: vi.fn(),
  saveAgentDraftThumbnail: vi.fn(),
  saveAgentDraftLandingPage: vi.fn(),
  deleteAgentDraftContent: vi.fn(),
  publishAgent: vi.fn(),
  unpublishAgent: vi.fn(),
  deprecateAgent: vi.fn(),
  getAgentPublicationDraft: vi.fn(),
  getAgentPublication: vi.fn(),
  getAgentListingThumbnail: vi.fn(),
  getAgentListingLandingPage: vi.fn(),
}));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: () => true,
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
import { POLL_INTERVAL } from "../../shared/utils";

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
});

const agent = { orgName: "acme", projectName: "finance", agentName: "triage" };
const params = { ...agent, portalHandle: "partners" };
const keys = [["agent-publications", agent], ["mcp-proxy-publications", { orgName: "acme" }]] as const;

describe("agent publication hooks", () => {
  it("lists an agent's publications by project and name, and waits for both", async () => {
    api.listAgentPublications.mockResolvedValue({ count: 0, list: [], cardStatus: "READY" });
    const hook = await render(() => hooks.useListAgentPublications(agent));
    await waitFor(() => hook.result.current.data !== undefined);
    expect(api.listAgentPublications).toHaveBeenCalledWith(agent, ui.getToken);

    rendered?.unmount();
    const off = await render(() => hooks.useListAgentPublications({ ...agent, projectName: "" }));
    expect(off.result.current.fetchStatus).toBe("idle");
    expect(api.listAgentPublications).toHaveBeenCalledTimes(1);
  });

  it("reads a listing's card for its tier", async () => {
    api.getAgentListingCard.mockResolvedValue({ name: "Triage" });
    const hook = await render(() => hooks.useGetAgentListingCard(params, "publication"));
    await waitFor(() => hook.result.current.data !== undefined);
    expect(api.getAgentListingCard).toHaveBeenCalledWith(params, "publication", ui.getToken);
  });

  it("saves content step by step, each from the revision the last left", async () => {
    api.saveAgentDraftThumbnail.mockResolvedValue("r2");
    api.saveAgentDraftLandingPage.mockResolvedValue("r3");
    const hook = await render(() => hooks.useSaveAgentDraftContent());
    seed(hook.client, keys);
    const file = new Blob(["png"]);
    let out: unknown;
    await act(async () => {
      out = await hook.result.current.mutateAsync({
        params, thumbnail: { file, name: "a.png" }, landingPage: "# Hi", from: "r1",
      });
    });
    expect(api.saveAgentDraftThumbnail).toHaveBeenCalledWith(params, file, "a.png", ui.getToken, "r1");
    expect(api.saveAgentDraftLandingPage).toHaveBeenCalledWith(params, "# Hi", ui.getToken, "r2");
    expect(out).toBe("r3");
    expect(invalidatedKeys(hook.client, keys)).toEqual([["agent-publications", agent]]);
  });

  it.each([
    ["useSaveAgentPublicationDraft", () => hooks.useSaveAgentPublicationDraft(),
      "saveAgentPublicationDraft", { params, body: { displayName: "T", version: "v1" }, from: null }],
    ["useReplaceAgentPublicationDraftCard", () => hooks.useReplaceAgentPublicationDraftCard(),
      "replaceAgentPublicationDraftCard", { params, body: { name: "T" }, from: "r1" }],
    ["usePublishAgent", () => hooks.usePublishAgent(), "publishAgent", { params, from: "r1" }],
    ["useUnpublishAgent", () => hooks.useUnpublishAgent(), "unpublishAgent", { params, from: "r1" }],
    ["useDeprecateAgent", () => hooks.useDeprecateAgent(), "deprecateAgent", { params, from: "r1" }],
  ] as [string, () => { mutateAsync: (v: unknown) => Promise<unknown> }, keyof typeof api,
    Record<string, unknown>][])(
    "%s sends the revision and refreshes only the agent's publications",
    async (_n, useHook, fn, vars) => {
      api[fn].mockResolvedValue({});
      const hook = await render(useHook);
      seed(hook.client, keys);
      await act(async () => {
        await hook.result.current.mutateAsync(vars);
      });
      const call = api[fn].mock.calls[0];
      expect(call[0]).toEqual(params);
      expect(call[call.length - 1]).toBe(vars.from);
      expect(invalidatedKeys(hook.client, keys)).toEqual([["agent-publications", agent]]);
    },
  );

  it("polls every POLL_INTERVAL only while the agent's card is being fetched", () => {
    const at = (cardStatus: AgentPublicationCardStatus) =>
      hooks.agentCardPollInterval({ data: { count: 0, list: [], cardStatus }, status: "success" });
    expect(POLL_INTERVAL).toBe(5000);
    expect(at("NOT_READY")).toBe(POLL_INTERVAL);
    expect(at("READY")).toBe(false);
    expect(at("NOT_EXPOSED")).toBe(false);
    // Failed for good: nothing changes until someone fixes it, so no polling.
    expect(at("FAILED")).toBe(false);
    // No data, or the last read failed (even with NOT_READY held from before).
    expect(hooks.agentCardPollInterval({})).toBe(false);
    expect(
      hooks.agentCardPollInterval({
        data: { count: 0, list: [], cardStatus: "NOT_READY" },
        status: "error",
      }),
    ).toBe(false);
  });

  it("polls the hook's query at 5 s, stops once the card is read, and resumes on NOT_READY", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const answer = (cardStatus: string) => ({ count: 0, list: [], cardStatus });
    try {
      api.listAgentPublications.mockResolvedValue(answer("NOT_READY"));
      const hook = await render(() => hooks.useListAgentPublications(agent));
      await waitFor(() => hook.result.current.data !== undefined);
      // Polled every 5 s, with no cap: well past five minutes it still polls.
      let calls = api.listAgentPublications.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL);
      });
      expect(api.listAgentPublications.mock.calls.length).toBe(calls + 1);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL * 70);
      });
      calls = api.listAgentPublications.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL);
      });
      expect(api.listAgentPublications.mock.calls.length).toBe(calls + 1);

      // Read: no more polls.
      api.listAgentPublications.mockResolvedValue(answer("READY"));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL);
      });
      await waitFor(() => hook.result.current.data?.cardStatus === "READY");
      calls = api.listAgentPublications.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL * 3);
      });
      expect(api.listAgentPublications.mock.calls.length).toBe(calls);

      // The card source changes and the card is fetched again: polled again.
      api.listAgentPublications.mockResolvedValue(answer("NOT_READY"));
      await act(async () => {
        await hook.client.invalidateQueries({ queryKey: ["agent-publications"] });
      });
      calls = api.listAgentPublications.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL * 2);
      });
      expect(api.listAgentPublications.mock.calls.length).toBe(calls + 2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops polling when a read fails", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      api.listAgentPublications
        .mockResolvedValueOnce({ count: 0, list: [], cardStatus: "NOT_READY" })
        .mockRejectedValue(new Error("away"));
      const hook = await render(() => hooks.useListAgentPublications(agent));
      await waitFor(() => hook.result.current.data !== undefined);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL);
      });
      await waitFor(() => hook.result.current.isError);
      const calls = api.listAgentPublications.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(POLL_INTERVAL * 3);
      });
      expect(api.listAgentPublications.mock.calls.length).toBe(calls);
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([
    ["the draft", () => hooks.useGetAgentPublicationDraft(params), "getAgentPublicationDraft", []],
    ["the live listing", () => hooks.useGetAgentPublication(params), "getAgentPublication", []],
    ["a thumbnail", () => hooks.useGetAgentListingThumbnail(params, "draft"),
      "getAgentListingThumbnail", ["draft"]],
    ["a landing page", () => hooks.useGetAgentListingLandingPage(params, "publication"),
      "getAgentListingLandingPage", ["publication"]],
  ] as [string, () => { data: unknown }, keyof typeof api, string[]][])(
    "reads %s of the agent's listing on a portal",
    async (_what, useHook, fn, tier) => {
      api[fn].mockResolvedValue("x");
      const hook = await render(useHook);
      await waitFor(() => hook.result.current.data !== undefined);
      expect(api[fn]).toHaveBeenCalledWith(params, ...tier, ui.getToken);
    },
  );

  it("doesn't read a listing part without the portal, or when told not to", async () => {
    const noPortal = await render(() => hooks.useGetAgentPublicationDraft({ ...params, portalHandle: "" }));
    expect(noPortal.result.current.fetchStatus).toBe("idle");
    rendered?.unmount();
    const off = await render(() =>
      hooks.useGetAgentListingThumbnail(params, "publication", { enabled: false }));
    expect(off.result.current.fetchStatus).toBe("idle");
    rendered?.unmount();
    const offPage = await render(() =>
      hooks.useGetAgentListingLandingPage(params, "draft", { enabled: false }));
    expect(offPage.result.current.fetchStatus).toBe("idle");
    expect(api.getAgentPublicationDraft).not.toHaveBeenCalled();
    expect(api.getAgentListingThumbnail).not.toHaveBeenCalled();
    expect(api.getAgentListingLandingPage).not.toHaveBeenCalled();
  });

  it("removes the thumbnail and leaves the landing page when only the image is cleared", async () => {
    api.deleteAgentDraftContent.mockResolvedValue("r2");
    const hook = await render(() => hooks.useSaveAgentDraftContent());
    seed(hook.client, keys);
    let out: unknown;
    await act(async () => {
      out = await hook.result.current.mutateAsync({ params, thumbnail: null, from: "r1" });
    });
    expect(api.deleteAgentDraftContent).toHaveBeenCalledWith(params, "thumbnail", ui.getToken, "r1");
    expect(api.saveAgentDraftThumbnail).not.toHaveBeenCalled();
    expect(api.saveAgentDraftLandingPage).not.toHaveBeenCalled();
    expect(out).toBe("r2");
  });

  it("refreshes the publications even when saving content fails", async () => {
    api.saveAgentDraftLandingPage.mockRejectedValue(new Error("too large"));
    const hook = await render(() => hooks.useSaveAgentDraftContent());
    seed(hook.client, keys);
    await act(async () => {
      await expect(
        hook.result.current.mutateAsync({ params, landingPage: "# Hi", from: "r1" }),
      ).rejects.toThrow("too large");
    });
    expect(invalidatedKeys(hook.client, keys)).toEqual([["agent-publications", agent]]);
  });
});
