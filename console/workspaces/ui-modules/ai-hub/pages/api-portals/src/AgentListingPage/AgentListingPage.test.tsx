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
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmationDialogProvider } from "@agent-management-platform/shared-component";
import { SnackBarProvider } from "@agent-management-platform/views";

const state = vi.hoisted(() => ({
  denied: new Set<string>(),
  gateway: true as boolean | undefined,
  agent: {} as Record<string, unknown>,
  agentNow: {} as Record<string, unknown>,
  agentNowFails: false,
  agentNowFetching: false,
  // The agent's publications through a real query, read again on invalidation.
  agentNowQuery: false,
  refetch: vi.fn(),
  draft: null as Record<string, unknown> | null,
  live: null as Record<string, unknown> | null,
  draftCard: null as Record<string, unknown> | null,
  liveCard: null as Record<string, unknown> | null,
  liveCardFails: false,
  livePageFails: false,
  draftPageFails: false,
  thumbFails: [] as string[],
  contentRefetch: vi.fn(),
  draftFails: false,
  portalStatus: "active",
  image: null as Blob | null,
  page: null as string | null,
  save: vi.fn(),
  card: vi.fn(),
  content: vi.fn(),
  publish: vi.fn(),
  unpublish: vi.fn(),
  deprecate: vi.fn(),
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => !state.denied.has(key),
}));

vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useIsUIModuleInstalled: () => state.gateway,
}));

vi.mock("@agent-management-platform/api-client", async (importOriginal) => {
  const real = await importOriginal<Record<string, unknown>>();
  const rq = await import("@tanstack/react-query");
  const loaded = (data: unknown) => ({
    data,
    isSuccess: true,
    isFetching: false,
    isLoading: false,
    isError: false,
    error: null,
  });
  const failed = (message: string) => ({
    ...loaded(undefined),
    isSuccess: false,
    isError: true,
    error: new Error(message),
  });
  const mutation = (fn: unknown) => ({ mutateAsync: fn, mutate: fn, isPending: false });
  return {
    useTrack: () => ({ track: vi.fn() }),
    isListingChangedError: real.isListingChangedError,
    isListingHandleTakenError: real.isListingHandleTakenError,
    isNestedTooDeeply: real.isNestedTooDeeply,
    CARD_TOO_DEEP_MESSAGE: real.CARD_TOO_DEEP_MESSAGE,
    MAX_AGENT_CARD_DEPTH: real.MAX_AGENT_CARD_DEPTH,
    apiPortalErrorMessage: real.apiPortalErrorMessage,
    useGetAPIPortal: () => loaded({ handle: "partners", name: "Partners", status: state.portalStatus }),
    useGetAgent: () => loaded(state.agent),
    useListAgentPublications: () =>
      state.agentNowQuery
        ? rq.useQuery({ queryKey: ["agent-publications", "now"], queryFn: async () => state.agentNow })
        : state.agentNowFails
        ? {
            ...loaded(undefined),
            isSuccess: false,
            isError: true,
            error: new Error("the agent catalog is away"),
            refetch: state.refetch,
          }
        : { ...loaded(state.agentNow), isFetching: state.agentNowFetching },
    useGetAgentPublicationDraft: (p: { orgName?: string }) =>
      state.draftFails
        ? {
            ...loaded(undefined),
            isSuccess: false,
            isError: true,
            error: new Error("the drafts are away"),
            refetch: state.refetch,
          }
        : p.orgName
          ? loaded(state.draft)
          : { ...loaded(undefined), isSuccess: false },
    useGetAgentPublication: () => loaded(state.live),
    useGetAgentListingCard: (_p: unknown, tier: string) =>
      tier === "publication" && state.liveCardFails
        ? { ...loaded(undefined), isSuccess: false, isError: true, error: new Error("card away") }
        : loaded(tier === "draft" ? state.draftCard : state.liveCard),
    useGetAgentListingThumbnail: (_p: unknown, tier: string) =>
      state.thumbFails.includes(tier)
        ? { ...failed("image away"), refetch: state.contentRefetch }
        : loaded(state.image),
    useGetAgentListingLandingPage: (_p: unknown, tier: string) =>
      (tier === "publication" && state.livePageFails) || (tier === "draft" && state.draftPageFails)
        ? { ...failed("page away"), refetch: state.contentRefetch }
        : loaded(state.page),
    useSaveAgentPublicationDraft: () => mutation(state.save),
    useReplaceAgentPublicationDraftCard: () => mutation(state.card),
    useSaveAgentDraftContent: () => mutation(state.content),
    usePublishAgent: () => mutation(state.publish),
    useUnpublishAgent: () => mutation(state.unpublish),
    useDeprecateAgent: () => mutation(state.deprecate),
  };
});

