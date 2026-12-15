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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useNavigate } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmationDialogProvider } from "@agent-management-platform/shared-component";
import { SnackBarProvider } from "@agent-management-platform/views";

const state = vi.hoisted(() => ({
  denied: new Set<string>(),
  gateway: true as boolean | undefined,
  proxy: {} as Record<string, unknown>,
  draft: null as Record<string, unknown> | null,
  live: null as Record<string, unknown> | null,
  draftDefinition: null as Record<string, unknown> | null,
  liveDefinition: null as Record<string, unknown> | null,
  plans: [] as Record<string, unknown>[],
  plansState: undefined as Record<string, unknown> | undefined,
  save: vi.fn(),
  definition: vi.fn(),
  synced: vi.fn(),
  content: vi.fn(),
  publish: vi.fn(),
  unpublish: vi.fn(),
  deprecate: vi.fn(),
  parts: vi.fn(),
  image: null as Blob | null,
  liveDefinitionFails: false,
  refetch: vi.fn(),
  draftState: undefined as Record<string, unknown> | undefined,
  proxyState: undefined as Record<string, unknown> | undefined,
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => !state.denied.has(key),
}));

vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useIsUIModuleInstalled: () => state.gateway,
}));

vi.mock("@agent-management-platform/api-client", () => {
  const loaded = (data: unknown, over: Record<string, unknown> = {}) => ({
    data,
    isSuccess: true,
    isFetching: false,
    isLoading: false,
    isError: false,
    error: null,
    ...over,
  });
  const mutation = (fn: unknown) => ({ mutateAsync: fn, mutate: fn, isPending: false });
  return {
    useTrack: () => ({ track: vi.fn() }),
    isListingChangedError: (err: { body?: { code?: string } }) =>
      err?.body?.code === "PUBLICATION_CHANGED",
    useGetAPIPortal: () => loaded({ handle: "partners", name: "Partners", status: "active" }),
    useGetMCPProxy: () => loaded(state.proxy, state.proxyState),
    // Without an organization the query is off and never loads, as the real one.
    useGetMCPProxyPublicationDraft: (p: { orgName?: string }) =>
      p.orgName
        ? loaded(state.draft, state.draftState)
        : { ...loaded(undefined), isSuccess: false },
    useGetMCPProxyPublication: () => loaded(state.live),
    useGetMCPProxyPublicationDraftDefinition: (_p: unknown, o: { revision?: string }) => {
      state.parts("definition", o.revision);
      return loaded(state.draftDefinition);
    },
    useGetMCPProxyPublicationDefinition: () =>
      state.liveDefinitionFails
        ? {
            ...loaded(undefined),
            isSuccess: false,
            isError: true,
            error: new Error("the service is away"),
            refetch: state.refetch,
          }
        : loaded(state.liveDefinition),
    useGetMCPProxyListingSyncedDefinition: (
      _p: unknown,
      which: string,
      o: { revision?: string },
    ) => {
      state.parts("synced", o.revision);
      return loaded(which === "draft" ? state.draftDefinition : state.liveDefinition);
    },
    useGetMCPProxyListingThumbnail: (_p: unknown, _t: string, o: { revision?: string }) => {
      state.parts("thumbnail", o.revision);
      return loaded(state.image);
    },
    useGetMCPProxyListingLandingPage: (_p: unknown, _t: string, o: { revision?: string }) => {
      state.parts("landing page", o.revision);
      return loaded(null);
    },
    useListMCPProxyPublications: () =>
      loaded({ count: 0, list: [], gatewayUrl: "https://gw.example.com/wiki/mcp" }),
    useListSubscriptionPlans: () =>
      loaded({
        list: state.plans,
        count: state.plans.length,
        pagination: { total: state.plans.length, offset: 0, limit: 100 },
      }, state.plansState),
    useSaveMCPProxyPublicationDraft: () => mutation(state.save),
    useReplaceMCPProxyPublicationDraftDefinition: () => mutation(state.definition),
    useReplaceMCPProxyPublicationDraftSyncedDefinition: () => mutation(state.synced),
    useSaveMCPProxyDraftContent: () => mutation(state.content),
    usePublishMCPProxy: () => mutation(state.publish),
    useUnpublishMCPProxy: () => mutation(state.unpublish),
    useDeprecateMCPProxy: () => mutation(state.deprecate),
  };
});

import { MCPProxyListingPage } from "./MCPProxyListingPage";

