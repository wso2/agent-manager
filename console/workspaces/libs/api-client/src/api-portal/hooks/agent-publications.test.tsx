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

  it("polls the publications only while the agent's card is being fetched", () => {
    const at = (cardStatus: AgentPublicationCardStatus) =>
      hooks.agentCardPollInterval({ count: 0, list: [], cardStatus });
    expect(at("NOT_READY")).toBe(hooks.AGENT_CARD_POLL_MS);
    expect(at("READY")).toBe(false);
    expect(at("NOT_EXPOSED")).toBe(false);
    // Failed for good: nothing changes until someone fixes it, so no polling.
    expect(at("FAILED")).toBe(false);
    expect(hooks.agentCardPollInterval(undefined)).toBe(false);
  });
});