import { AgentListingPage } from "./AgentListingPage";

const card = {
  name: "Invoice triage",
  version: "2.1.0",
  description: "Sorts invoices.",
  url: "https://gw.example.com/a2a/triage",
  skills: [{ id: "sort", name: "Sort invoices", description: "Sorts them" }],
};
const listing = {
  portalHandle: "partners",
  projectName: "finance",
  agentName: "triage",
  displayName: "Triage",
  version: "v1",
  description: "",
  agentVisibility: "VISIBLE",
  productionUrl: "https://gw.example.com/a2a/triage",
  sandboxUrl: "",
  cardUrl: "https://gw.example.com/a2a/triage/.well-known/agent-card.json",
  tags: ["finance"],
  labels: [],
  owners: {},
  endpointUrl: "https://gw.example.com/a2a/triage",
  agentCard: { name: "Invoice triage", version: "2.1.0", description: "", skills: [] },
  hasThumbnail: false,
  hasLandingPage: false,
  updatedBy: "admin",
  updatedAt: "2026-12-15T08:00:00Z",
};
const PATH = "/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/publish/:portalHandle";

const renderPage = (client = new QueryClient()) =>
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/org/acme/project/finance/agents/triage/environment/default/publish/partners"]}>
        <SnackBarProvider>
          <ConfirmationDialogProvider>
            <Routes>
              <Route path={PATH} element={<AgentListingPage />} />
              <Route path="*" element={<div>elsewhere</div>} />
            </Routes>
          </ConfirmationDialogProvider>
        </SnackBarProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );

const button = (name: string) => screen.getByRole("button", { name });
const openTab = (name: string) => fireEvent.click(screen.getByRole("tab", { name }));

beforeEach(() => {
  vi.clearAllMocks();
  state.denied = new Set();
  state.gateway = true;
  state.agent = { name: "triage", displayName: "Triage agent", provisioning: { type: "external" } };
  state.agentNow = {
    count: 0,
    list: [],
    cardStatus: "READY",
    agentUrl: "https://gw.example.com/a2a/triage",
    cardUrl: "https://gw.example.com/a2a/triage/.well-known/agent-card.json",
    agentCard: card,
  };
  state.agentNowFails = false;
  state.agentNowFetching = false;
  state.agentNowQuery = false;
  state.draft = null;
  state.live = null;
  state.draftCard = null;
  state.liveCard = null;
  state.liveCardFails = false;
  state.livePageFails = false;
  state.draftPageFails = false;
  state.thumbFails = [];
  state.draftFails = false;
  state.portalStatus = "active";
  state.image = null;
  state.page = null;
  // Not in jsdom.
  Object.assign(URL, { createObjectURL: () => "blob:x", revokeObjectURL: vi.fn() });
  for (const fn of [state.card, state.content, state.publish, state.unpublish, state.deprecate]) {
    fn.mockResolvedValue(undefined);
  }
  state.save.mockResolvedValue({ updatedAt: "r1" });
  state.card.mockResolvedValue("r2");
});