const tools = [{ name: "ask" }, { name: "read_wiki" }];
const definition = { tools, resources: [], prompts: [] };
const listing = {
  portalHandle: "partners",
  proxyId: "wiki",
  displayName: "Wiki",
  version: "v1",
  description: "",
  agentVisibility: "VISIBLE",
  productionUrl: "",
  sandboxUrl: "",
  tags: ["docs"],
  labels: [],
  owners: {},
  endpointUrl: "https://gw.example.com/wiki/mcp",
  definition: { tools: 2, resources: 0, prompts: 0 },
  hasThumbnail: false,
  hasLandingPage: false,
  subscriptionPlans: [],
  updatedBy: "admin",
  updatedAt: "2026-12-14T08:00:00Z",
};
const gold = {
  id: "gold",
  displayName: "Gold",
  status: "ACTIVE",
  deprecated: false,
  conditions: [],
};

// Moves to another listing in place, as browser Back does once the user chose to leave.
const OtherListing = () => {
  const navigate = useNavigate();
  return (
    <button onClick={() => navigate("/org/acme/mcp-proxies/view/wiki/publish/other")}>
      other listing
    </button>
  );
};

const page = () => (
  <QueryClientProvider client={new QueryClient()}>
    <MemoryRouter initialEntries={["/org/acme/mcp-proxies/view/wiki/publish/partners"]}>
      <SnackBarProvider>
        <ConfirmationDialogProvider>
          <Routes>
            <Route
              path="/org/:orgId/mcp-proxies/view/:proxyId/publish/:portalHandle"
              element={<><MCPProxyListingPage /><OtherListing /></>}
            />
            <Route path="*" element={<div>elsewhere</div>} />
          </Routes>
        </ConfirmationDialogProvider>
      </SnackBarProvider>
    </MemoryRouter>
  </QueryClientProvider>
);
const renderPage = () => render(page());

const button = (name: string) => screen.getByRole("button", { name });
const openTab = (name: string) => fireEvent.click(screen.getByRole("tab", { name }));

beforeEach(() => {
  vi.clearAllMocks();
  state.denied = new Set();
  state.gateway = true;
  state.proxy = {
    id: "wiki",
    name: "Wiki",
    version: "v1",
    subscriptionPlans: ["gold"],
    endpoints: [{ capabilities: { tools } }],
  };
  state.draft = null;
  state.live = null;
  state.draftDefinition = null;
  state.liveDefinition = null;
  state.liveDefinitionFails = false;
  state.plans = [gold];
  state.plansState = undefined;
  state.draftState = undefined;
  state.proxyState = undefined;
  state.image = null;
  for (const fn of [state.save, state.definition, state.synced, state.content, state.publish]) {
    fn.mockResolvedValue(undefined);
  }
  state.save.mockResolvedValue({ updatedAt: "r1" });
});