describe("AgentListingPage", () => {
  it("fills a new listing from the agent and saves the details, then its card, on publish", async () => {
    renderPage();
    expect(screen.getByLabelText("Name")).toHaveValue("Invoice triage");
    expect(screen.getByLabelText("Version")).toHaveValue("2.1.0");
    expect(screen.getByLabelText("Production URL")).toHaveValue(
      "https://gw.example.com/a2a/triage",
    );
    // The card URL isn't edited here: it comes from the agent.
    expect(screen.queryByLabelText(/Agent Card URL/)).not.toBeInTheDocument();
    expect(button("Save draft")).toBeDisabled();

    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    const saved = state.save.mock.calls[0][0];
    // A new draft: created only if there is none yet.
    expect(saved.from).toBeNull();
    expect(saved.body).toMatchObject({
      displayName: "Invoice triage",
      version: "2.1.0",
      productionUrl: "https://gw.example.com/a2a/triage",
      cardUrl: "https://gw.example.com/a2a/triage/.well-known/agent-card.json",
    });
    expect(saved.body).not.toHaveProperty("subscriptionPlanIds");
    // The card the page shows, from the revision the details left.
    expect(state.card).toHaveBeenCalledWith(expect.objectContaining({ body: card, from: "r1" }));
    expect(state.publish).toHaveBeenCalledWith(expect.objectContaining({ from: "r2" }));
  });

  it("doesn't send the card again when the draft holds the same one, in any key order", async () => {
    state.draft = listing;
    const { name, ...rest } = card;
    state.draftCard = { ...rest, name };
    renderPage();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.save).toHaveBeenCalled());
    expect(state.save.mock.calls[0][0].from).toBe(listing.updatedAt);
    expect(state.save.mock.calls[0][0].body).toMatchObject({ version: "v2", tags: ["finance"] });
    expect(state.card).not.toHaveBeenCalled();
  });

  it("offers the agent's current card when the draft holds another, and saves it once loaded", async () => {
    state.draft = listing;
    state.draftCard = { name: "Invoice triage", version: "2.0.0" };
    renderPage();
    // Above the tabs, so it is seen on Details before Publish sends the old card.
    expect(screen.getByText(/has changed since this listing was saved/)).toBeInTheDocument();
    openTab("Agent Card");
    // Offered once, not again inside the tab.
    expect(screen.getAllByRole("button", { name: "Load the current Agent Card" })).toHaveLength(1);
    fireEvent.click(button("Load the current Agent Card"));
    expect(screen.queryByText(/has changed since this listing was saved/)).not.toBeInTheDocument();
    expect(screen.getByText("Sort invoices")).toBeInTheDocument();
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.card).toHaveBeenCalled());
    expect(state.card.mock.calls[0][0].body).toEqual(card);
  });

  it("says why it can't publish when neither the listing nor the agent has a card", () => {
    state.agentNow = { count: 0, list: [], cardStatus: "NOT_READY", agentUrl: "https://gw.example.com/a2a/triage" };
    renderPage();
    expect(screen.getByText("The Agent Card hasn't been fetched yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to A2A settings" })).toHaveAttribute(
      "href",
      "/org/acme/project/finance/agents/triage/configure?tab=a2a&env=default",
    );
    expect(button("Publish")).toBeDisabled();
  });

  it("keeps a listing that holds a card publishable while the agent's can't be read", async () => {
    state.agentNow = { count: 1, list: [], cardStatus: "NOT_EXPOSED" };
    state.draft = listing;
    state.draftCard = card;
    renderPage();
    expect(screen.queryByText("The agent's card can't be read")).not.toBeInTheDocument();
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    expect(state.publish).toHaveBeenCalledWith(
      expect.objectContaining({ from: listing.updatedAt }),
    );
  });

  it("needs a production URL to publish, not to save", async () => {
    state.draft = { ...listing, productionUrl: "" };
    state.draftCard = card;
    renderPage();
    fireEvent.click(button("Publish"));
    expect(await screen.findByText("Enter the URL A2A clients call to publish")).toBeInTheDocument();
    expect(state.publish).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.save).toHaveBeenCalled());
  });

  it("says plainly when the AI Hub doesn't take agents", async () => {
    state.draft = listing;
    state.draftCard = card;
    state.publish.mockRejectedValue(
      Object.assign(new Error("conflict"), { body: { code: "API_PORTAL_AGENTS_NOT_ENABLED" } }),
    );
    renderPage();
    fireEvent.click(button("Publish"));
    expect(
      await screen.findByText(/doesn't take agents. Turn on agents in the portal first/),
    ).toBeInTheDocument();
  });

  it("is read only for those who may neither save nor publish", () => {
    state.denied = new Set(["api_portal_draft_update", "api_portal_agent_publish"]);
    state.draft = listing;
    state.draftCard = card;
    renderPage();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Publish" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save draft" })).not.toBeInTheDocument();
  });

  it("offers the agent's card above the tabs when the draft holds none, and publishes once loaded", async () => {
    state.draft = listing;
    state.draftCard = null;
    renderPage();
    expect(screen.getByText("This listing has no Agent Card yet")).toBeInTheDocument();
    expect(button("Publish")).toBeDisabled();
    fireEvent.click(button("Load the current Agent Card"));
    expect(screen.queryByText("This listing has no Agent Card yet")).not.toBeInTheDocument();
    expect(button("Publish")).toBeEnabled();
    fireEvent.click(button("Publish"));
    await waitFor(() => expect(state.publish).toHaveBeenCalled());
    expect(state.card).toHaveBeenCalledWith(expect.objectContaining({ body: card }));
  });

  it("says when the agent can't be read, with a retry, instead of an empty form", () => {
    state.agentNowFails = true;
    renderPage();
    expect(screen.getByText("Part of this listing couldn't be loaded")).toBeInTheDocument();
    expect(screen.getByText("the agent catalog is away")).toBeInTheDocument();
    fireEvent.click(button("Try again"));
    expect(state.refetch).toHaveBeenCalled();
  });

  it("says when fetching the card failed for good, and keeps Publish off", () => {
    state.agentNow = { count: 0, list: [], cardStatus: "FAILED" };
    renderPage();
    expect(screen.getByText("The Agent Card couldn't be fetched")).toBeInTheDocument();
    expect(
      screen.getByText(/Check the card URL in the agent's A2A settings, then refresh/),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to A2A settings" })).toHaveAttribute(
      "href",
      "/org/acme/project/finance/agents/triage/configure?tab=a2a&env=default",
    );
    expect(button("Publish")).toBeDisabled();
  });

  it("keeps a new listing editable while the agent is read again in the background", () => {
    state.agentNow = { ...state.agentNow, cardStatus: "NOT_READY", agentCard: undefined };
    state.agentNowFetching = true;
    renderPage();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Triage v2" } });
    expect(screen.getByLabelText("Name")).toBeEnabled();
    expect(button("Save draft")).toBeEnabled();
  });

  it("links the card notes to the default environment's A2A settings", () => {
    state.agentNow = { count: 0, list: [], cardStatus: "NOT_EXPOSED" };
    renderPage();
    expect(screen.getByRole("link", { name: "Go to A2A settings" })).toHaveAttribute(
      "href",
      "/org/acme/project/finance/agents/triage/configure?tab=a2a&env=default",
    );
  });

  it("shows the production URL as needed to publish, not optional", () => {
    renderPage();
    expect(screen.queryByLabelText("Production URL (optional)")).not.toBeInTheDocument();
    expect(screen.getByText("Needed to publish")).toBeInTheDocument();
  });

  it("explains that only external agents are published", () => {
    state.agent = { name: "triage", provisioning: { type: "internal" } };
    renderPage();
    expect(screen.getByText("Only external A2A agents can be published")).toBeInTheDocument();
  });

  const published = { ...listing, portalName: "Partners", status: "PUBLISHED", viewUrl: "https://hub/agents/triage" };
  const changed = Object.assign(new Error("changed"), { body: { code: "PUBLICATION_CHANGED" } });
  const pickImage = () =>
    fireEvent.change(screen.getByTestId("listing-thumbnail-input"), {
      target: { files: [new File(["x"], "icon.png", { type: "image/png" })] },
    });
  const typeToConfirm = (text: string) =>
    fireEvent.change(screen.getByRole("dialog").querySelector("input")!, { target: { value: text } });

  it("unpublishes the listing the user confirmed, then goes back", async () => {
    state.live = published;
    state.liveCard = card;
    renderPage();
    expect(screen.getByRole("link", { name: /View in portal/ })).toHaveAttribute(
      "href",
      "https://hub/agents/triage",
    );
    fireEvent.click(button("Unpublish"));
    typeToConfirm("Triage");
    fireEvent.click(screen.getAllByRole("button", { name: "Unpublish" }).at(-1)!);
    expect(await screen.findByText("elsewhere")).toBeInTheDocument();
    expect(state.unpublish).toHaveBeenCalledWith(
      expect.objectContaining({ from: published.updatedAt }),
    );
  });

  it("deprecates the listing the user confirmed, then goes back", async () => {
    state.live = published;
    state.liveCard = card;
    renderPage();
    fireEvent.click(button("More publish actions"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Deprecate/ }));
    fireEvent.click(button("Deprecate"));
    typeToConfirm("Triage");
    fireEvent.click(screen.getAllByRole("button", { name: "Deprecate" }).at(-1)!);
    expect(await screen.findByText("elsewhere")).toBeInTheDocument();
    expect(state.deprecate).toHaveBeenCalledWith(
      expect.objectContaining({ from: published.updatedAt }),
    );
  });

  it("keeps the page and says why when unpublishing fails", async () => {
    state.live = published;
    state.liveCard = card;
    state.unpublish.mockRejectedValue(new Error("the AI Hub is away"));
    renderPage();
    fireEvent.click(button("Unpublish"));
    typeToConfirm("Triage");
    fireEvent.click(screen.getAllByRole("button", { name: "Unpublish" }).at(-1)!);
    expect(await screen.findByText("the AI Hub is away")).toBeInTheDocument();
    expect(screen.queryByText("elsewhere")).not.toBeInTheDocument();
  });

  it("shows the published version read only, and its card and landing page", () => {
    state.live = { ...published, hasLandingPage: true, description: "Live one" };
    state.liveCard = card;
    state.page = "# Live page";
    renderPage();
    expect(screen.getByTestId("listing-version-published")).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    expect(screen.getByLabelText("Name")).toHaveValue("Triage");
    openTab("Agent Card");
    expect(screen.getByText(/The Agent Card Partners has now\./)).toBeInTheDocument();
    expect(screen.getByText("Sort invoices")).toBeInTheDocument();
    openTab("Landing page");
    expect(screen.getByText("Live page")).toBeInTheDocument();
  });

  it("says when the published card or landing page can't be loaded", () => {
    // With a draft, the published parts are read only when that version is shown.
    state.draft = listing;
    state.draftCard = card;
    state.live = { ...published, hasLandingPage: true };
    state.liveCardFails = true;
    state.livePageFails = true;
    renderPage();
    openTab("Agent Card");
    expect(screen.getByText("The published Agent Card couldn't be loaded.")).toBeInTheDocument();
    openTab("Landing page");
    expect(screen.getByText("The published landing page couldn't be loaded.")).toBeInTheDocument();
  });

  it("saves a picked thumbnail and a landing page made from the details", async () => {
    state.draft = listing;
    state.draftCard = card;
    state.content.mockResolvedValue("r3");
    renderPage();
    pickImage();
    expect(button("Change thumbnail")).toBeInTheDocument();
    openTab("Landing page");
    fireEvent.click(button("Create from agent details"));
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.content).toHaveBeenCalledTimes(2));
    const [image, page] = state.content.mock.calls.map((c) => c[0]);
    expect(image.thumbnail.name).toBe("icon.png");
    expect(image.from).toBe("r1");
    expect(page.landingPage).toContain("# Triage");
    expect(page.landingPage).toContain("- **Sort invoices**: Sorts them");
    expect(page.from).toBe("r3");
  });

  it("removes the saved thumbnail", async () => {
    state.draft = { ...listing, hasThumbnail: true };
    state.draftCard = card;
    state.image = new Blob(["png"], { type: "image/png" });
    renderPage();
    fireEvent.click(button("Remove thumbnail"));
    expect(button("Add thumbnail")).toBeInTheDocument();
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.content).toHaveBeenCalled());
    expect(state.content.mock.calls[0][0].thumbnail).toBeNull();
  });

  it("saves the landing page even when the image is refused, and goes back to the saved image", async () => {
    state.draft = listing;
    state.draftCard = card;
    state.content.mockImplementation(async ({ thumbnail }: { thumbnail?: unknown }) => {
      if (thumbnail) throw Object.assign(new Error("not a real image"), { status: 400 });
      return "r3";
    });
    renderPage();
    pickImage();
    openTab("Landing page");
    fireEvent.click(button("Create from agent details"));
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("not a real image")).toBeInTheDocument();
    expect(state.content).toHaveBeenCalledWith(
      expect.objectContaining({ landingPage: expect.stringContaining("# Triage") }),
    );
    // Back on the Details tab, without the refused image.
    expect(await screen.findByRole("button", { name: "Add thumbnail" })).toBeInTheDocument();
  });

  it("gives a new draft the live image when the picked one is refused", async () => {
    state.live = { ...published, hasThumbnail: true };
    state.liveCard = card;
    state.image = new Blob(["live"], { type: "image/png" });
    state.content.mockImplementation(({ thumbnail }: { thumbnail: { file: Blob } }) =>
      thumbnail.file === state.image
        ? Promise.resolve("r4")
        : Promise.reject(Object.assign(new Error("not an image"), { status: 400 })),
    );
    renderPage();
    fireEvent.click(button("Draft"));
    pickImage();
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("not an image")).toBeInTheDocument();
    expect(state.content).toHaveBeenCalledTimes(2);
    expect(state.content.mock.calls[1][0].thumbnail.file).toBe(state.image);
  });

  it("keeps the saved image after a save whose landing page failed, and sends only the page again", async () => {
    state.draft = listing;
    state.draftCard = card;
    state.content.mockImplementation(async ({ thumbnail }: { thumbnail?: unknown }) => {
      if (thumbnail) {
        state.draft = { ...listing, hasThumbnail: true, updatedAt: "r3" };
        return "r3";
      }
      throw new Error("the page is too long");
    });
    renderPage();
    pickImage();
    openTab("Landing page");
    fireEvent.click(button("Create from agent details"));
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("the page is too long")).toBeInTheDocument();
    openTab("Details");
    // The picked image is the one the draft now holds: still shown, not sent again.
    expect(button("Change thumbnail")).toBeInTheDocument();
    state.content.mockClear();
    state.content.mockResolvedValue("r4");
    fireEvent.click(button("Save draft"));
    await waitFor(() => expect(state.content).toHaveBeenCalledTimes(1));
    expect(state.content.mock.calls[0][0]).toMatchObject({ landingPage: expect.any(String) });
    expect(state.content.mock.calls[0][0]).not.toHaveProperty("thumbnail");
  });

  it("keeps the edits when someone else saved first, and can discard them", async () => {
    state.draft = listing;
    state.draftCard = card;
    state.save.mockImplementation(() => {
      state.draft = { ...listing, version: "v2-theirs", updatedAt: "2026-12-15T09:00:00Z" };
      return Promise.reject(changed);
    });
    renderPage();
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2-mine" } });
    fireEvent.click(button("Save draft"));
    expect(await screen.findByText("This listing was changed elsewhere")).toBeInTheDocument();
    expect(screen.getByText(/Someone else changed this listing/)).toBeInTheDocument();
    expect(screen.getByLabelText("Version")).toHaveValue("v2-mine");
    fireEvent.click(button("Discard my edits"));
    expect(screen.getByLabelText("Version")).toHaveValue("v2-theirs");
  });

  it("says a listing isn't published yet to someone who can't see drafts", () => {
    state.denied = new Set(["api_portal_draft_read"]);
    renderPage();
    expect(screen.getByText("Not published here yet")).toBeInTheDocument();
  });

  it("says when the AI Hub isn't active, and keeps Publish off", () => {
    state.portalStatus = "inactive";
    renderPage();
    expect(screen.getByText("This AI Hub is inactive")).toBeInTheDocument();
    expect(button("Publish")).toBeDisabled();
  });

  it("says the listing couldn't be loaded, with a retry, before anything is shown", () => {
    state.draftFails = true;
    renderPage();
    expect(screen.getByText("Couldn't load this listing")).toBeInTheDocument();
    fireEvent.click(button("Try again"));
    expect(state.refetch).toHaveBeenCalled();
  });

  it("says the AI Gateway is off instead of loading forever", () => {
    state.gateway = false;
    renderPage();
    expect(screen.getAllByText(/AI Gateway/).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: "Publish" })).not.toBeInTheDocument();
  });

  it("keeps what is typed when a poll finds the agent's card, and updates the card notes", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    state.agentNowQuery = true;
    state.agentNow = {
      count: 0,
      list: [],
      cardStatus: "NOT_READY",
      agentUrl: "https://gw.example.com/a2a/triage",
    };
    renderPage(client);
    expect(await screen.findByText("The Agent Card hasn't been fetched yet")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "My triage" } });

    // The next poll: the card has been fetched.
    state.agentNow = { ...state.agentNow, cardStatus: "READY", agentCard: card };
    await client.invalidateQueries({ queryKey: ["agent-publications", "now"] });

    await waitFor(() =>
      expect(screen.queryByText("The Agent Card hasn't been fetched yet")).not.toBeInTheDocument(),
    );
    expect(screen.getByLabelText("Name")).toHaveValue("My triage");
    // The form doesn't take the card on its own while edited: it is offered.
    expect(screen.getByText("This listing has no Agent Card yet")).toBeInTheDocument();
    fireEvent.click(button("Load the current Agent Card"));
    expect(button("Publish")).toBeEnabled();
    expect(screen.getByLabelText("Name")).toHaveValue("My triage");
  });

  const handleTaken = Object.assign(new Error("HTTP error! status: 409"), {
    status: 409,
    body: { code: "API_PORTAL_LISTING_HANDLE_TAKEN" },
  });

  it("saves the draft again for a new handle when another agent's listing holds it, then publishes", async () => {
    state.draft = listing;
    state.draftCard = card;
    state.save.mockResolvedValue({ updatedAt: "r5" });
    state.publish.mockRejectedValueOnce(handleTaken).mockResolvedValueOnce(undefined);
    renderPage();
    fireEvent.click(button("Publish"));
    expect(await screen.findByText("elsewhere")).toBeInTheDocument();
    // Untouched draft: published as shown, then saved once as it is, then published from there.
    expect(state.publish.mock.calls[0][0].from).toBe(listing.updatedAt);
    expect(state.save).toHaveBeenCalledTimes(1);
    expect(state.save.mock.calls[0][0]).toMatchObject({
      from: listing.updatedAt,
      body: { displayName: "Triage", version: "v1", tags: ["finance"] },
    });
    expect(state.publish.mock.calls[1][0].from).toBe("r5");
  });

  it("says why when publishing still fails after saving for a new handle", async () => {
    state.draft = listing;
    state.draftCard = card;
    state.save.mockResolvedValue({ updatedAt: "r5" });
    state.publish.mockRejectedValue(handleTaken);
    renderPage();
    fireEvent.click(button("Publish"));
    expect(
      await screen.findByText(
        "Another agent's listing on this AI Hub uses this name. Publish again to get a new one.",
      ),
    ).toBeInTheDocument();
    // Once only.
    expect(state.save).toHaveBeenCalledTimes(1);
    expect(state.publish).toHaveBeenCalledTimes(2);
    expect(screen.queryByText("elsewhere")).not.toBeInTheDocument();
  });

  it("says the card changed above the tabs to someone who can't load it, without the button", () => {
    state.denied = new Set(["api_portal_draft_update"]);
    state.draft = listing;
    state.draftCard = { name: "Invoice triage", version: "2.0.0" };
    renderPage();
    expect(screen.getByText(/has changed since this listing was saved/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load the current Agent Card" })).not.toBeInTheDocument();
  });

  it("still says an action worked after the user left the page, without pulling them back", async () => {
    let finish = () => {};
    state.live = published;
    state.liveCard = card;
    state.unpublish.mockImplementation(
      () => new Promise<void>((resolve) => (finish = resolve)),
    );
    const Where = () => <div data-testid="where">{useLocation().pathname}</div>;
    const start = "/org/acme/project/finance/agents/triage/environment/default/publish/partners";
    const client = new QueryClient();
    const tree = (shown: boolean) => (
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[start]}>
          <SnackBarProvider>
            <ConfirmationDialogProvider>
              {shown ? (
                <Routes>
                  <Route path={PATH} element={<AgentListingPage />} />
                </Routes>
              ) : (
                <div>another page</div>
              )}
              <Where />
            </ConfirmationDialogProvider>
          </SnackBarProvider>
        </MemoryRouter>
      </QueryClientProvider>
    );
    const { rerender } = render(tree(true));
    fireEvent.click(button("Unpublish"));
    typeToConfirm("Triage");
    fireEvent.click(screen.getAllByRole("button", { name: "Unpublish" }).at(-1)!);
    await waitFor(() => expect(state.unpublish).toHaveBeenCalled());
    // The user goes elsewhere while it runs.
    rerender(tree(false));
    finish();
    expect(await screen.findByText("Unpublished from Partners.")).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent(start);
  });

  it("refuses an Agent Card nested too deeply before saving anything, and still opens", async () => {
    let deep: Record<string, unknown> = { leaf: true };
    for (let i = 0; i < 10_000; i++) deep = { x: deep };
    const deepCard = { ...card, extensions: deep };
    state.agentNow = { ...state.agentNow, agentCard: deepCard };
    renderPage();
    // Details work.
    expect(screen.getByLabelText("Name")).toHaveValue("Invoice triage");
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v9" } });
    expect(screen.getByLabelText("Version")).toHaveValue("v9");
    fireEvent.click(button("Save draft"));
    expect(
      await screen.findByText(/The Agent Card is nested too deeply to publish\./),
    ).toBeInTheDocument();
    fireEvent.click(button("Publish"));
    expect(state.save).not.toHaveBeenCalled();
    expect(state.card).not.toHaveBeenCalled();
    expect(state.publish).not.toHaveBeenCalled();
    // On the Agent Card tab: the preview, and a note instead of the JSON.
    expect(screen.getByText("Sort invoices")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "JSON" }));
    expect(screen.getByText(/nested too deeply to show as JSON/)).toBeInTheDocument();
  });

  describe("a thumbnail or landing page that can't be read", () => {
    it("keeps a live listing usable: Unpublish works, and the landing tab says so with a retry", async () => {
      state.live = { ...published, hasLandingPage: true };
      state.liveCard = card;
      state.livePageFails = true;
      renderPage();
      expect(screen.queryByText("Couldn't load this listing")).not.toBeInTheDocument();
      expect(screen.queryByText("Part of this listing couldn't be loaded")).not.toBeInTheDocument();
      openTab("Landing page");
      expect(screen.getByText("The published landing page couldn't be loaded.")).toBeInTheDocument();
      fireEvent.click(button("Try again"));
      expect(state.contentRefetch).toHaveBeenCalled();
      fireEvent.click(button("Unpublish"));
      typeToConfirm("Triage");
      fireEvent.click(screen.getAllByRole("button", { name: "Unpublish" }).at(-1)!);
      expect(await screen.findByText("elsewhere")).toBeInTheDocument();
      expect(state.unpublish).toHaveBeenCalled();
    });

    it("keeps Deprecate working when the published landing page can't be read", async () => {
      state.live = { ...published, hasLandingPage: true };
      state.liveCard = card;
      state.livePageFails = true;
      renderPage();
      fireEvent.click(button("More publish actions"));
      fireEvent.click(screen.getByRole("menuitem", { name: /Deprecate/ }));
      fireEvent.click(button("Deprecate"));
      typeToConfirm("Triage");
      fireEvent.click(screen.getAllByRole("button", { name: "Deprecate" }).at(-1)!);
      expect(await screen.findByText("elsewhere")).toBeInTheDocument();
      expect(state.deprecate).toHaveBeenCalled();
    });

    it("opens with the thumbnail missing, and saves without touching it", async () => {
      state.draft = { ...listing, hasThumbnail: true };
      state.draftCard = card;
      state.thumbFails = ["draft"];
      renderPage();
      expect(screen.getByText("The thumbnail couldn't be loaded.")).toBeInTheDocument();
      expect(button("Add thumbnail")).toBeInTheDocument();
      fireEvent.click(button("Try again"));
      expect(state.contentRefetch).toHaveBeenCalled();
      fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
      fireEvent.click(button("Save draft"));
      await waitFor(() => expect(state.save).toHaveBeenCalled());
      // Neither removed nor replaced.
      expect(state.content).not.toHaveBeenCalled();
    });

    it("never sends a draft landing page it couldn't read, and fills it in once read", async () => {
      state.draft = { ...listing, hasLandingPage: true };
      state.draftCard = card;
      state.draftPageFails = true;
      state.page = "# Saved page";
      state.contentRefetch.mockImplementation(() => {
        state.draftPageFails = false;
      });
      renderPage();
      openTab("Landing page");
      expect(screen.getByText(/The landing page couldn't be loaded/)).toBeInTheDocument();
      openTab("Details");
      fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
      fireEvent.click(button("Save draft"));
      await waitFor(() => expect(state.save).toHaveBeenCalled());
      expect(state.content).not.toHaveBeenCalled();
      // Read on Try again: the tab shows what is saved.
      openTab("Landing page");
      fireEvent.click(button("Try again"));
      openTab("Details");
      openTab("Landing page");
      expect(await screen.findByDisplayValue("# Saved page")).toBeInTheDocument();
    });

    it("won't make a first draft that would drop the published landing page it couldn't read", async () => {
      state.live = { ...published, hasLandingPage: true };
      state.liveCard = card;
      state.livePageFails = true;
      renderPage();
      fireEvent.click(button("Draft"));
      fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
      fireEvent.click(button("Save draft"));
      expect(
        await screen.findByText(/The published landing page couldn't be loaded, so a draft/),
      ).toBeInTheDocument();
      expect(state.save).not.toHaveBeenCalled();
    });

    it("still stops the page when the Agent Card can't be read", () => {
      state.live = published;
      state.liveCardFails = true;
      renderPage();
      expect(screen.getByText("Couldn't load this listing")).toBeInTheDocument();
    });
  });

  describe("the Agent Card URL, taken from the agent", () => {
    const gatewayCardUrl = "https://gw.example.com/a2a/triage/.well-known/agent-card.json";

    it("is shown read only, to copy, on the Agent Card tab", () => {
      renderPage();
      openTab("Agent Card");
      const field = screen.getByLabelText("Agent Card URL");
      expect(field).toHaveValue(gatewayCardUrl);
      expect(field).toHaveAttribute("readonly");
    });

    it("uses a direct agent's registered card URL", async () => {
      const registered = "https://agent.example.com/.well-known/agent-card.json";
      state.agentNow = {
        ...state.agentNow,
        direct: true,
        agentUrl: "https://agent.example.com/a2a",
        cardUrl: registered,
      };
      renderPage();
      openTab("Agent Card");
      expect(screen.getByLabelText("Agent Card URL")).toHaveValue(registered);
      fireEvent.click(button("Publish"));
      await waitFor(() => expect(state.save).toHaveBeenCalled());
      expect(state.save.mock.calls[0][0].body.cardUrl).toBe(registered);
    });

    it("keeps the listing's saved card URL until the agent's current card is loaded", async () => {
      const current = "https://gw.example.com/a2a/triage-v2/.well-known/agent-card.json";
      state.agentNow = { ...state.agentNow, cardUrl: current };
      state.draft = listing;
      state.draftCard = { name: "Invoice triage", version: "2.0.0" };
      renderPage();
      openTab("Agent Card");
      expect(screen.getByLabelText("Agent Card URL")).toHaveValue(gatewayCardUrl);
      openTab("Details");
      fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
      fireEvent.click(button("Save draft"));
      await waitFor(() => expect(state.save).toHaveBeenCalledTimes(1));
      expect(state.save.mock.calls[0][0].body.cardUrl).toBe(gatewayCardUrl);
      // Taking the agent's current card takes its card URL too.
      fireEvent.click(button("Load the current Agent Card"));
      openTab("Agent Card");
      expect(screen.getByLabelText("Agent Card URL")).toHaveValue(current);
      fireEvent.click(button("Save draft"));
      await waitFor(() => expect(state.save).toHaveBeenCalledTimes(2));
      expect(state.save.mock.calls[1][0].body.cardUrl).toBe(current);
    });

    it("sends the agent's current card URL when a new draft is made from the live listing", async () => {
      const current = "https://gw.example.com/a2a/triage-v2/.well-known/agent-card.json";
      state.agentNow = { ...state.agentNow, cardUrl: current };
      state.live = published;
      state.liveCard = card;
      renderPage();
      // The published version shows the URL it was published with.
      openTab("Agent Card");
      expect(screen.getByLabelText("Agent Card URL")).toHaveValue(gatewayCardUrl);
      fireEvent.click(button("Draft"));
      openTab("Details");
      fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
      fireEvent.click(button("Save draft"));
      await waitFor(() => expect(state.save).toHaveBeenCalled());
      expect(state.save.mock.calls[0][0].body.cardUrl).toBe(current);
    });
  });
});