describe("MCPProxyListingPage", () => {
  it("fills a first listing from the server, with the plans it offers, and sends it all on publish", async () => {
    renderPage();
    expect(screen.getByLabelText("Production URL (optional)")).toHaveValue("https://gw.example.com/wiki/mcp");
    expect(button("Save draft")).toBeDisabled();
    openTab("Subscription plans");
    expect(screen.getByRole("checkbox", { name: "Gold" })).toHaveAttribute("aria-checked", "true");

    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    const { body } = state.save.mock.calls[0][0];
    expect(body).toMatchObject({
      displayName: "Wiki",
      productionUrl: "https://gw.example.com/wiki/mcp",
      subscriptionPlanIds: ["gold"],
    });
    expect(body).not.toHaveProperty("refreshDefinition");
    expect(state.definition).toHaveBeenCalledWith(expect.objectContaining({ body: definition }));
    expect(state.synced).toHaveBeenCalledWith(expect.objectContaining({ body: definition }));
  });

  it("goes back only once the listings are read again, so the Publish tab shows the new status", async () => {
    let finish = () => {};
    const reread = vi
      .spyOn(QueryClient.prototype, "invalidateQueries")
      .mockReturnValue(new Promise<void>((resolve) => (finish = resolve)));
    renderPage();
    fireEvent.click(button("Publish"));
    await waitFor(() =>
      expect(reread).toHaveBeenCalledWith({ queryKey: ["mcp-proxy-publications"] }),
    );
    expect(state.publish).toHaveBeenCalled();
    expect(screen.queryByText("elsewhere")).not.toBeInTheDocument();
    finish();
    expect(await screen.findByText("elsewhere")).toBeInTheDocument();
    reread.mockRestore();
  });

  it("sends no production URL once it is cleared", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("Production URL (optional)"), { target: { value: "" } });
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.synced).toHaveBeenCalled());
    expect(state.save.mock.calls[0][0].body.productionUrl).toBeUndefined();
  });

  it("shows a draft with no tools yet as empty, and offers the server's", () => {
    state.draft = listing;
    renderPage();
    openTab("Tools");
    expect(screen.getByText("Nothing to list")).toBeInTheDocument();
    expect(button("Publish")).toBeDisabled();
    fireEvent.click(button("Sync"));
    expect(screen.getByText("Selected: 2 of 2")).toBeInTheDocument();
    expect(button("Publish")).toBeEnabled();
  });

  it("keeps saying the server changed while the listing is read again", () => {
    state.draft = listing;
    state.draftDefinition = { ...definition, tools: [{ name: "ask" }] };
    const { rerender } = renderPage();
    openTab("Tools");
    expect(screen.getByText("The MCP server has changed")).toBeInTheDocument();
    // As on coming back to the browser tab.
    state.draftState = { isFetching: true };
    state.proxyState = { isFetching: true };
    rerender(page());
    expect(screen.getByText("The MCP server has changed")).toBeInTheDocument();
  });

  it("opens only once the server's tools are read again, not on a cached copy", () => {
    state.draft = listing;
    state.draftDefinition = definition;
    state.proxyState = { isFetching: true };
    const { rerender } = renderPage();
    expect(screen.queryByRole("tab", { name: /Tools/ })).not.toBeInTheDocument();
    state.proxyState = undefined;
    rerender(page());
    expect(screen.getByRole("tab", { name: /Tools/ })).toBeInTheDocument();
  });

  it("starts a new draft from the live listing, keeping what isn't edited here", async () => {
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED", viewUrl: "https://p" };
    state.liveDefinition = definition;
    renderPage();
    expect(screen.getByText(/^Updated /)).toBeInTheDocument();
    fireEvent.click(button("Draft"));
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.save).toHaveBeenCalled());
    expect(state.save.mock.calls[0][0].body).toMatchObject({ version: "v2", tags: ["docs"] });
  });

  it.each([
    ["deprecated", [{ ...gold, deprecated: true }], ["gold"]],
    ["deleted", [], ["gold"]],
    ["no longer offered by the proxy", [gold], []],
  ])("drops a first draft's %s plan quietly, and publishes without it", async (_why, plans, offered) => {
    state.plans = plans;
    state.proxy = { ...state.proxy, subscriptionPlans: offered };
    state.draft = { ...listing, subscriptionPlans: [{ id: "gold", displayName: "Gold" }] };
    state.draftDefinition = definition;
    renderPage();
    // Not the user's edit.
    expect(button("Save draft")).toBeDisabled();
    openTab("Subscription plans");
    expect(screen.queryByRole("checkbox", { name: "Gold", checked: true })).not.toBeInTheDocument();
    // The saved draft still has the plan, so publishing saves it without the plan first.
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    expect(state.save.mock.calls[0][0].body.subscriptionPlanIds).toEqual([]);
  });

  // As Platform API: a deprecated plan blocks a republish; an inactive or expired one only when the
  // live listing doesn't offer it (the draft selected it after the last publish).
  it.each([
    ["deprecated, offered by the live listing", { deprecated: true }, "Deprecated", true],
    ["inactive, not offered by the live listing", { status: "INACTIVE" }, "Inactive", false],
    ["expired, not offered by the live listing", { expiryTime: "2020-01-01T00:00:00Z" }, "Expired", false],
  ])("keeps a published listing's %s plan ticked, and republishes only once it is cleared", async (_why, change, chip, inLive) => {
    const plans = [{ id: "gold", displayName: "Gold" }];
    state.plans = [{ ...gold, ...change }];
    state.live = {
      ...listing,
      portalName: "Partners",
      status: "PUBLISHED",
      subscriptionPlans: inLive ? plans : [],
    };
    state.liveDefinition = definition;
    state.draft = { ...listing, subscriptionPlans: plans };
    state.draftDefinition = definition;
    renderPage();
    fireEvent.click(button("Draft"));
    expect(button("Save draft")).toBeDisabled();
    fireEvent.click(button("Republish"));
    expect(screen.getByText(/The draft keeps it selected/)).toBeInTheDocument();
    expect(screen.getByText(chip)).toBeInTheDocument();
    expect(state.save).not.toHaveBeenCalled();
    expect(state.publish).not.toHaveBeenCalled();
    expect(screen.getByText(/Clear it in Subscription plans to publish/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "Gold", checked: true }));
    expect(screen.getByRole("checkbox", { name: "Gold" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.queryByText(/Clear it in Subscription plans to publish/)).not.toBeInTheDocument();
    fireEvent.click(button("Republish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    expect(state.save.mock.calls[0][0].body.subscriptionPlanIds).toEqual([]);
  });

  it.each([
    ["inactive", { status: "INACTIVE" }],
    ["expired", { expiryTime: "2020-01-01T00:00:00Z" }],
  ])("republishes a plan the live listing offers although it is %s now", async (_why, change) => {
    const plans = [{ id: "gold", displayName: "Gold" }];
    state.plans = [{ ...gold, ...change }];
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED", subscriptionPlans: plans };
    state.liveDefinition = definition;
    state.draft = { ...listing, subscriptionPlans: plans };
    state.draftDefinition = definition;
    renderPage();
    fireEvent.click(button("Draft"));
    openTab("Subscription plans");
    expect(screen.queryByText(/The draft keeps it selected/)).not.toBeInTheDocument();
    fireEvent.click(button("Republish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    expect(state.save).not.toHaveBeenCalled();
  });

  it("saves a published listing's draft with its retired plan still in it", async () => {
    const plans = [{ id: "gold", displayName: "Gold" }];
    state.plans = [{ ...gold, deprecated: true }];
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED", subscriptionPlans: plans };
    state.liveDefinition = definition;
    state.draft = { ...listing, subscriptionPlans: plans };
    state.draftDefinition = definition;
    renderPage();
    fireEvent.click(button("Draft"));
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.save).toHaveBeenCalled());
    expect(state.save.mock.calls[0][0].body.subscriptionPlanIds).toEqual(["gold"]);
  });

  it("keeps the user's edits when someone else saves the draft, and says so", () => {
    state.draft = listing;
    state.draftDefinition = definition;
    const { rerender } = renderPage();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2-mine" } });
    state.draft = { ...listing, version: "v2-theirs", updatedAt: "2026-12-14T09:00:00Z" };
    rerender(page());
    expect(screen.getByLabelText("Version")).toHaveValue("v2-mine");
    expect(screen.getByText("This listing was changed elsewhere")).toBeInTheDocument();
    // Not while the listing is being read again: the form would take half of it.
    state.draftState = { isFetching: true };
    rerender(page());
    expect(button("Discard my edits")).toBeDisabled();
    state.draftState = undefined;
    rerender(page());
    fireEvent.click(button("Discard my edits"));
    expect(screen.getByLabelText("Version")).toHaveValue("v2-theirs");
    expect(screen.queryByText("This listing was changed elsewhere")).not.toBeInTheDocument();
  });

  it("shows what someone else saved when nothing was edited here", () => {
    state.draft = listing;
    state.draftDefinition = definition;
    const { rerender } = renderPage();
    state.draft = { ...listing, version: "v2-theirs", updatedAt: "2026-12-14T09:00:00Z" };
    rerender(page());
    expect(screen.getByLabelText("Version")).toHaveValue("v2-theirs");
    expect(screen.queryByText("This listing was changed elsewhere")).not.toBeInTheDocument();
  });

  const changed = Object.assign(new Error("changed"), { body: { code: "PUBLICATION_CHANGED" } });
  const theirs = { ...listing, version: "v2-theirs", updatedAt: "2026-12-14T09:00:00Z" };

  it("shows a colleague's save after a failed publish, instead of saving over it", async () => {
    state.draft = listing;
    state.draftDefinition = definition;
    state.publish.mockImplementation(() => {
      state.draft = theirs;
      return Promise.reject(new Error("the portal is away"));
    });
    renderPage();
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(screen.getByLabelText("Version")).toHaveValue("v2-theirs"));
    expect(screen.getByText("the portal is away")).toBeInTheDocument();
    state.publish.mockResolvedValue(undefined);
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalledTimes(2));
    expect(state.save).not.toHaveBeenCalled();
  });

  it("keeps what is typed while the listing is being read again", () => {
    state.draft = listing;
    state.draftDefinition = definition;
    const { rerender } = renderPage();
    state.draftState = { isFetching: true };
    rerender(page());
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2-mine" } });
    state.draftState = undefined;
    state.draft = theirs;
    rerender(page());
    expect(screen.getByLabelText("Version")).toHaveValue("v2-mine");
    expect(screen.getByText("This listing was changed elsewhere")).toBeInTheDocument();
  });

  it("keeps what is typed after a save whose result couldn't be read at once", async () => {
    state.draft = listing;
    state.draftDefinition = definition;
    const { rerender } = renderPage();
    const version = () => screen.getByLabelText("Version");
    fireEvent.change(version(), { target: { value: "v2" } });
    state.save.mockImplementation(() => {
      state.draftState = { isSuccess: false, isError: true, error: new Error("away"), refetch: state.refetch };
      return Promise.resolve({ updatedAt: "r1" });
    });
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(screen.getByText("Draft saved.")).toBeInTheDocument());
    fireEvent.change(version(), { target: { value: "v3" } });
    state.draftState = undefined;
    state.draft = { ...listing, version: "v2", updatedAt: "r1" };
    rerender(page());
    expect(version()).toHaveValue("v3");
    expect(button("Save draft")).toBeEnabled();
    expect(screen.queryByText("This listing was changed elsewhere")).not.toBeInTheDocument();
  });

  it("doesn't take a colleague's save for its own when its own couldn't be read", async () => {
    state.draft = listing;
    state.draftDefinition = definition;
    const { rerender } = renderPage();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
    state.save.mockImplementation(() => {
      state.draftState = { isSuccess: false, isError: true, error: new Error("away") };
      return Promise.resolve({ updatedAt: "r1" });
    });
    state.definition.mockResolvedValue("r2");
    state.synced.mockResolvedValue("r3");
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(screen.getByText("Draft saved.")).toBeInTheDocument());
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v3" } });
    state.draftState = undefined;
    state.draft = theirs;
    rerender(page());
    expect(screen.getByLabelText("Version")).toHaveValue("v3");
    expect(screen.getByText("This listing was changed elsewhere")).toBeInTheDocument();
  });

  it("gives a new draft the live image when the picked one is refused", async () => {
    Object.assign(URL, { createObjectURL: () => "blob:x", revokeObjectURL: vi.fn() });
    state.image = new Blob(["live"], { type: "image/png" });
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED", hasThumbnail: true };
    state.liveDefinition = definition;
    state.content.mockImplementation(({ thumbnail }: { thumbnail: { file: Blob } }) => {
      if (thumbnail.file !== state.image) {
        return Promise.reject(Object.assign(new Error("not an image"), { status: 400 }));
      }
      state.draft = { ...listing, hasThumbnail: true, updatedAt: "r4" };
      state.draftDefinition = definition;
      return Promise.resolve("r4");
    });
    renderPage();
    fireEvent.click(button("Draft"));
    const file = new File(["x"], "a.png", { type: "image/png" });
    fireEvent.change(screen.getByLabelText("Thumbnail image"), { target: { files: [file] } });
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("not an image")).toBeInTheDocument();
    expect(state.content).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(button("Save draft")).toBeDisabled());
    expect(screen.queryByText("This listing was changed elsewhere")).not.toBeInTheDocument();
  });

  it("says the listing changed even when the image was refused first", async () => {
    state.draft = listing;
    state.draftDefinition = definition;
    // Not in jsdom.
    Object.assign(URL, { createObjectURL: () => "blob:x", revokeObjectURL: vi.fn() });
    const refused = Object.assign(new Error("not an image"), { status: 400 });
    state.content.mockImplementation(({ thumbnail }: { thumbnail?: unknown }) => {
      if (thumbnail) return Promise.reject(refused);
      state.draft = theirs;
      return Promise.reject(changed);
    });
    renderPage();
    const file = new File(["x"], "a.png", { type: "image/png" });
    fireEvent.change(screen.getByLabelText("Thumbnail image"), { target: { files: [file] } });
    openTab("Landing page");
    fireEvent.click(button("Create from MCP proxy details"));
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("This listing was changed elsewhere")).toBeInTheDocument();
    expect(screen.getByText(/Someone else changed this listing.*not an image/)).toBeInTheDocument();
  });

  it("keeps its own revision when Publish only saves, for a retired plan", async () => {
    state.plans = [{ ...gold, deprecated: true }];
    state.live = {
      ...listing, portalName: "Partners", status: "PUBLISHED",
      subscriptionPlans: [{ id: "gold", displayName: "Gold" }],
    };
    state.liveDefinition = definition;
    state.draft = { ...listing, subscriptionPlans: [{ id: "gold", displayName: "Gold" }] };
    state.draftDefinition = definition;
    state.definition.mockResolvedValue("r2");
    state.synced.mockResolvedValue("r3");
    state.save.mockImplementation(() => {
      state.draftState = { isSuccess: false, isError: true, error: new Error("away") };
      return Promise.resolve({ updatedAt: "r1" });
    });
    const { rerender } = renderPage();
    fireEvent.click(button("Draft"));
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
    fireEvent.click(button("Republish"));
    expect(await screen.findByText(/Clear it in Subscription plans/)).toBeInTheDocument();
    expect(state.publish).not.toHaveBeenCalled();
    openTab("Details");
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v3" } });
    state.draftState = undefined;
    state.draft = { ...theirs, subscriptionPlans: [{ id: "gold", displayName: "Gold" }] };
    rerender(page());
    expect(screen.getByLabelText("Version")).toHaveValue("v3");
    expect(screen.getByText("This listing was changed elsewhere")).toBeInTheDocument();
  });

  it.each([
    ["Unpublish", "unpublish"],
    ["Deprecate", "deprecate"],
  ] as const)("takes %s as meant for the listing that was confirmed", async (action, call) => {
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED" };
    state.liveDefinition = definition;
    const { rerender } = renderPage();
    if (action === "Deprecate") {
      fireEvent.click(button("More publish actions"));
      fireEvent.click(screen.getByRole("menuitem", { name: /Deprecate/ }));
    }
    fireEvent.click(button(action));
    const dialog = await screen.findByRole("dialog");
    // A colleague republishes while the question is open.
    state.live = { ...state.live, updatedAt: "2026-12-14T09:00:00Z" };
    rerender(page());
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "Wiki" } });
    fireEvent.click(within(dialog).getByRole("button", { name: action }));
    await waitFor(() => expect(state[call]).toHaveBeenCalled());
    expect(state[call].mock.calls[0][0].from).toBe(listing.updatedAt);
  });

  it("reads each part of a listing for the revision shown", () => {
    state.draft = { ...listing, hasLandingPage: true, hasThumbnail: true };
    state.draftDefinition = definition;
    renderPage();
    expect(state.parts).toHaveBeenCalledWith("definition", listing.updatedAt);
    expect(state.parts).toHaveBeenCalledWith("synced", listing.updatedAt);
    expect(state.parts).toHaveBeenCalledWith("thumbnail", listing.updatedAt);
    expect(state.parts).toHaveBeenCalledWith("landing page", listing.updatedAt);
  });

  it("doesn't blame someone else for its own save when the publish after it fails", async () => {
    state.draft = listing;
    state.draftDefinition = definition;
    const { rerender } = renderPage();
    const version = () => screen.getByLabelText("Version");
    fireEvent.change(version(), { target: { value: "v2" } });
    state.publish.mockImplementation(() => {
      state.draftState = { isSuccess: false, isError: true, error: new Error("away") };
      return Promise.reject(new Error("the portal is away"));
    });
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(version()).toBeEnabled());
    expect(await screen.findByText("the portal is away")).toBeInTheDocument();
    fireEvent.change(version(), { target: { value: "v3" } });
    state.draftState = undefined;
    state.draft = { ...listing, version: "v2", updatedAt: "r1" };
    rerender(page());
    expect(version()).toHaveValue("v3");
    expect(screen.queryByText("This listing was changed elsewhere")).not.toBeInTheDocument();
  });

  it("stays on the edited draft when someone else publishes the listing", () => {
    state.draft = listing;
    state.draftDefinition = definition;
    const { rerender } = renderPage();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2-mine" } });
    state.draft = null;
    state.live = { ...theirs, portalName: "Partners", status: "PUBLISHED" };
    state.liveDefinition = definition;
    rerender(page());
    expect(screen.getByLabelText("Version")).toHaveValue("v2-mine");
    expect(screen.getByText("This listing was changed elsewhere")).toBeInTheDocument();
  });

  it("bases each step of a save on the one before, and the publish on the last", async () => {
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED" };
    state.liveDefinition = definition;
    state.definition.mockResolvedValue("r2");
    state.synced.mockResolvedValue("r3");
    state.content.mockResolvedValue("r4");
    renderPage();
    fireEvent.click(button("Draft"));
    openTab("Landing page");
    fireEvent.click(button("Create from MCP proxy details"));
    fireEvent.click(button("Republish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    const from = (fn: ReturnType<typeof vi.fn>) => fn.mock.calls[0][0].from;
    // Without a draft, the change starts from the live listing.
    expect(
      [state.save, state.definition, state.synced, state.content, state.publish].map(from),
    ).toEqual([listing.updatedAt, "r1", "r2", "r3", "r4"]);
  });

  it("publishes an untouched draft only as it was shown", async () => {
    state.draft = listing;
    state.draftDefinition = definition;
    renderPage();
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    expect(state.publish.mock.calls[0][0].from).toBe(listing.updatedAt);
  });

  it.each([
    ["at once", "save"],
    ["halfway", "synced"],
  ] as const)("stops a save someone else got in front of %s, and keeps the edits", async (_when, step) => {
    state.draft = listing;
    state.draftDefinition = definition;
    renderPage();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2-mine" } });
    state[step].mockImplementation(() => {
      state.draft = theirs;
      return Promise.reject(changed);
    });
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("This listing was changed elsewhere")).toBeInTheDocument();
    expect(screen.getByText(/Someone else changed this listing before/)).toBeInTheDocument();
    expect(screen.getByLabelText("Version")).toHaveValue("v2-mine");
    expect(state.content).not.toHaveBeenCalled();
    // Saving again is the user's choice now, from what is there.
    state[step].mockResolvedValue({ updatedAt: "r1" });
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.save.mock.calls.at(-1)?.[0].from).toBe(theirs.updatedAt));
  });

  it("starts afresh on another listing, without the edits of the last", () => {
    state.draft = listing;
    state.draftDefinition = definition;
    renderPage();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2-mine" } });
    state.draft = { ...listing, portalHandle: "other", version: "v7", updatedAt: "2026-12-14T07:00:00Z" };
    fireEvent.click(screen.getByText("other listing"));
    expect(screen.getByLabelText("Version")).toHaveValue("v7");
    expect(button("Save draft")).toBeDisabled();
    expect(screen.queryByText("This listing was changed elsewhere")).not.toBeInTheDocument();
  });

  it("follows the proxy while a new listing is untouched", () => {
    const silver = { ...gold, id: "silver", displayName: "Silver" };
    state.plans = [gold, silver];
    const { rerender } = renderPage();
    state.proxy = { ...state.proxy, subscriptionPlans: ["gold", "silver"] };
    rerender(page());
    expect(button("Save draft")).toBeDisabled();
    openTab("Subscription plans");
    expect(screen.getByRole("checkbox", { name: "Silver" })).toBeChecked();
  });

  it("waits for the organization's plans, and offers to read them again when that fails", () => {
    state.plansState = { data: undefined, isLoading: true, isSuccess: false };
    const { rerender } = renderPage();
    expect(screen.queryByRole("button", { name: "Publish" })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Loading the listing")).toBeInTheDocument();
    state.plansState = {
      data: undefined, isSuccess: false, isError: true, error: new Error("no plans"), refetch: state.refetch,
    };
    rerender(page());
    expect(button("Publish")).toBeDisabled();
    fireEvent.click(button("Try again"));
    expect(state.refetch).toHaveBeenCalled();
  });

  it("publishes a draft whose plans are all usable without saving it again", async () => {
    state.draft = { ...listing, subscriptionPlans: [{ id: "gold", displayName: "Gold" }] };
    state.draftDefinition = definition;
    renderPage();
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    expect(state.save).not.toHaveBeenCalled();
  });

  it("is read only to someone who may only see drafts", () => {
    state.denied = new Set(["api_portal_draft_update", "api_portal_mcp_proxy_publish"]);
    state.draft = listing;
    state.draftDefinition = definition;
    renderPage();
    expect(screen.getByLabelText("Version")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save draft" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Publish" })).not.toBeInTheDocument();
    openTab("Subscription plans");
    expect(screen.getByText(/of 1 plans selected/)).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Gold" })).toHaveAttribute("aria-disabled", "true");
  });

  it("shows only the live listing to someone who can't see drafts", () => {
    state.denied = new Set(["api_portal_draft_read"]);
    const { unmount } = renderPage();
    expect(screen.getByText("Not published here yet")).toBeInTheDocument();
    unmount();
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED" };
    state.liveDefinition = definition;
    renderPage();
    expect(screen.getByLabelText("Version")).toHaveValue("v1");
    expect(button("Draft")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Unpublish" })).not.toBeInTheDocument();
  });

  it("lets someone who may only publish send a saved draft, not make one", () => {
    state.denied = new Set(["api_portal_draft_update"]);
    const { unmount } = renderPage();
    expect(button("Publish")).toBeDisabled();
    unmount();
    state.draft = listing;
    state.draftDefinition = definition;
    renderPage();
    expect(button("Publish")).toBeEnabled();
    expect(button("Save draft")).toBeDisabled();
  });

  it("doesn't call the listing's tools removed when the MCP server can't be read", () => {
    state.proxy = { ...state.proxy, mcpServerUnreadable: true, endpoints: [{}] };
    state.draft = listing;
    state.draftDefinition = definition;
    renderPage();
    openTab("Tools");
    expect(screen.getByText(/tools couldn't be read/)).toBeInTheDocument();
    expect(screen.queryByText(/Removed tool/)).not.toBeInTheDocument();
    expect(screen.queryByText("The MCP server has changed")).not.toBeInTheDocument();
    expect(screen.getByText("Selected: 2 of 2")).toBeInTheDocument();
  });

  it("says the AI Gateway is off instead of loading forever", () => {
    state.gateway = false;
    renderPage();
    expect(screen.getAllByText(/AI Gateway/).length).toBeGreaterThan(0);
    expect(screen.queryByRole("tab", { name: "Details" })).not.toBeInTheDocument();
  });

  it("shows a field's problem once the user leaves it or tries to save, not while typing", () => {
    renderPage();
    const url = screen.getByLabelText("Production URL (optional)");
    const problem = /^Enter a full URL/;
    fireEvent.change(url, { target: { value: "h" } });
    expect(screen.queryByText(problem)).not.toBeInTheDocument();
    fireEvent.blur(url);
    expect(screen.getByText(problem)).toBeInTheDocument();
    fireEvent.change(url, { target: { value: "ht" } });
    expect(screen.queryByText(problem)).not.toBeInTheDocument();
    fireEvent.click(button("Save draft"));
    expect(screen.getByText(problem)).toBeInTheDocument();
    expect(state.save).not.toHaveBeenCalled();
  });

  it("keeps the service's whole reason on the page when publishing fails, until the next try", async () => {
    const reason = `the portal refused the listing: ${"a long reason ".repeat(20).trim()}`;
    state.publish.mockRejectedValueOnce(new Error(reason));
    renderPage();
    fireEvent.click(button("Publish"));
    expect(await screen.findByRole("alert")).toHaveTextContent(reason);
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(screen.queryByText(reason)).not.toBeInTheDocument());
  });

  it("saves the landing page even when the image is refused, and goes back to the saved image", async () => {
    URL.createObjectURL = vi.fn(() => "blob:thumb");
    URL.revokeObjectURL = vi.fn();
    state.content.mockImplementation(async ({ thumbnail }: { thumbnail?: unknown }) => {
      if (thumbnail) throw Object.assign(new Error("not a real image"), { status: 400 });
    });
    renderPage();
    fireEvent.change(screen.getByTestId("listing-thumbnail-input"), {
      target: { files: [new File(["x"], "icon.png", { type: "image/png" })] },
    });
    expect(button("Change thumbnail")).toBeInTheDocument();
    openTab("Landing page");
    fireEvent.click(button("Create from MCP proxy details"));
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("not a real image")).toBeInTheDocument();
    expect(state.content).toHaveBeenCalledWith(
      expect.objectContaining({ landingPage: expect.stringContaining("# Wiki") }),
    );
    // On the Details tab, without the refused image.
    expect(await screen.findByRole("button", { name: "Add thumbnail" })).toBeInTheDocument();
  });

  it("says the published tools couldn't be loaded, not that there are none, and tries again", () => {
    state.draft = listing;
    state.draftDefinition = definition;
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED" };
    state.liveDefinitionFails = true;
    renderPage();
    openTab("Tools");
    expect(screen.getByText("The published tools couldn't be loaded.")).toBeInTheDocument();
    expect(screen.queryByText("Nothing to list")).not.toBeInTheDocument();
    fireEvent.click(button("Try again"));
    expect(state.refetch).toHaveBeenCalled();
  });

  it("shows the action running on its own button, through every call it takes", async () => {
    let finish = () => {};
    state.publish.mockImplementation(async () => {
      state.live = { ...listing, portalName: "Partners", status: "PUBLISHED" };
      state.liveDefinition = definition;
      await new Promise<void>((resolve) => (finish = resolve));
    });
    renderPage();
    fireEvent.click(button("Publish"));
    expect(await screen.findByRole("button", { name: "Publishing…" })).toBeDisabled();
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    // The first publish doesn't flip the page to the published version before it leaves.
    expect(screen.getByTestId("listing-version-draft")).toBeInTheDocument();
    expect(button("Save draft")).toBeDisabled();
    finish();
    expect(await screen.findByText("elsewhere")).toBeInTheDocument();
  });

  it("keeps showing the published listing while it is unpublished, then leaves", async () => {
    let finish = () => {};
    state.live = { ...listing, portalName: "Partners", status: "PUBLISHED" };
    state.liveDefinition = definition;
    // The listing is gone from the service before the page has read everything again.
    state.unpublish.mockImplementation(async () => {
      state.live = null;
      state.draft = listing;
      state.draftDefinition = definition;
      await new Promise<void>((resolve) => (finish = resolve));
    });
    renderPage();
    fireEvent.click(button("Unpublish"));
    fireEvent.change(screen.getByRole("dialog").querySelector("input")!, { target: { value: "Wiki" } });
    const confirm = screen.getAllByRole("button", { name: "Unpublish" }).at(-1)!;
    fireEvent.click(confirm);
    expect(await screen.findByText("Unpublishing…", { selector: ":not([aria-hidden])" })).toBeVisible();
    expect(screen.getByTestId("listing-version-published")).toBeInTheDocument();
    finish();
    expect(await screen.findByText("elsewhere")).toBeInTheDocument();
  });
});
