/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import type {
  ShadowAgentSummary,
  ShadowConnectionResponse,
  ShadowFindingDetail,
  ShadowFindingListQuery,
  ShadowFindingSummary,
  ShadowProvider,
  ShadowProviderSpec,
  ShadowRunnerScanResponse,
  ShadowScanResponse,
} from "@agent-management-platform/types";

const finding = (over: Partial<ShadowFindingSummary> = {}): ShadowFindingSummary => ({
  id: "f1",
  connectionId: "c1",
  connectionName: "OpenAI prod",
  provider: "openai",
  kind: "platform_agent",
  externalId: "agent_abc",
  displayName: "Support Bot",
  scope: "proj_1",
  state: "active",
  ownerHint: {},
  firstSeenAt: "2026-11-01T00:00:00Z",
  lastSeenAt: "2026-11-10T00:00:00Z",
  present: true,
  foundBy: [{ findingId: "f1", connectionId: "c1", connectionName: "OpenAI prod", present: true }],
  onboarded: false,
  ...over,
});

const connection = (over: Partial<ShadowConnectionResponse> = {}): ShadowConnectionResponse => ({
  id: "c1",
  name: "OpenAI prod",
  provider: "openai",
  endpoints: {},
  settings: {},
  secretHints: {},
  endpointWarnings: [],
  createdBy: "",
  createdAt: "2026-11-01T00:00:00Z",
  updatedAt: "2026-11-01T00:00:00Z",
  ...over,
});

const scan = (over: Partial<ShadowScanResponse> = {}): ShadowScanResponse => ({
  id: "s1",
  status: "succeeded",
  connectionIds: ["c1"],
  results: [
    {
      connectionId: "c1",
      connectionName: "OpenAI prod",
      provider: "openai",
      outcome: "ok",
      findingsCount: 3,
      calls: [],
    },
  ],
  findingsCount: 3,
  requestedBy: "",
  createdAt: "2026-11-10T00:00:00Z",
  ...over,
});

/**
 * A scan of OpenAI prod (done, 2 agents), AWS prod (being scanned) and Inventory (not
 * started). Its findingsCount is the sum of the finished connections'.
 */
const runningScan = (over: Partial<ShadowScanResponse> = {}): ShadowScanResponse =>
  scan({
    status: "running",
    connectionIds: ["c1", "c2", "c3"],
    startedAt: "2026-11-10T00:00:00Z",
    findingsCount: 2,
    results: [
      {
        connectionId: "c1",
        connectionName: "OpenAI prod",
        provider: "openai",
        outcome: "ok",
        findingsCount: 2,
        calls: [],
      },
      {
        connectionId: "c2",
        connectionName: "AWS prod",
        provider: "bedrock",
        outcome: "running",
        findingsCount: 0,
        startedAt: "2026-11-10T00:01:00Z",
        calls: [
          { call: "ListAgents", outcome: "ok", items: 2 },
          { call: "ListKnowledgeBases", outcome: "permission_denied", items: 0 },
          { call: "ListAgentRuntimes", outcome: "ok", items: 5 },
        ],
      },
      {
        connectionId: "c3",
        connectionName: "",
        provider: "",
        outcome: "queued",
        findingsCount: 0,
        calls: [],
      },
    ],
    ...over,
  });

/**
 * runningScan once cancelled: AWS prod and Inventory did not finish. As the API
 * reports it, the scan's findingsCount is the sum of the results kept.
 */
const cancelledScan = (): ShadowScanResponse => {
  const results = runningScan().results.map((x) =>
    x.outcome === "ok"
      ? x
      : { ...x, outcome: "failed", message: "cancelled", findingsCount: 0 },
  );
  return {
    ...runningScan(),
    status: "failed",
    results,
    findingsCount: results.reduce((n, x) => n + x.findingsCount, 0),
  };
};

/** Bring your own inventory, as the provider catalog gives it. */
const inventorySpec = (): ShadowProviderSpec => ({
  provider: "custom",
  displayName: "Bring your own inventory",
  description: "Agents from a file you upload.",
  endpoints: [],
  fields: [],
  permissions: [],
  docs: [],
  capabilities: [],
  fileUpload: true,
  setupSteps: ["Download a template and list your agents in it.", "Upload the file."],
  inventoryFields: [
    { name: "id", required: true, description: "Your ID of the agent.", example: "hr-bot" },
    { name: "name", required: true, description: "The agent's name.", example: "HR, \"helper\"" },
    { name: "owner", required: false, description: "Who owns it.", example: "Ana" },
    {
      name: "labels",
      required: false,
      description: "Labels.",
      example: "team=support; region=eu",
    },
  ],
});

/** What an upload of 12 agents with one row left out returns. */
const uploadResult = () => ({
  scan: { ...scan({ id: "s-up", connectionIds: ["c3"] }) },
  agentsRead: 13,
  agentsSaved: 12,
  leftOut: 1,
  problems: [{ row: 4, message: "no name", leftOut: true }],
  problemCount: 1,
  ignoredColumns: ["secret"],
});

const hoisted = vi.hoisted(() => ({
  findings: [] as ShadowFindingSummary[],
  findingsError: null as unknown,
  /** The agents' total, when not the rows given. */
  findingsTotal: undefined as number | undefined,
  queries: [] as ShadowFindingListQuery[],
  scopes: new Set<string>(),
  enforced: true,
  detail: null as ShadowFindingDetail | null,
  summary: undefined as ShadowAgentSummary | undefined,
  connections: [] as ShadowConnectionResponse[],
  connection: undefined as ShadowConnectionResponse | undefined,
  connectionError: null as unknown,
  projectsError: null as unknown,
  scans: [] as ShadowScanResponse[],
  /** The scans' total, when not the rows given. */
  scansTotal: undefined as number | undefined,
  scanQueries: [] as ({ limit?: number; offset?: number } | undefined)[],
  deleteScan: vi.fn(),
  scanDetail: null as ShadowScanResponse | null,
  scanIds: [] as (string | undefined)[],
  scanLoading: false,
  scanError: null as unknown,
  createAgent: vi.fn(),
  onboard: vi.fn(),
  start: vi.fn(),
  clear: vi.fn(),
  cancel: vi.fn(),
  refreshFindings: vi.fn(),
  upload: vi.fn(),
  resetUpload: vi.fn(),
  deleteAgent: vi.fn(),
  deleteAll: vi.fn(),
  test: vi.fn(),
  testDraft: vi.fn(),
  resetTestDraft: vi.fn(),
  testDraftPending: false,
  generate: vi.fn(),
  resetGenerate: vi.fn(),
  addConfirmation: vi.fn(),
  providers: [] as ShadowProviderSpec[],
  createConnection: vi.fn(),
  /** The options the create hook was last called with. */
  createOptions: undefined as { silent?: boolean } | undefined,
  refreshConnections: vi.fn(() => Promise.resolve()),
  updateConnection: vi.fn(),
  uploadInventory: vi.fn(),
  resetInventory: vi.fn(),
  downloadTemplate: vi.fn(),
  /** What the form last told the unsaved-changes guard: true would ask before leaving. */
  guardDirty: false,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  isNotFoundError: (error: unknown) => (error as { status?: number } | null)?.status === 404,
  useShadowFindings: (_org: string | undefined, query: ShadowFindingListQuery) => {
    hoisted.queries.push(query);
    return {
      data: {
        findings: hoisted.findings,
        total: hoisted.findingsTotal ?? hoisted.findings.length,
        limit: query.limit ?? 50,
        offset: query.offset ?? 0,
      },
      isLoading: false,
      error: hoisted.findingsError,
    };
  },
  useShadowFinding: () => ({ data: hoisted.detail, isLoading: false, error: null }),
  useOnboardShadowFinding: () => ({ mutate: hoisted.onboard, isPending: false }),
  useCreateAgent: () => ({ mutate: hoisted.createAgent, isPending: false }),
  useListProjects: () => ({
    data: hoisted.projectsError
      ? undefined
      : { projects: [{ name: "default", displayName: "Default" }] },
    isLoading: false,
    error: hoisted.projectsError,
  }),
  useDeleteShadowFinding: () => ({ mutate: hoisted.deleteAgent, isPending: false }),
  useDeleteShadowFindings: () => ({ mutate: hoisted.deleteAll, isPending: false }),
  useTokenScopes: () => ({ enforced: hoisted.enforced, resolved: true, scopes: hoisted.scopes }),
  useShadowSummary: () => ({ data: hoisted.summary, isLoading: false, error: null }),
  useShadowProviders: () => ({
    data: hoisted.providers.length > 0 ? { providers: hoisted.providers, signals: [] } : undefined,
    isLoading: false,
  }),
  useShadowConnection: () => ({
    data: hoisted.connection,
    isLoading: false,
    error: hoisted.connectionError,
  }),
  useCreateShadowConnection: (_org: string | undefined, options?: { silent?: boolean }) => {
    hoisted.createOptions = options;
    return { mutate: hoisted.createConnection, isPending: false };
  },
  useRefreshShadowConnections: () => hoisted.refreshConnections,
  useUpdateShadowConnection: () => ({ mutate: hoisted.updateConnection, isPending: false }),
  useShadowConnections: () => ({
    data: { connections: hoisted.connections },
    isLoading: false,
    error: null,
  }),
  useShadowScans: (
    _org: string | undefined,
    query?: { limit?: number; offset?: number },
  ) => {
    hoisted.scanQueries.push(query);
    return {
      data: {
        scans: hoisted.scans,
        total: hoisted.scansTotal ?? hoisted.scans.length,
        limit: query?.limit ?? 20,
        offset: query?.offset ?? 0,
      },
      isLoading: false,
      error: null,
    };
  },
  useShadowScan: (_org: string | undefined, id: string | undefined) => {
    hoisted.scanIds.push(id);
    const data =
      hoisted.scanDetail?.id === id ? hoisted.scanDetail : hoisted.scans.find((s) => s.id === id);
    return {
      data: id ? data : undefined,
      isLoading: !!id && hoisted.scanLoading,
      error: id ? hoisted.scanError : null,
    };
  },
  useClearShadowScans: () => ({ mutate: hoisted.clear, isPending: false }),
  useDeleteShadowScan: () => ({ mutate: hoisted.deleteScan, isPending: false }),
  useCancelShadowScan: () => ({ mutate: hoisted.cancel, isPending: false }),
  useRefreshShadowFindings: () => hoisted.refreshFindings,
  useUploadShadowScanResults: () => ({
    mutate: hoisted.upload,
    reset: hoisted.resetUpload,
    isPending: false,
  }),
  isRequestTooLargeError: () => false,
  useUploadShadowInventory: () => ({
    mutate: hoisted.uploadInventory,
    reset: hoisted.resetInventory,
    isPending: false,
  }),
  useDownloadShadowInventoryTemplate: () => ({
    mutate: hoisted.downloadTemplate,
    isPending: false,
  }),
  useStartShadowScan: () => ({ mutate: hoisted.start, isPending: false }),
  useDeleteShadowConnection: () => ({ mutate: vi.fn(), isPending: false }),
  useTestShadowConnection: () => ({ mutate: hoisted.test, isPending: false }),
  useTestShadowConnectionDraft: () => ({
    mutate: hoisted.testDraft,
    reset: hoisted.resetTestDraft,
    isPending: hoisted.testDraftPending,
  }),
  useCreateShadowRunnerScan: () => ({
    mutate: hoisted.generate,
    reset: hoisted.resetGenerate,
    isPending: false,
  }),
  isShadowScanActive: (s: string | undefined) => s === "queued" || s === "running",
  useTrack: () => ({ track: vi.fn() }),
  ConsoleAction: {},
}));

vi.mock("@agent-management-platform/shared-component", async () => {
  const React = await import("react");
  return {
    ResourceListShell: ({
      isEmpty,
      isSearchEmpty,
      error,
      emptyState,
      searchEmptyState,
      toolbar,
      children,
    }: {
      isEmpty?: boolean;
      isSearchEmpty?: boolean;
      error?: Error;
      emptyState: { title: string };
      searchEmptyState?: { title: string };
      toolbar?: React.ReactNode;
      children: React.ReactNode;
    }) =>
      React.createElement(
        "div",
        null,
        toolbar,
        error
          ? error.message
          : isEmpty
            ? emptyState.title
            : isSearchEmpty
              ? (searchEmptyState?.title ?? "No results match your search")
              : children,
      ),
    isListEmpty: ({ isLoading, count }: { isLoading: boolean; count: number }) =>
      !isLoading && count === 0,
    formatRelativeTime: () => "2 days ago",
    // Like the real one: it shows code, and its copy button copies copyCode ?? code.
    // The test ID is the block's fieldId, to tell the command from the scan token.
    CodeBlock: ({
      code,
      copyCode,
      showCopyButton = true,
      fieldId = "code",
    }: {
      code: string;
      copyCode?: string;
      showCopyButton?: boolean;
      fieldId?: string;
    }) =>
      React.createElement(
        "div",
        { "data-testid": fieldId },
        showCopyButton &&
          React.createElement(
            "button",
            {
              type: "button",
              "aria-label": "Copy code",
              onClick: () => void navigator.clipboard.writeText(copyCode ?? code),
            },
            null,
          ),
        React.createElement("pre", null, code),
      ),
    useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
    useUnsavedChangesGuard: (isDirty: boolean) => {
      hoisted.guardDirty = isDirty;
      return { allowNavigation: (fn: () => void) => fn() };
    },
  };
});

import { FindingsTab } from "./subComponents/FindingsTab";
import { OverviewPanel } from "./subComponents/OverviewPanel";
import { RunScanButton } from "./subComponents/RunScanButton";
import { ConnectionsTab, ScopedKeysChip } from "./subComponents/ConnectionsTab";
import { ScansTab } from "./subComponents/ScansTab";
import { ScanProgressCard } from "./subComponents/ScanProgress";
import { ScanFindings } from "./subComponents/ScanFindings";
import { ShadowAgentDiscovery } from "./ShadowAgentDiscovery";
import { AnalyzeSection } from "./subComponents/AnalyzeSection";
import { latestCloudScan, ScanStatusChip } from "./shadowUi";
import { SourceScanGuide } from "./subComponents/SourceScanGuide";
import { DocLinks } from "./subComponents/PermissionsPanel";
import { GenerateCommandDialog } from "./subComponents/GenerateCommandDialog";
import { ConnectionEditor, isSelfHostedGitHub } from "./subComponents/ConnectionEditor";
import {
  checkUnlocksLine,
  ConnectionTestDialog,
  testSummary,
} from "./subComponents/ConnectionTestDialog";
import {
  csvValue,
  exampleCsv,
  exampleJson,
  inventoryFormatOf,
  inventoryUploadErrorMessage,
} from "./subComponents/InventoryFilePanel";

/** Matches the element whose whole text is text, though it spans child elements. */
const statusText = (text: string) => (_: string, el: Element | null) =>
  el?.textContent === text;

function ShowLocation() {
  const l = useLocation();
  return <div data-testid="location">{`${l.pathname}${l.search}`}</div>;
}

const router = (ui: React.ReactNode, path = "/organizations/acme/shadow-agent-discovery") =>
  render(
    <MemoryRouter
      initialEntries={[path]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      {ui}
      <ShowLocation />
    </MemoryRouter>,
  );

const page = (path = "/organizations/acme/shadow-agent-discovery") =>
  router(
    <Routes>
      <Route
        path="/organizations/:orgId/shadow-agent-discovery/*"
        element={<ShadowAgentDiscovery />}
      />
    </Routes>,
    path,
  );

const lastQuery = () => hoisted.queries[hoisted.queries.length - 1];
const lastScanQuery = () => hoisted.scanQueries[hoisted.scanQueries.length - 1];

/** Opens a MUI select by its accessible name and returns its option labels. */
const openSelect = (name: string) => {
  fireEvent.mouseDown(screen.getByRole("combobox", { name }));
  return within(screen.getByRole("listbox"))
    .getAllByRole("option")
    .map((o) => o.textContent);
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.findings = [];
  hoisted.findingsError = null;
  hoisted.findingsTotal = undefined;
  hoisted.queries = [];
  hoisted.scopes = new Set(["amp:shadow-agent:read", "amp:shadow-agent:manage"]);
  hoisted.enforced = true;
  hoisted.detail = null;
  hoisted.summary = undefined;
  hoisted.connections = [];
  hoisted.connection = undefined;
  hoisted.connectionError = null;
  hoisted.projectsError = null;
  hoisted.scans = [];
  hoisted.scansTotal = undefined;
  hoisted.scanQueries = [];
  hoisted.scanDetail = null;
  hoisted.scanIds = [];
  hoisted.scanLoading = false;
  hoisted.scanError = null;
  hoisted.providers = [];
  hoisted.testDraftPending = false;
  hoisted.guardDirty = false;
});

describe("ShadowAgentDiscovery page", () => {
  it("explains the access needed instead of showing the page", () => {
    hoisted.scopes = new Set();
    page();
    expect(screen.getByText("You don't have access to Shadow Agent Discovery")).toBeInTheDocument();
  });

  it("has the Overview, Scans and Platforms tabs: the unmanaged agents are in the registry", () => {
    page();
    expect(screen.getByRole("heading", { name: "Shadow Agent Discovery" })).toBeInTheDocument();
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs).toEqual(["Overview", "Sources", "Scans"]);
    expect(screen.queryByRole("tab", { name: "Connections" })).not.toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "Findings" })).not.toBeInTheDocument();
    // Run scan is with the AI platforms on the Sources tab, not on the whole page.
    expect(screen.queryByRole("button", { name: "Run scan" })).not.toBeInTheDocument();
  });

  it("opens the Overview for an old link to the Unmanaged Agents tab", () => {
    page("/organizations/acme/shadow-agent-discovery?tab=agents&platform=bedrock");
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
  });

  it("switches tabs through the URL", () => {
    page();
    fireEvent.click(screen.getByRole("tab", { name: "Sources" }));
    expect(screen.getByTestId("location")).toHaveTextContent("?tab=platforms");
    fireEvent.click(screen.getByRole("tab", { name: "Scans" }));
    expect(screen.getByTestId("location")).toHaveTextContent("?tab=scans");
  });

  it("shows View unmanaged agents in the tab row on the Overview tab only", () => {
    hoisted.summary = {
      totalFindings: 5,
      byProvider: { openai: 3, bedrock: 2 },
      onboarded: 1,
      connections: 2,
      latestScan: scan({ connectionIds: ["c1", "c2"] }),
    };
    page();
    const button = screen.getByRole("button", { name: "View unmanaged agents" });
    // The slot sits right after the tabs, in the same row.
    expect(button.parentElement?.previousElementSibling).toContainElement(
      screen.getByRole("tablist"),
    );
    expect(screen.getAllByRole("button", { name: "View unmanaged agents" })).toHaveLength(1);
    fireEvent.click(screen.getByRole("tab", { name: "Sources" }));
    expect(
      screen.queryByRole("button", { name: "View unmanaged agents" }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Scans" }));
    expect(
      screen.queryByRole("button", { name: "View unmanaged agents" }),
    ).not.toBeInTheDocument();
  });
});

describe("OverviewPanel", () => {
  const props = {
    orgName: "acme",
    canManage: true,
    onConnect: vi.fn(),
    onOpenScans: vi.fn(),
    onOpenPlatforms: vi.fn(),
    onOpenAgents: vi.fn(),
  };

  it("asks to add a platform first, with the steps to follow", () => {
    hoisted.summary = { totalFindings: 0, byProvider: {}, onboarded: 0, connections: 0 };
    router(<OverviewPanel {...props} />);
    expect(screen.getByText("Add a source to start")).toBeInTheDocument();
    for (const step of [
      "Add a source",
      "Test the connector",
      "Run a scan",
      "Onboard the unmanaged agents",
    ]) {
      expect(screen.getAllByText(step).length).toBeGreaterThan(0);
    }
    fireEvent.click(screen.getByRole("button", { name: "Add source" }));
    expect(props.onConnect).toHaveBeenCalled();
  });

  it("shows the steps until the first scan, with no platform rows", () => {
    hoisted.summary = { totalFindings: 0, byProvider: {}, onboarded: 0, connections: 1 };
    router(<OverviewPanel {...props} />);
    expect(screen.getByText("No scan yet.")).toBeInTheDocument();
    expect(screen.getByText("Get started")).toBeInTheDocument();
    expect(screen.queryByText("Agents by source")).not.toBeInTheDocument();
    expect(screen.queryByText(/^All from /)).not.toBeInTheDocument();
  });

  it("has no View unmanaged agents before a source is added", () => {
    hoisted.summary = { totalFindings: 0, byProvider: {}, onboarded: 0, connections: 0 };
    router(<OverviewPanel {...props} />);
    expect(
      screen.queryByRole("button", { name: "View unmanaged agents" }),
    ).not.toBeInTheDocument();
  });

  it("names the one source under the count instead of a breakdown", () => {
    hoisted.summary = {
      totalFindings: 3,
      byProvider: { github: 3 },
      onboarded: 0,
      connections: 1,
      latestScan: scan(),
    };
    router(<OverviewPanel {...props} />);
    expect(screen.getByText("All from GitHub")).toBeInTheDocument();
    expect(screen.queryByText("Agents by source")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /\d+ agents?$/ })).not.toBeInTheDocument();
  });

  it("names no source under a count of 0, when every agent is managed", () => {
    hoisted.summary = {
      totalFindings: 3,
      byProvider: { github: 3 },
      onboarded: 3,
      connections: 1,
      latestScan: scan(),
    };
    router(<OverviewPanel {...props} />);
    expect(screen.queryByText(/^All from /)).not.toBeInTheDocument();
    expect(screen.queryByText("Agents by source")).not.toBeInTheDocument();
  });

  it("finishes Get started when the only agents came from an uploaded file", () => {
    // An upload is not a scan: the summary has agents but no latest scan.
    hoisted.summary = { totalFindings: 4, byProvider: { custom: 4 }, onboarded: 0, connections: 1 };
    router(<OverviewPanel {...props} />);
    expect(screen.queryByText("No scan yet.")).not.toBeInTheDocument();
    expect(
      screen.getByText(
        "No platform scan yet. The agents below include those from uploaded inventory files.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText("Get started")).not.toBeInTheDocument();
    // One source: its name under the count, not a breakdown of one row.
    expect(screen.queryByText("Agents by source")).not.toBeInTheDocument();
    expect(screen.getByText("All from your inventory")).toBeInTheDocument();
  });

  it("shows the agents found, by platform, and the latest scan, without scores", () => {
    hoisted.summary = {
      totalFindings: 5,
      byProvider: { openai: 3, bedrock: 2 },
      onboarded: 1,
      connections: 2,
      latestScan: scan({ connectionIds: ["c1", "c2"] }),
    };
    router(<OverviewPanel {...props} />);
    expect(screen.getByText("Unmanaged agents")).toBeInTheDocument();
    expect(screen.getByText("Managed")).toBeInTheDocument();
    expect(screen.getByText("Connectors")).toBeInTheDocument();
    expect(screen.getByText("4")).toBeInTheDocument();
    expect(screen.getByText("1")).toBeInTheDocument();
    expect(screen.getByText(/Latest scan .* 2 connectors/)).toBeInTheDocument();
    expect(screen.queryByText(/score/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/verdict/i)).not.toBeInTheDocument();
    expect(screen.queryByText("Get started")).not.toBeInTheDocument();
    const rows = screen.getAllByRole("button", { name: /\d+ agents?$/ });
    expect(rows.map((r) => r.getAttribute("aria-label"))).toEqual([
      "OpenAI, 3 agents",
      "Amazon Bedrock, 2 agents",
    ]);
    expect(screen.getByText("Agents by source")).toBeInTheDocument();
    expect(screen.queryByText(/^All from /)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Amazon Bedrock, 2 agents" }));
    expect(props.onOpenAgents).toHaveBeenCalledWith("bedrock");
    // The agents themselves are listed in the agent registry, every source at once.
    // Rendered alone, the panel shows the button above the stats, with no icon.
    props.onOpenAgents.mockClear();
    const viewAgents = screen.getByRole("button", { name: "View unmanaged agents" });
    expect(viewAgents.querySelector("svg")).toBeNull();
    fireEvent.click(viewAgents);
    expect(props.onOpenAgents).toHaveBeenCalledWith();
    fireEvent.click(screen.getByRole("button", { name: "All scans" }));
    expect(props.onOpenScans).toHaveBeenCalled();
    fireEvent.click(screen.getAllByRole("button", { name: "View agents" })[0]);
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery/scans/s1",
    );
  });
});

describe("FindingsTab", () => {
  it("lists each agent with its platform, source and onboarding status", () => {
    hoisted.findings = [
      finding(),
      finding({
        id: "f2",
        displayName: "triage",
        provider: "bedrock",
        kind: "runtime",
        scope: "us-east-1",
        state: "READY",
        onboarded: true,
        linkedProject: "default",
        linkedAgent: "triage",
        foundBy: [
          { findingId: "f2", connectionId: "c2", connectionName: "AWS prod", present: true },
          { findingId: "f3", connectionId: "c3", connectionName: "AWS audit", present: true },
        ],
      }),
    ];
    router(<FindingsTab orgName="acme" />);
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers).toEqual(["Agent", "Source", "Connector", "Last seen", "Status"]);
    expect(lastQuery()).toMatchObject({ onboarded: "false" });
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    // The second line is the type only; the scope, state and IDs are on the agent's page.
    expect(screen.getByText("AgentCore runtime")).toBeInTheDocument();
    expect(screen.queryByText(/us-east-1/)).not.toBeInTheDocument();
    expect(screen.queryByText("READY")).not.toBeInTheDocument();
    expect(screen.getByText("Amazon Bedrock")).toBeInTheDocument();
    expect(screen.getByText("AWS prod, AWS audit")).toBeInTheDocument();
    expect(screen.getByText("Managed")).toBeInTheDocument();
    // The default filter and the support bot's chip.
    expect(screen.getAllByText("Unmanaged")).toHaveLength(2);
    expect(screen.queryByText(/Reviewed|Dismissed/)).not.toBeInTheDocument();
    expect(screen.queryByText("No longer listed")).not.toBeInTheDocument();
  });

  it("shows the platform ID of distinct agents that share a name", () => {
    hoisted.findings = [
      finding({ id: "a", externalId: "agent_one", displayName: "Docs", scope: "proj_1" }),
      finding({ id: "b", externalId: "agent_two", displayName: "Docs", scope: "proj_1" }),
      finding({ id: "c", externalId: "agent_three", displayName: "Other", scope: "proj_1" }),
    ];
    router(<FindingsTab orgName="acme" />);
    expect(screen.getByText(/· agent_one$/)).toBeInTheDocument();
    expect(screen.getByText(/· agent_two$/)).toBeInTheDocument();
    expect(screen.queryByText(/agent_three/)).not.toBeInTheDocument();
  });

  it("marks code agents confirmed by AI-enhanced detection, not the ones the rules proved", async () => {
    const code = (
      id: string,
      displayName: string,
      reviewedBy: ShadowFindingSummary["reviewedBy"],
    ) => finding({ id, displayName, provider: "github", kind: "code_agent", externalId: id, reviewedBy });
    hoisted.findings = [
      code("a", "triage", "ai_review"),
      code("c", "router", "rules"),
    ];
    router(<FindingsTab orgName="acme" />);
    const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;
    expect(within(row("triage")).getByText("AI")).toBeInTheDocument();
    expect(within(row("router")).queryByText("AI")).not.toBeInTheDocument();
    expect(screen.queryByText(/can make mistakes/)).not.toBeInTheDocument();
    fireEvent.mouseOver(within(row("triage")).getByText("AI"));
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Confirmed by AI-enhanced detection, not by the scan's rules. " +
        "Open the agent to check its evidence.",
    );
  });

  it("has no delete actions without the manage permission, or for a scan's agents", () => {
    hoisted.findings = [finding()];
    const { unmount } = router(<FindingsTab orgName="acme" />);
    expect(screen.queryByRole("button", { name: "Delete all" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete Support Bot" })).not.toBeInTheDocument();
    unmount();
    router(<FindingsTab orgName="acme" scanId="s1" canManage />);
    expect(screen.queryByRole("button", { name: "Delete all" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete Support Bot" })).not.toBeInTheDocument();
  });

  it("deletes one agent after confirming, without opening it", () => {
    hoisted.findings = [finding()];
    router(<FindingsTab orgName="acme" canManage />);
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    // The delete column has no title; each row keeps its delete button.
    expect(headers).toEqual(["Agent", "Source", "Connector", "Last seen", "Status", ""]);
    fireEvent.click(screen.getByRole("button", { name: "Delete Support Bot" }));
    expect(screen.getByTestId("location")).toHaveTextContent("/");
    expect(screen.getByTestId("location")).not.toHaveTextContent("/agents/");
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.title).toBe("Delete Support Bot?");
    expect(opts.description).toContain("for every connector that found it");
    expect(opts.description).toContain("keep only its name and source");
    expect(opts.description).toContain("lists it again as a new agent");
    expect(hoisted.deleteAgent).not.toHaveBeenCalled();
    opts.onConfirm();
    expect(hoisted.deleteAgent).toHaveBeenCalledWith("f1");
  });

  it("deletes every agent after confirming, whatever the filters show", () => {
    hoisted.findings = [finding()];
    router(<FindingsTab orgName="acme" canManage />);
    fireEvent.click(screen.getByRole("button", { name: "Delete all" }));
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.title).toBe("Delete all unmanaged agents?");
    expect(opts.description).toContain("for every connector, whatever the filters show");
    expect(opts.description).toContain("including the agents their platforms no longer list");
    expect(opts.description).toContain("Connectors and scan history are kept");
    expect(opts.confirmButtonText).toBe("Delete all");
    expect(hoisted.deleteAll).not.toHaveBeenCalled();
    opts.onConfirm();
    expect(hoisted.deleteAll).toHaveBeenCalledTimes(1);
  });

  it("disables Delete all when there is no agent", () => {
    hoisted.findings = [];
    router(<FindingsTab orgName="acme" canManage />);
    expect(screen.getByRole("button", { name: "Delete all" })).toBeDisabled();
  });

  it("marks an agent its platform no longer lists, and opens an agent in the registry", () => {
    hoisted.findings = [finding({ present: false })];
    router(<FindingsTab orgName="acme" scanId="s1" />);
    expect(lastQuery()).toMatchObject({ scanId: "s1", onboarded: undefined });
    expect(screen.getByText("No longer listed")).toBeInTheDocument();
    fireEvent.click(screen.getByText("Support Bot"));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/agent-registry/unmanaged/f1",
    );
  });

  it("shows an agent deleted since the scan as Deleted, with no link and no actions", () => {
    hoisted.findings = [
      finding({ present: false, deletedAt: "2026-11-20T00:00:00Z", foundBy: [] }),
      finding({ id: "f2", displayName: "Gone Bot", externalId: "agent_gone", present: false }),
    ];
    router(<FindingsTab orgName="acme" scanId="s1" canManage />);
    const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;
    expect(within(row("Support Bot")).getByText("Deleted")).toBeInTheDocument();
    expect(within(row("Support Bot")).queryByText("No longer listed")).not.toBeInTheDocument();
    expect(within(row("Support Bot")).queryByText("Unmanaged")).not.toBeInTheDocument();
    expect(within(row("Support Bot")).queryByRole("button")).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("Support Bot"));
    expect(screen.getByTestId("location")).not.toHaveTextContent("/agent-registry/unmanaged/");
    // An agent no longer listed keeps its chip and opens as before.
    expect(within(row("Gone Bot")).getByText("No longer listed")).toBeInTheDocument();
    expect(within(row("Gone Bot")).queryByText("Deleted")).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("Gone Bot"));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/agent-registry/unmanaged/f2",
    );
  });

  it("filters by the agent platforms, the source hosts and onboarding", () => {
    hoisted.findings = [finding()];
    router(<FindingsTab orgName="acme" />);
    expect(openSelect("Source")).toEqual([
      "All sources",
      "OpenAI",
      "Anthropic",
      "Amazon Bedrock",
      "Google Agent Platform",
      "Microsoft Foundry",
      "Your inventory",
      "GitHub",
    ]);
    fireEvent.click(screen.getByRole("option", { name: "Microsoft Foundry" }));
    expect(lastQuery()).toMatchObject({ provider: "foundry", offset: 0, onboarded: "false" });
    expect(openSelect("Management")).toEqual(["All agents", "Unmanaged", "Managed"]);
    fireEvent.click(screen.getByRole("option", { name: "All agents" }));
    expect(lastQuery()).toMatchObject({ provider: "foundry", onboarded: undefined });
    openSelect("Management");
    fireEvent.click(screen.getByRole("option", { name: "Managed" }));
    expect(lastQuery()).toMatchObject({ provider: "foundry", onboarded: "true" });
  });

  it("pages the agents on the server, back to the first page when a filter changes", () => {
    hoisted.findings = [finding()];
    hoisted.findingsTotal = 120;
    router(<FindingsTab orgName="acme" />);
    expect(lastQuery()).toMatchObject({ limit: 50, offset: 0 });
    expect(screen.getByText("1–50 of 120")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(lastQuery()).toMatchObject({ limit: 50, offset: 50 });
    openSelect("Source");
    fireEvent.click(screen.getByRole("option", { name: "OpenAI" }));
    expect(lastQuery()).toMatchObject({ provider: "openai", offset: 0 });
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(lastQuery()).toMatchObject({ offset: 50 });
    expect(openSelect("Rows per page:")).toEqual(["10", "25", "50", "100"]);
    fireEvent.click(screen.getByRole("option", { name: "25" }));
    expect(lastQuery()).toMatchObject({ limit: 25, offset: 0 });
  });

  it("does not say there are no agents while an emptied page gives way to the one before", () => {
    hoisted.findingsTotal = 120;
    router(<FindingsTab orgName="acme" />);
    expect(screen.queryByText("No unmanaged agents yet")).not.toBeInTheDocument();
  });

  it("shows no pager when every agent fits on the smallest page", () => {
    hoisted.findings = [finding()];
    router(<FindingsTab orgName="acme" />);
    expect(screen.queryByRole("button", { name: "Go to next page" })).not.toBeInTheDocument();
  });

  it("shows the empty state, not an error, when there are no agents", () => {
    router(<FindingsTab orgName="acme" />);
    expect(screen.getByText("No unmanaged agents yet")).toBeInTheDocument();
  });

  it("shows only the error when loading fails", () => {
    hoisted.findingsError = new Error("boom");
    router(<FindingsTab orgName="acme" />);
    expect(screen.getByText(/Couldn't load the agents/)).toBeInTheDocument();
    expect(screen.queryByText("No unmanaged agents yet")).not.toBeInTheDocument();
  });
});

describe("RunScanButton", () => {
  beforeEach(() => {
    hoisted.connections = [
      connection(),
      connection({ id: "c2", name: "AWS prod", provider: "bedrock" }),
    ];
  });

  it("scans every platform", () => {
    router(<RunScanButton orgName="acme" />);
    fireEvent.click(screen.getByRole("button", { name: "Run scan" }));
    expect(screen.getByLabelText("All connectors (2)")).toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Start scan" }));
    expect(hoisted.start).toHaveBeenCalledWith({}, expect.anything());
  });

  it("scans only the platforms chosen", () => {
    router(<RunScanButton orgName="acme" />);
    fireEvent.click(screen.getByRole("button", { name: "Run scan" }));
    fireEvent.click(screen.getByLabelText("Choose connectors"));
    expect(screen.getByRole("button", { name: "Start scan" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("AWS prod · Amazon Bedrock"));
    fireEvent.click(screen.getByRole("button", { name: "Start scan" }));
    expect(hoisted.start).toHaveBeenCalledWith({ connectionIds: ["c2"] }, expect.anything());
  });

  it("counts only the connectors a scan calls, not the source code repositories", () => {
    hoisted.connections = [
      ...hoisted.connections,
      connection({ id: "c3", name: "Repos", provider: "github" }),
    ];
    router(<RunScanButton orgName="acme" />);
    fireEvent.click(screen.getByRole("button", { name: "Run scan" }));
    expect(screen.getByLabelText("All connectors (2)")).toBeChecked();
    expect(screen.getByRole("dialog")).toHaveTextContent(
      "Source code repositories are not included",
    );
    fireEvent.click(screen.getByLabelText("Choose connectors"));
    expect(screen.queryByLabelText(/^Repos/)).not.toBeInTheDocument();
  });

  it("is disabled while a scan runs or with no platform", () => {
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 2,
      latestScan: scan({ status: "running" }),
    };
    const { unmount } = router(<RunScanButton orgName="acme" />);
    expect(screen.getByRole("button", { name: "Scan running…" })).toBeDisabled();
    unmount();
    hoisted.summary = undefined;
    hoisted.connections = [];
    const { unmount: unmountEmpty } = router(<RunScanButton orgName="acme" />);
    expect(screen.getByRole("button", { name: "Run scan" })).toBeDisabled();
    unmountEmpty();
    // Source code repositories are scanned by the scan command, not by Run scan.
    hoisted.connections = [connection({ id: "c2", name: "Repos", provider: "github" })];
    const { unmount: unmountRepos } = router(<RunScanButton orgName="acme" />);
    expect(screen.getByRole("button", { name: "Run scan" })).toBeDisabled();
    unmountRepos();
    // Inventory agents come from uploaded files, not from Run scan.
    hoisted.connections = [connection({ id: "c3", name: "Inventory", provider: "custom" })];
    router(<RunScanButton orgName="acme" />);
    expect(screen.getByRole("button", { name: "Run scan" })).toBeDisabled();
  });

  it("does not count or offer Bring your own inventory sources", () => {
    hoisted.connections = [
      ...hoisted.connections,
      connection({ id: "c3", name: "Inventory", provider: "custom" }),
    ];
    router(<RunScanButton orgName="acme" />);
    fireEvent.click(screen.getByRole("button", { name: "Run scan" }));
    expect(screen.getByLabelText("All connectors (2)")).toBeChecked();
    expect(screen.getByRole("dialog")).toHaveTextContent(
      "Inventory is not included: its agents come from the files you upload on the Inventory tab.",
    );
    fireEvent.click(screen.getByLabelText("Choose connectors"));
    expect(screen.queryByLabelText(/^Inventory/)).not.toBeInTheDocument();
  });
});

describe("ConnectionsTab (Platforms)", () => {
  const renderTab = (path?: string) =>
    router(<ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />, path);
  const subTabs = () =>
    within(screen.getByRole("tablist", { name: "Source types" }))
      .getAllByRole("tab")
      .map((t) => t.textContent);

  it("lists AI platforms and source code repositories on their own sub-tabs", () => {
    hoisted.connections = [
      connection(),
      connection({
        id: "c2",
        name: "Repos",
        provider: "github",
        settings: { organization: "acme", allRepositories: true, privateRepositories: true },
      }),
    ];
    renderTab();
    expect(screen.getByRole("button", { name: "Add source" })).toBeInTheDocument();
    expect(subTabs()).toEqual(["AI platforms (1)", "Source code (1)", "Inventory"]);
    expect(screen.getByRole("tab", { name: "AI platforms (1)" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // One table at a time: the AI platforms', not the repositories'.
    const ai = screen.getByRole("table");
    expect(within(ai).getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
      "Name",
      "Source",
      "Last test",
      "Created",
      "",
    ]);
    expect(screen.queryByText("Repos")).not.toBeInTheDocument();
    // Run scan is on the AI platforms sub-tab only.
    const runScan = screen.getByRole("button", { name: "Run scan" });
    expect(runScan.compareDocumentPosition(ai) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "Run scan" })).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Scan OpenAI prod" }));
    expect(hoisted.start).toHaveBeenCalledWith({ connectionIds: ["c1"] }, expect.anything());

    fireEvent.click(screen.getByRole("tab", { name: "Source code (1)" }));
    const source = screen.getByRole("table");
    expect(within(source).getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
      "Name",
      "Source",
      "What it scans",
      "Created",
      "",
    ]);
    expect(within(source).getByText("acme · All repositories · Private and public")).toBeInTheDocument();
    expect(
      screen.getByText(
        "Scanned by a command you run on your machine. No token is stored in Agent Manager.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText("OpenAI prod")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run scan" })).not.toBeInTheDocument();
    // A source host has no credential to test and no cloud scan.
    expect(screen.queryByRole("button", { name: "Scan Repos" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Test Repos" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit Repos" })).toBeInTheDocument();
  });

  it("keeps the chosen sub-tab in the URL, with the page's other params", () => {
    hoisted.connections = [
      connection(),
      connection({ id: "c2", name: "Repos", provider: "github" }),
      connection({ id: "c3", name: "Inventory", provider: "custom" }),
    ];
    const { unmount } = renderTab("/organizations/acme/shadow-agent-discovery?tab=platforms");
    // The default sub-tab is not written to the URL.
    expect(screen.getByTestId("location")).not.toHaveTextContent("type=");
    fireEvent.click(screen.getByRole("tab", { name: "Source code (1)" }));
    expect(screen.getByTestId("location")).toHaveTextContent("?tab=platforms&type=code");
    fireEvent.click(screen.getByRole("tab", { name: "Inventory" }));
    expect(screen.getByTestId("location")).toHaveTextContent("?tab=platforms&type=inventory");
    expect(screen.getByText("Inventory file")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "AI platforms (1)" }));
    expect(screen.getByTestId("location")).toHaveTextContent("?tab=platforms&type=ai");
    expect(within(screen.getByRole("table")).getByText("OpenAI prod")).toBeInTheDocument();
    unmount();
    // A link to a sub-tab opens it.
    renderTab("/organizations/acme/shadow-agent-discovery?tab=platforms&type=inventory");
    expect(screen.getByRole("tab", { name: "Inventory" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByText("Inventory file")).toBeInTheDocument();
  });

  it("opens the first sub-tab that has sources when the URL names none, or an unknown one", () => {
    hoisted.connections = [
      connection({ id: "c2", name: "Repos", provider: "github" }),
      connection({ id: "c3", name: "Inventory", provider: "custom" }),
    ];
    const { unmount } = renderTab();
    expect(screen.getByRole("tab", { name: "Source code (1)" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(within(screen.getByRole("table")).getByText("Repos")).toBeInTheDocument();
    unmount();
    const unknown = renderTab(
      "/organizations/acme/shadow-agent-discovery?tab=platforms&type=agents",
    );
    expect(screen.getByRole("tab", { name: "Source code (1)" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    unknown.unmount();
    hoisted.connections = [connection({ id: "c3", name: "Inventory", provider: "custom" })];
    renderTab();
    expect(screen.getByRole("tab", { name: "Inventory" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("keeps the sub-tab it opened when a source is deleted", () => {
    hoisted.connections = [connection(), connection({ id: "c2", name: "Repos", provider: "github" })];
    const tree = () => (
      <MemoryRouter
        initialEntries={["/organizations/acme/shadow-agent-discovery?tab=platforms"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />
      </MemoryRouter>
    );
    const { rerender } = render(tree());
    expect(screen.getByRole("tab", { name: "AI platforms (1)" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // The only AI platform is deleted: the view stays on AI platforms, now empty.
    hoisted.connections = [connection({ id: "c2", name: "Repos", provider: "github" })];
    rerender(tree());
    expect(screen.getByRole("tab", { name: "AI platforms (0)" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByText("No AI platforms added")).toBeInTheDocument();
  });

  it("keeps Add source in the toolbar when a search on an empty sub-tab matches nothing", () => {
    hoisted.connections = [connection()];
    renderTab("/organizations/acme/shadow-agent-discovery?tab=platforms&type=code");
    fireEvent.change(screen.getByPlaceholderText("Search connectors"), {
      target: { value: "zzz" },
    });
    expect(screen.getByText("No connectors match your search")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Add source" })).toHaveLength(1);
  });

  it("shows all three sub-tabs, with an empty state and Add source on an empty one", () => {
    hoisted.connections = [connection()];
    const onAdd = vi.fn();
    const { unmount } = router(
      <ConnectionsTab orgName="acme" canManage onAdd={onAdd} onEdit={vi.fn()} />,
    );
    expect(subTabs()).toEqual(["AI platforms (1)", "Source code (0)", "Inventory"]);
    fireEvent.click(screen.getByRole("tab", { name: "Source code (0)" }));
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByText("No source code repositories added")).toBeInTheDocument();
    // One create button on screen: the empty state's, not the toolbar's.
    expect(screen.getAllByRole("button", { name: "Add source" })).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Add source" }));
    expect(onAdd).toHaveBeenCalledTimes(1);
    // The search stays: it finds the sources of the other sub-tabs.
    expect(screen.getByPlaceholderText("Search connectors")).toBeInTheDocument();
    // The Inventory sub-tab has no empty state and no Add source: only its upload area.
    fireEvent.click(screen.getByRole("tab", { name: "Inventory" }));
    expect(screen.getByText("Inventory file")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add source" })).not.toBeInTheDocument();
    // A sub-tab with sources has Add source in the toolbar again.
    fireEvent.click(screen.getByRole("tab", { name: "AI platforms (1)" }));
    expect(screen.getByRole("table")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Add source" })).toHaveLength(1);
    unmount();
    // Without the manage permission, the empty state offers nothing to add.
    router(
      <ConnectionsTab orgName="acme" canManage={false} onAdd={vi.fn()} onEdit={vi.fn()} />,
      "/organizations/acme/shadow-agent-discovery?type=code",
    );
    expect(screen.getByText("No source code repositories added")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add source" })).not.toBeInTheDocument();
  });

  it("offers one Add source and no search when the org has no sources", () => {
    renderTab();
    expect(subTabs()).toEqual(["AI platforms (0)", "Source code (0)", "Inventory"]);
    expect(screen.getByText("No AI platforms added")).toBeInTheDocument();
    // Only the empty state's Add source, and nothing to search.
    expect(screen.getAllByRole("button", { name: "Add source" })).toHaveLength(1);
    expect(screen.queryByPlaceholderText("Search connectors")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Source code (0)" }));
    expect(screen.getByText("No source code repositories added")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Add source" })).toHaveLength(1);
    fireEvent.click(screen.getByRole("tab", { name: "Inventory" }));
    expect(screen.queryByRole("button", { name: "Add source" })).not.toBeInTheDocument();
  });

  it("counts the search's matches on each sub-tab, and says when the open one has none", () => {
    hoisted.connections = [
      connection(),
      connection({ id: "c2", name: "AWS prod", provider: "bedrock" }),
      connection({ id: "c3", name: "Prod repos", provider: "github" }),
      connection({ id: "c4", name: "HR inventory", provider: "custom" }),
    ];
    renderTab();
    expect(subTabs()).toEqual(["AI platforms (2)", "Source code (1)", "Inventory"]);
    const search = screen.getByPlaceholderText("Search connectors");
    fireEvent.change(search, { target: { value: "prod" } });
    expect(subTabs()).toEqual(["AI platforms (2)", "Source code (1)", "Inventory"]);
    fireEvent.change(search, { target: { value: "repos" } });
    expect(subTabs()).toEqual(["AI platforms (0)", "Source code (1)", "Inventory"]);
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByText("No AI platforms match your search")).toBeInTheDocument();
    expect(screen.getByText("Your search matches sources on the other tabs.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Source code (1)" }));
    expect(within(screen.getByRole("table")).getByText("Prod repos")).toBeInTheDocument();
    // No match anywhere: the search's own empty state, with no sub-tabs.
    fireEvent.change(search, { target: { value: "nothing like it" } });
    expect(screen.getByText("No connectors match your search")).toBeInTheDocument();
    expect(screen.queryByRole("tablist", { name: "Source types" })).not.toBeInTheDocument();
  });

  it("clears the search on the Inventory sub-tab, which has no search box", () => {
    hoisted.connections = [
      connection(),
      connection({ id: "c3", name: "Prod repos", provider: "github" }),
    ];
    renderTab();
    fireEvent.change(screen.getByPlaceholderText("Search connectors"), {
      target: { value: "repos" },
    });
    expect(subTabs()).toEqual(["AI platforms (0)", "Source code (1)", "Inventory"]);
    fireEvent.click(screen.getByRole("tab", { name: "Inventory" }));
    expect(screen.queryByPlaceholderText("Search connectors")).not.toBeInTheDocument();
    expect(subTabs()).toEqual(["AI platforms (1)", "Source code (1)", "Inventory"]);
    fireEvent.click(screen.getByRole("tab", { name: "AI platforms (1)" }));
    expect(screen.getByPlaceholderText("Search connectors")).toHaveValue("");
  });

  it("puts Run scan with the AI platforms only, never with inventories or repositories", () => {
    hoisted.connections = [
      connection({ id: "c2", name: "Repos", provider: "github" }),
      connection({ id: "c3", name: "Inventory", provider: "custom" }),
    ];
    renderTab();
    expect(screen.queryByRole("button", { name: "Run scan" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Inventory" }));
    expect(screen.queryByRole("button", { name: "Run scan" })).not.toBeInTheDocument();
    // No AI platform: nothing to scan, so the empty sub-tab has no Run scan either.
    fireEvent.click(screen.getByRole("tab", { name: "AI platforms (0)" }));
    expect(screen.getByText("No AI platforms added")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run scan" })).not.toBeInTheDocument();
  });

  it("opens Generate command from a source code repository row", () => {
    hoisted.connections = [connection({ id: "c2", name: "Repos", provider: "github" })];
    renderTab();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Generate command for Repos" }));
    expect(screen.getByRole("dialog")).toHaveTextContent("Generate scan command: Repos");
  });

  it("pages each table in the browser, back to the first page on a search", () => {
    hoisted.connections = Array.from({ length: 12 }, (_, i) =>
      connection({ id: `c${i}`, name: `OpenAI ${String(i + 1).padStart(2, "0")}` }),
    );
    renderTab();
    const rowsOf = () => within(screen.getByRole("table")).getAllByRole("row").slice(1);
    expect(rowsOf()).toHaveLength(10);
    expect(screen.getByText("1–10 of 12")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(rowsOf().map((r) => within(r).getByText(/^OpenAI \d+$/).textContent)).toEqual([
      "OpenAI 11",
      "OpenAI 12",
    ]);
    fireEvent.change(screen.getByPlaceholderText("Search connectors"), {
      target: { value: "OpenAI" },
    });
    expect(rowsOf()).toHaveLength(10);
    expect(screen.getByText("1–10 of 12")).toBeInTheDocument();
  });

  it("keeps the page in range when the list shrinks, and hides the pager for a short list", () => {
    hoisted.connections = Array.from({ length: 12 }, (_, i) =>
      connection({ id: `c${i}`, name: `OpenAI ${i}` }),
    );
    const ui = () => (
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />
      </MemoryRouter>
    );
    const { rerender } = render(ui());
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    const all = hoisted.connections;
    hoisted.connections = all.slice(0, 3);
    rerender(ui());
    expect(within(screen.getByRole("table")).getAllByRole("row").slice(1)).toHaveLength(3);
    expect(screen.queryByRole("button", { name: "Go to next page" })).not.toBeInTheDocument();
    // Growing back stays on the first page, not the page shown before.
    hoisted.connections = all;
    rerender(ui());
    expect(screen.getByText("1–10 of 12")).toBeInTheDocument();
  });

  it("disables Scan while a scan runs", () => {
    hoisted.connections = [connection()];
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan: scan({ status: "queued" }),
    };
    renderTab();
    expect(screen.getByRole("button", { name: "Scan OpenAI prod" })).toBeDisabled();
  });

  it("disables Delete for a connector in a queued or running scan, finished or not", () => {
    hoisted.connections = [
      connection(),
      connection({ id: "c2", name: "AWS prod", provider: "bedrock" }),
    ];
    for (const status of ["queued", "running"] as const) {
      hoisted.summary = {
        totalFindings: 0,
        byProvider: {},
        onboarded: 0,
        connections: 2,
        // c1 has finished, and still counts: the scan is running.
        latestScan: scan({ status }),
      };
      const { unmount } = renderTab();
      expect(screen.getByRole("button", { name: "Delete OpenAI prod" })).toBeDisabled();
      expect(screen.getByRole("button", { name: "Delete AWS prod" })).toBeEnabled();
      expect(screen.getByRole("button", { name: "Edit OpenAI prod" })).toBeEnabled();
      unmount();
    }
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 2,
      latestScan: scan({ status: "succeeded" }),
    };
    renderTab();
    expect(screen.getByRole("button", { name: "Delete OpenAI prod" })).toBeEnabled();
  });

  it("follows the running scan by its ID when a newer scan replaces it in the summary", () => {
    hoisted.connections = [connection()];
    const withLatest = (latestScan: ShadowScanResponse) => ({
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan,
    });
    const ui = () => (
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />
      </MemoryRouter>
    );
    hoisted.summary = withLatest(scan({ status: "running" }));
    const { rerender } = render(ui());
    expect(screen.getByRole("button", { name: "Delete OpenAI prod" })).toBeDisabled();
    // A newer source code scan, cancelled meanwhile, is now the latest scan.
    const newer = scan({ id: "s2", status: "failed", connectionIds: ["c9"], results: [] });
    hoisted.summary = withLatest(newer);
    hoisted.scanDetail = scan({ status: "running" });
    rerender(ui());
    expect(screen.getByRole("button", { name: "Delete OpenAI prod" })).toBeDisabled();
    hoisted.scanDetail = scan({ status: "succeeded" });
    rerender(ui());
    expect(screen.getByRole("button", { name: "Delete OpenAI prod" })).toBeEnabled();
  });

  it("stops following a replaced scan once it is deleted", () => {
    hoisted.connections = [connection()];
    const withLatest = (latestScan: ShadowScanResponse) => ({
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan,
    });
    const ui = () => (
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />
      </MemoryRouter>
    );
    hoisted.summary = withLatest(scan({ status: "running" }));
    const { rerender } = render(ui());
    expect(screen.getByRole("button", { name: "Delete OpenAI prod" })).toBeDisabled();
    // The scan finished and was deleted in another browser: the summary shows an older
    // scan, and reading the watched scan by its ID gives 404.
    hoisted.summary = withLatest(
      scan({ id: "s0", status: "succeeded", connectionIds: ["c9"], results: [] }),
    );
    hoisted.scanError = Object.assign(new Error("Scan not found"), { status: 404 });
    rerender(ui());
    expect(screen.getByRole("button", { name: "Delete OpenAI prod" })).toBeEnabled();
    expect(screen.queryByText(/^Scanning OpenAI prod/)).not.toBeInTheDocument();
  });

  it("says which connector a running scan covers, marks its row and links to the scan", () => {
    hoisted.connections = [connection(), connection({ id: "c2", name: "AWS prod", provider: "bedrock" })];
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 2,
      latestScan: scan({ status: "running", results: [] }),
    };
    renderTab();
    const notice = screen.getByRole("alert");
    expect(notice).toHaveTextContent(/^Scanning OpenAI prod, started/);
    expect(screen.getAllByText("Scanning")).toHaveLength(1);
    // Above the sub-tabs, so it shows on each of them.
    const subTabBar = screen.getByRole("tablist", { name: "Source types" });
    expect(
      notice.compareDocumentPosition(subTabBar) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: "Inventory" }));
    expect(screen.getByRole("alert")).toHaveTextContent(/^Scanning OpenAI prod, started/);
    fireEvent.click(within(notice).getByRole("button", { name: "View scan" }));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery/scans/s1",
    );
  });

  it("says a scan is starting while the request is on its way, and marks the row", () => {
    hoisted.connections = [connection()];
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Scan OpenAI prod" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Starting a scan of OpenAI prod…");
    expect(screen.getByText("Scanning")).toBeInTheDocument();
  });

  it("shows the scan it just started at once, before the summary catches up", () => {
    hoisted.connections = [connection()];
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan: scan({ id: "s0" }),
    };
    hoisted.start.mockImplementationOnce(
      (_body: unknown, opts: { onSuccess: (s: ShadowScanResponse) => void }) =>
        opts.onSuccess(scan({ id: "s9", status: "queued", results: [], findingsCount: 0 })),
    );
    renderTab();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Scan OpenAI prod" }));
    expect(screen.getByRole("alert")).toHaveTextContent(/^Scanning OpenAI prod, started/);
    expect(screen.getByRole("button", { name: "Scan OpenAI prod" })).toBeDisabled();
  });

  it("says how a scan it saw running ended, until dismissed, and nothing for older scans", () => {
    hoisted.connections = [connection()];
    const summary = (status: ShadowScanResponse["status"]) => ({
      totalFindings: 3,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan: scan({ status }),
    });
    hoisted.summary = summary("succeeded");
    const ui = () => (
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />
      </MemoryRouter>
    );
    const { rerender } = render(ui());
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    hoisted.summary = summary("running");
    rerender(ui());
    hoisted.summary = summary("succeeded");
    rerender(ui());
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Scan of OpenAI prod finished: 3 agents found.",
    );
    expect(screen.queryByText("Scanning")).not.toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("alert")).getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("deletes a platform after saying what is removed", () => {
    hoisted.connections = [
      connection(),
      connection({ id: "c2", name: "Repos", provider: "github" }),
    ];
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Delete OpenAI prod" }));
    expect(hoisted.addConfirmation).toHaveBeenLastCalledWith(
      expect.objectContaining({
        description: expect.stringContaining("every agent this connector found"),
      }),
    );
    fireEvent.click(screen.getByRole("tab", { name: "Source code (1)" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete Repos" }));
    expect(hoisted.addConfirmation).toHaveBeenLastCalledWith(
      expect.objectContaining({
        description: expect.stringContaining("Every agent found in these repositories"),
      }),
    );
  });

  it("shows how far a running scan got: the connectors done and the last step", () => {
    hoisted.connections = [
      connection(),
      connection({ id: "c2", name: "AWS prod", provider: "bedrock" }),
      connection({ id: "c3", name: "Google prod", provider: "google" }),
    ];
    hoisted.summary = {
      totalFindings: 2,
      byProvider: {},
      onboarded: 0,
      connections: 3,
      latestScan: runningScan(),
    };
    const { unmount } = renderTab();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "1 of 3 connectors done · AWS prod: 3 steps done · last: ListAgentRuntimes (5 items)",
    );
    // Only the connectors still running or waiting are marked; OpenAI prod is done.
    expect(screen.getAllByText("Scanning")).toHaveLength(2);
    unmount();
    // One connector: its steps only; a step that failed shows its outcome.
    const one = runningScan().results[1];
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 3,
      latestScan: scan({
        status: "running",
        connectionIds: ["c2"],
        results: [{ ...one, calls: one.calls.slice(0, 2) }],
      }),
    };
    renderTab();
    const notice = screen.getByRole("alert");
    expect(notice).toHaveTextContent(/^Scanning AWS prod, started/);
    expect(notice).toHaveTextContent("2 steps done · last: ListKnowledgeBases (Permission denied)");
    expect(notice).not.toHaveTextContent("connectors done");
  });

  it("says a queued scan is waiting to start", () => {
    hoisted.connections = [connection()];
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan: scan({ status: "queued", results: [] }),
    };
    renderTab();
    expect(screen.getByRole("alert")).toHaveTextContent("Queued: starts when a scan slot is free");
  });

  it("says a running scan whose first connector has not started yet is starting", () => {
    hoisted.connections = [connection()];
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan: scan({ status: "running", results: [] }),
    };
    renderTab();
    const notice = screen.getByRole("alert");
    expect(notice).toHaveTextContent("Starting");
    expect(notice).not.toHaveTextContent("Queued");
  });

  it("cancels a running scan after confirming, only with the manage permission", () => {
    hoisted.connections = [connection()];
    hoisted.summary = {
      totalFindings: 0,
      byProvider: {},
      onboarded: 0,
      connections: 1,
      latestScan: scan({ status: "running" }),
    };
    const { unmount } = router(
      <ConnectionsTab orgName="acme" canManage={false} onAdd={vi.fn()} onEdit={vi.fn()} />,
    );
    expect(screen.queryByRole("button", { name: "Cancel scan" })).not.toBeInTheDocument();
    unmount();
    renderTab();
    fireEvent.click(within(screen.getByRole("alert")).getByRole("button", { name: "Cancel scan" }));
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.title).toBe("Cancel this scan?");
    expect(opts.description).toBe(
      "Agents already found stay. Connectors not finished yet are not scanned.",
    );
    expect(opts.cancelButtonText).toBe("Keep scanning");
    expect(hoisted.cancel).not.toHaveBeenCalled();
    opts.onConfirm();
    expect(hoisted.cancel).toHaveBeenCalledWith("s1", expect.anything());
  });

  it("says a scan it saw running was cancelled, not that it failed", () => {
    hoisted.connections = [
      connection(),
      connection({ id: "c2", name: "AWS prod", provider: "bedrock" }),
      connection({ id: "c3", name: "Google prod", provider: "google" }),
    ];
    const summary = (latestScan: ShadowScanResponse) => ({
      totalFindings: latestScan.findingsCount,
      byProvider: {},
      onboarded: 0,
      connections: 3,
      latestScan,
    });
    const ui = () => (
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />
      </MemoryRouter>
    );
    hoisted.summary = summary(runningScan());
    const { rerender } = render(ui());
    hoisted.summary = summary(cancelledScan());
    rerender(ui());
    const notice = screen.getByRole("alert");
    expect(notice).toHaveTextContent(
      "Scan of 3 connectors cancelled: 2 agents found before it stopped.",
    );
    expect(notice).not.toHaveTextContent("failed");
    expect(within(notice).queryByRole("button", { name: "Cancel scan" })).not.toBeInTheDocument();
  });
});

describe("ScopedKeysChip", () => {
  it("counts the keys OpenAI and Anthropic platforms list agents with", () => {
    const { rerender, container } = render(
      <ScopedKeysChip
        provider="openai"
        secretHints={{ "scopedKeys.a": "x", "scopedKeys.b": "y", apiKey: "sk-a…" }}
      />,
    );
    expect(screen.getByText("2 project keys")).toBeInTheDocument();
    expect(screen.queryByText(/Admin/)).not.toBeInTheDocument();
    rerender(<ScopedKeysChip provider="anthropic" secretHints={{ "scopedKeys.w": "x" }} />);
    expect(screen.getByText("1 workspace key")).toBeInTheDocument();
    rerender(<ScopedKeysChip provider="bedrock" secretHints={{}} />);
    expect(container).toBeEmptyDOMElement();
  });
});

describe("ScansTab", () => {
  it("lists scans with the platforms scanned and the agents found", () => {
    hoisted.scans = [scan()];
    router(<ScansTab orgName="acme" canManage />);
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers).toEqual(["Started", "Status", "Connectors scanned", "Agents found", ""]);
    expect(screen.queryByText(/History read|days of history/)).not.toBeInTheDocument();
    expect(screen.getAllByText("OpenAI prod").length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: /View the scan started/ }));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery/scans/s1",
    );
  });

  it("marks a scan recorded by a file upload", () => {
    hoisted.scans = [
      scan({
        inventoryUpload: true,
        connectionIds: ["c3"],
        results: [
          {
            connectionId: "c3",
            connectionName: "HR inventory",
            provider: "custom",
            outcome: "ok",
            findingsCount: 3,
            calls: [{ call: "Uploaded CSV file", outcome: "ok", items: 3 }],
          },
        ],
      }),
    ];
    router(<ScansTab orgName="acme" canManage />);
    expect(screen.getByText("HR inventory (file upload)")).toBeInTheDocument();
  });

  it("opens the scan's page when its row is clicked, with no drawer", () => {
    hoisted.scans = [scan()];
    router(<ScansTab orgName="acme" canManage />);
    fireEvent.click(screen.getAllByRole("row")[1]);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery/scans/s1",
    );
  });

  it("has no Upload results or View unmanaged agents above the table, nor Clear scans to view", () => {
    hoisted.scans = [scan()];
    const { unmount } = router(<ScansTab orgName="acme" canManage />);
    expect(screen.queryByRole("button", { name: "Upload results" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "View unmanaged agents" })).not.toBeInTheDocument();
    unmount();
    router(<ScansTab orgName="acme" canManage={false} />);
    expect(screen.queryByRole("button", { name: "Clear scans" })).not.toBeInTheDocument();
  });

  it("puts its actions in the slot the page gives, and no search above the table", () => {
    hoisted.scans = [scan()];
    const slot = document.createElement("div");
    document.body.appendChild(slot);
    router(<ScansTab orgName="acme" canManage actionsSlot={slot} />);
    const inSlot = within(slot);
    expect(inSlot.getByRole("button", { name: "Clear scans" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Clear scans" })).toHaveLength(1);
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    slot.remove();
  });

  it("clears the finished scans after saying which agents are kept and which go", () => {
    hoisted.scans = [scan()];
    router(<ScansTab orgName="acme" canManage />);
    fireEvent.click(screen.getByRole("button", { name: "Clear scans" }));
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.title).toBe("Clear all scans?");
    expect(opts.description).toContain("Agents still found are kept.");
    expect(opts.description).toContain(
      "Unmanaged agents that are no longer found or were deleted, and that no remaining scan " +
        "lists, are removed for good.",
    );
    opts.onConfirm();
    expect(hoisted.clear).toHaveBeenCalledTimes(1);
  });

  it("says scans not finished are kept when clearing, whatever the page shows", () => {
    // Only a page is loaded: Clear scans counts every scan, and the server keeps active ones.
    hoisted.scans = [scan({ id: "s2", status: "pending" })];
    router(<ScansTab orgName="acme" canManage />);
    fireEvent.click(screen.getByRole("button", { name: "Clear scans" }));
    expect(hoisted.addConfirmation.mock.calls[0][0].description).toContain(
      "Scans that are queued, running or waiting for results are kept.",
    );
  });

  it("disables Clear scans when there is no scan", () => {
    router(<ScansTab orgName="acme" canManage />);
    expect(screen.getByRole("button", { name: "Clear scans" })).toBeDisabled();
  });

  it("deletes a finished scan from its row after confirming, without opening it", () => {
    hoisted.scans = [scan()];
    router(<ScansTab orgName="acme" canManage />);
    fireEvent.click(screen.getByRole("button", { name: "Delete the scan started 2 days ago" }));
    expect(screen.getByTestId("location")).not.toHaveTextContent("/scans/");
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.title).toBe("Delete this scan?");
    expect(opts.description).toContain("with its call results and its list of agents");
    expect(opts.description).toContain("Agents still found are kept.");
    expect(opts.description).toContain("that no remaining scan lists, are removed for good");
    expect(opts.description).toContain("This can't be undone.");
    expect(opts.confirmButtonText).toBe("Delete scan");
    expect(opts.confirmButtonColor).toBe("error");
    expect(hoisted.deleteScan).not.toHaveBeenCalled();
    opts.onConfirm();
    expect(hoisted.deleteScan).toHaveBeenCalledWith("s1", expect.anything());
  });

  it("offers Delete only for finished scans, and only with the manage permission", () => {
    hoisted.scans = [
      scan({ id: "s2", status: "pending", results: [] }),
      scan({ id: "s3", status: "queued", results: [] }),
      runningScan({ id: "s4" }),
      scan(),
      cancelledScan(),
    ];
    const { unmount } = router(<ScansTab orgName="acme" canManage />);
    const rows = screen.getAllByRole("row").slice(1);
    const canDelete = rows.map(
      (r) => !!within(r).queryByRole("button", { name: /Delete the scan started/ }),
    );
    expect(canDelete).toEqual([false, false, false, true, true]);
    unmount();
    router(<ScansTab orgName="acme" canManage={false} />);
    expect(screen.queryByRole("button", { name: /Delete the scan started/ })).toBeNull();
  });

  it("pages the scans on the server, back to the first page when rows per page change", () => {
    hoisted.scans = [scan()];
    hoisted.scansTotal = 45;
    router(<ScansTab orgName="acme" canManage />);
    expect(lastScanQuery()).toEqual({ limit: 20, offset: 0 });
    expect(screen.getByText("1–20 of 45")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(lastScanQuery()).toEqual({ limit: 20, offset: 20 });
    expect(openSelect("Rows per page:")).toEqual(["10", "20", "50", "100"]);
    fireEvent.click(screen.getByRole("option", { name: "50" }));
    expect(lastScanQuery()).toEqual({ limit: 50, offset: 0 });
  });

  it("goes back a page when a delete empties the page", () => {
    hoisted.scans = [scan()];
    hoisted.scansTotal = 21;
    const ui = () => (
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <ScansTab orgName="acme" canManage />
      </MemoryRouter>
    );
    const { rerender } = render(ui());
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(lastScanQuery()).toEqual({ limit: 20, offset: 20 });
    // The only scan of page 2 was deleted.
    hoisted.scans = [];
    hoisted.scansTotal = 20;
    rerender(ui());
    expect(lastScanQuery()).toEqual({ limit: 20, offset: 0 });
  });

  it("does not say there are no scans while an emptied page gives way to the one before", () => {
    hoisted.scans = [];
    hoisted.scansTotal = 21;
    router(<ScansTab orgName="acme" canManage />);
    expect(screen.queryByText("No scans yet")).not.toBeInTheDocument();
  });

  it("shows no pager when every scan fits on the smallest page", () => {
    hoisted.scans = [scan()];
    router(<ScansTab orgName="acme" canManage />);
    expect(screen.queryByRole("button", { name: "Go to next page" })).not.toBeInTheDocument();
  });

  it("shows a running scan's progress and cancels it from its row", () => {
    hoisted.scans = [runningScan()];
    router(<ScansTab orgName="acme" canManage />);
    const row = screen.getAllByRole("row")[1];
    expect(within(row).getByText("Running")).toBeInTheDocument();
    expect(within(row).getByText("1 of 3 connectors done")).toBeInTheDocument();
    // A queued connector has no name yet: the row counts the connectors.
    expect(within(row).getByText("3 connectors")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /Upload results/ })).not.toBeInTheDocument();
    fireEvent.click(within(row).getByRole("button", { name: /Cancel the scan started/ }));
    // Cancel does not also open the scan.
    expect(screen.getByTestId("location")).not.toHaveTextContent("/scans/");
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.description).toContain("Agents already found stay");
    opts.onConfirm();
    expect(hoisted.cancel).toHaveBeenCalledWith("s1", expect.anything());
  });

  it("offers Cancel for a queued scan's row, and none for a finished one", () => {
    hoisted.scans = [scan({ id: "s2", status: "queued", results: [] }), scan()];
    router(<ScansTab orgName="acme" canManage />);
    const [queued, finished] = screen.getAllByRole("row").slice(1);
    expect(within(finished).queryByRole("button", { name: /Cancel the scan/ })).toBeNull();
    fireEvent.click(within(queued).getByRole("button", { name: /Cancel the scan started/ }));
    hoisted.addConfirmation.mock.calls[0][0].onConfirm();
    expect(hoisted.cancel).toHaveBeenCalledWith("s2", expect.anything());
  });

  it("shows a cancelled scan as Cancelled", () => {
    hoisted.scans = [cancelledScan()];
    router(<ScansTab orgName="acme" canManage />);
    const row = screen.getAllByRole("row")[1];
    expect(within(row).getByText("Cancelled")).toBeInTheDocument();
    expect(within(row).queryByText("Failed")).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /Cancel the scan/ })).not.toBeInTheDocument();
  });
});

describe("ScanProgressCard", () => {
  const sourceScan = () =>
    scan({
      connectionIds: ["c2"],
      results: [
        {
          connectionId: "c2",
          connectionName: "GitHub acme",
          provider: "github",
          outcome: "partial",
          findingsCount: 2,
          calls: [],
          scannedRepositories: ["acme/api", "acme/web"],
          failedRepositories: [{ name: "acme/big", message: "clone timed out" }],
        },
      ],
    });

  it("says a file upload recorded the scan", () => {
    const upload = scan({
      inventoryUpload: true,
      connectionIds: ["c3"],
      results: [
        {
          connectionId: "c3",
          connectionName: "HR inventory",
          provider: "custom",
          outcome: "ok",
          findingsCount: 3,
          calls: [{ call: "Uploaded CSV file", outcome: "ok", items: 3 }],
        },
      ],
    });
    render(<ScanProgressCard scan={upload} connections={[]} />);
    expect(screen.getByText("Inventory file uploaded · 3 agents found.")).toBeInTheDocument();
  });

  it("shows the failed repositories with their reasons", () => {
    render(<ScanProgressCard scan={sourceScan()} connections={[]} />);
    expect(screen.getByText("Repositories: 2 scanned, 1 failed")).toBeInTheDocument();
    const failed = screen.getByRole("list", { name: "Failed repositories" });
    expect(within(failed).getByText("acme/big")).toBeInTheDocument();
    expect(within(failed).getByText("clone timed out")).toBeInTheDocument();
  });

  it("lists the scanned repositories on request", () => {
    render(<ScanProgressCard scan={sourceScan()} connections={[]} />);
    expect(screen.queryByText("acme/api")).not.toBeInTheDocument();
    const toggle = screen.getByRole("button", { name: "Show 2 scanned repositories" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(toggle);
    const list = screen.getByRole("list", { name: "Scanned repositories" });
    expect(toggle).toHaveAttribute("aria-controls", list.id);
    expect(within(list).getAllByRole("listitem").map((l) => l.textContent)).toEqual([
      "acme/api",
      "acme/web",
    ]);
    fireEvent.click(screen.getByRole("button", { name: "Hide scanned repositories" }));
    expect(screen.queryByText("acme/api")).not.toBeInTheDocument();
  });

  it("names a connection the scan has no name for from the connections", () => {
    render(
      <ScanProgressCard
        scan={runningScan()}
        connections={[connection({ id: "c3", name: "Inventory", provider: "custom" })]}
      />,
    );
    expect(screen.getByText("Inventory")).toBeInTheDocument();
    expect(screen.getByText("Your inventory · Not started")).toBeInTheDocument();
    expect(screen.queryByText("c3")).not.toBeInTheDocument();
    expect(screen.getByText("Waiting")).toBeInTheDocument();
  });

  it("stays after the scan ends: how long it took, what it found, and each connector's steps", () => {
    const finished = scan({
      startedAt: "2026-11-10T00:00:00Z",
      finishedAt: "2026-11-10T00:03:12Z",
      findingsCount: 3,
      results: [
        {
          connectionId: "c1",
          connectionName: "OpenAI prod",
          provider: "openai",
          outcome: "ok",
          findingsCount: 3,
          calls: [{ call: "GET /v1/agents", outcome: "ok", items: 3 }],
        },
      ],
    });
    render(<ScanProgressCard scan={finished} connections={[]} />);
    expect(screen.getByText("Progress")).toBeInTheDocument();
    // Only how long it took: when it started is the page heading.
    expect(screen.getByText("3 min 12 s taken")).toBeInTheDocument();
    expect(screen.queryByText(/Started|Queued|Created/)).not.toBeInTheDocument();
    expect(screen.getByText("1 connector scanned · 3 agents found.")).toBeInTheDocument();
    expect(screen.getByText("OpenAI · Done · 3 agents found")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show 1 step" }));
    const steps = screen.getByRole("list", { name: "Steps done" });
    expect(within(steps).getByText("GET /v1/agents")).toBeInTheDocument();
  });

  it("marks the connectors a cancel stopped as Cancelled", () => {
    render(<ScanProgressCard scan={cancelledScan()} connections={[]} />);
    // The scan's status and the two connectors that did not finish.
    expect(screen.getAllByText("Cancelled")).toHaveLength(3);
    expect(screen.queryByText("cancelled")).not.toBeInTheDocument();
    expect(
      screen.getByText(/^1 of 3 connectors finished before the scan was cancelled/),
    ).toBeInTheDocument();
  });

  it.each([
    "superseded: a newer scan published results",
    "platform deleted: no results uploaded",
    "expired: no results within 1 hour",
  ])("says a scan command's scan ended without results (%s)", (message) => {
    const ended = scan({
      status: "failed",
      connectionIds: ["c2"],
      findingsCount: 0,
      results: [
        {
          connectionId: "c2",
          connectionName: "GitHub acme",
          provider: "github",
          outcome: "failed",
          message,
          findingsCount: 0,
          calls: [],
        },
      ],
    });
    render(<ScanProgressCard scan={ended} connections={[]} />);
    expect(
      screen.getByText("No results were published or uploaded for this scan."),
    ).toBeInTheDocument();
    expect(screen.getByText("GitHub · Ended without results")).toBeInTheDocument();
    expect(screen.getByText(message)).toBeInTheDocument();
    expect(screen.queryByText(/Done · 0 agents found/)).not.toBeInTheDocument();
    expect(screen.queryByText("Cancelled")).not.toBeInTheDocument();
  });

  it("says how many parts a waiting scan has", () => {
    const waiting = { ...sourceScan(), status: "pending" as const, partsReceived: 2, partsTotal: 3 };
    render(<ScanProgressCard scan={waiting} connections={[]} />);
    expect(
      screen.getByText("2 of 3 parts uploaded. Waiting for the remaining part files."),
    ).toBeInTheDocument();
  });

  it("shows no repositories for an AI platform", () => {
    render(<ScanProgressCard scan={scan()} connections={[]} />);
    expect(screen.getByText("OpenAI prod")).toBeInTheDocument();
    expect(screen.queryByText(/^Repositories/)).not.toBeInTheDocument();
  });
});

describe("ScanStatusChip", () => {
  it("shows a scan waiting for its scan command as Waiting for results", () => {
    render(<ScanStatusChip status="pending" />);
    expect(screen.getByText("Waiting for results")).toBeInTheDocument();
  });
});

describe("ScanFindings (scan page)", () => {
  const scanPage = (canManage = true) =>
    router(
      <Routes>
        <Route
          path="/organizations/:orgId/shadow-agent-discovery/scans/:scanId"
          element={
            <ScanFindings
              orgName="acme"
              listPath="/organizations/acme/shadow-agent-discovery"
              canManage={canManage}
            />
          }
        />
      </Routes>,
      "/organizations/acme/shadow-agent-discovery/scans/s1",
    );

  it("shows a running scan's progress, one row per connector", () => {
    hoisted.connections = [connection({ id: "c3", name: "Inventory", provider: "custom" })];
    hoisted.scanDetail = runningScan();
    scanPage();
    expect(screen.getByText("Progress")).toBeInTheDocument();
    expect(screen.getByText("1 of 3 connectors done.", { exact: false })).toBeInTheDocument();
    expect(screen.getByText(/elapsed$/)).toBeInTheDocument();
    const rows = within(screen.getByRole("list", { name: "Connectors" })).getAllByRole("listitem");
    expect(rows).toHaveLength(3);
    const [done, scanning, waiting] = rows;
    expect(within(done).getByText("OpenAI prod")).toBeInTheDocument();
    expect(within(done).getByText("OK")).toBeInTheDocument();
    expect(within(done).getByText("OpenAI · Done · 2 agents found")).toBeInTheDocument();
    expect(within(scanning).getByText("Scanning")).toBeInTheDocument();
    expect(
      within(scanning).getByText("Last step: ListAgentRuntimes (5 items)"),
    ).toBeInTheDocument();
    // A queued connector has no name in the scan yet: it comes from the connectors.
    expect(within(waiting).getByText("Inventory")).toBeInTheDocument();
    expect(within(waiting).getByText("Waiting")).toBeInTheDocument();
  });

  it("refreshes the scan's agents when a connector finishes or the scan ends, not on each poll", () => {
    hoisted.scanDetail = runningScan();
    const ui = () => (
      <MemoryRouter
        initialEntries={["/organizations/acme/shadow-agent-discovery/scans/s1"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route
            path="/organizations/:orgId/shadow-agent-discovery/scans/:scanId"
            element={<ScanFindings orgName="acme" listPath="/x" canManage />}
          />
        </Routes>
      </MemoryRouter>
    );
    const { rerender } = render(ui());
    expect(hoisted.refreshFindings).not.toHaveBeenCalled();
    // A poll with one more step done: same connectors done.
    const polled = runningScan();
    polled.results[1].calls = [...polled.results[1].calls, { call: "X", outcome: "ok", items: 1 }];
    hoisted.scanDetail = polled;
    rerender(ui());
    expect(hoisted.refreshFindings).not.toHaveBeenCalled();
    // AWS prod finished.
    const next = runningScan();
    next.results[1] = { ...next.results[1], outcome: "ok", findingsCount: 4 };
    hoisted.scanDetail = next;
    rerender(ui());
    expect(hoisted.refreshFindings).toHaveBeenCalledTimes(1);
    // The scan ended.
    hoisted.scanDetail = { ...next, status: "succeeded" };
    rerender(ui());
    expect(hoisted.refreshFindings).toHaveBeenCalledTimes(2);
  });

  it("lists the steps a connector finished on request", () => {
    hoisted.scanDetail = runningScan();
    scanPage();
    expect(screen.queryByRole("list", { name: "Steps done" })).not.toBeInTheDocument();
    const toggle = screen.getByRole("button", { name: "Show 3 steps done" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(toggle);
    const steps = screen.getByRole("list", { name: "Steps done" });
    expect(toggle).toHaveAttribute("aria-controls", steps.id);
    expect(within(steps).getAllByRole("listitem")).toHaveLength(3);
    expect(within(steps).getByText("Permission denied")).toBeInTheDocument();
  });

  it("cancels a running scan after confirming, only with the manage permission", () => {
    hoisted.scanDetail = runningScan();
    const { unmount } = scanPage(false);
    expect(screen.queryByRole("button", { name: "Cancel scan" })).not.toBeInTheDocument();
    unmount();
    scanPage();
    fireEvent.click(screen.getByRole("button", { name: "Cancel scan" }));
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.title).toBe("Cancel this scan?");
    opts.onConfirm();
    expect(hoisted.cancel).toHaveBeenCalledWith("s1", expect.anything());
  });

  it("keeps the progress of a cancelled scan, with no Cancel scan or Scan details", () => {
    hoisted.scanDetail = cancelledScan();
    scanPage();
    expect(screen.getByText("Progress")).toBeInTheDocument();
    expect(
      screen.getByText(/^1 of 3 connectors finished before the scan was cancelled/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel scan" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Scan details" })).not.toBeInTheDocument();
  });

  it("deletes a finished scan after confirming, then goes back to the scans", () => {
    hoisted.scanDetail = scan();
    scanPage();
    expect(screen.queryByRole("button", { name: "Cancel scan" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Delete scan" }));
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.title).toBe("Delete this scan?");
    expect(opts.confirmButtonText).toBe("Delete scan");
    expect(hoisted.deleteScan).not.toHaveBeenCalled();
    opts.onConfirm();
    expect(hoisted.deleteScan).toHaveBeenCalledWith("s1", expect.anything());
    // Only a delete that succeeded leaves the page.
    expect(screen.getByTestId("location")).toHaveTextContent("/scans/s1");
    act(() => hoisted.deleteScan.mock.calls[0][1].onSuccess());
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery?tab=scans",
    );
  });

  it("goes back to the scans when someone else already deleted the scan, not on other errors", () => {
    hoisted.scanDetail = scan();
    scanPage();
    fireEvent.click(screen.getByRole("button", { name: "Delete scan" }));
    hoisted.addConfirmation.mock.calls[0][0].onConfirm();
    const opts = hoisted.deleteScan.mock.calls[0][1];
    act(() => opts.onError(Object.assign(new Error("x"), { status: 500 })));
    expect(screen.getByTestId("location")).toHaveTextContent("/scans/s1");
    act(() => opts.onError(Object.assign(new Error("not found"), { status: 404 })));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery?tab=scans",
    );
  });

  it("offers Delete scan only for a finished scan, with the manage permission", () => {
    hoisted.scanDetail = runningScan();
    const { unmount } = scanPage();
    expect(screen.queryByRole("button", { name: "Delete scan" })).not.toBeInTheDocument();
    unmount();
    hoisted.scanDetail = scan();
    scanPage(false);
    expect(screen.queryByRole("button", { name: "Delete scan" })).not.toBeInTheDocument();
  });

  it("keeps the pending scan's cancel wording", () => {
    hoisted.scanDetail = scan({ status: "pending", results: [] });
    scanPage();
    fireEvent.click(screen.getByRole("button", { name: "Cancel scan" }));
    const opts = hoisted.addConfirmation.mock.calls[0][0];
    expect(opts.description).toContain("stops waiting for results");
    expect(opts.cancelButtonText).toBe("Keep waiting");
  });
});

describe("AnalyzeSection", () => {
  const statuses = [
    {
      capability: {
        key: "bedrock.registry",
        title: "AWS Agent Registry agent records",
        description: "Agent records in each registry.",
        signals: ["bedrock.registry_agent_record"],
        needs: ["scanAgentRegistry"],
      },
      available: false,
      missing: ["Scan the AWS Agent Registry"],
    },
    {
      capability: {
        key: "bedrock.agentcore",
        title: "AgentCore runtimes",
        description: "Agent runtimes in each region.",
        signals: ["bedrock.agentcore_runtime"],
        needs: ["scanAgentCore"],
      },
      available: true,
      missing: [],
    },
  ];

  it("simply says what an agent platform's scan lists", () => {
    render(
      <AnalyzeSection
        providerName="Amazon Bedrock"
        statuses={statuses}
        notListed={["Classic agent instructions and prompt overrides."]}
      />,
    );
    expect(screen.getByText("What does Agent Manager list?")).toBeInTheDocument();
    expect(
      screen.getByText(
        "AWS Agent Registry agent records, AgentCore runtimes, with read-only calls.",
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "See what it lists" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("What Agent Manager lists");
    expect(dialog).toHaveTextContent("A scan makes only these read-only calls to Amazon Bedrock.");
    expect(dialog).toHaveTextContent("Agent records in each registry.");
    expect(dialog).toHaveTextContent("Agent runtimes in each region.");
    expect(dialog).toHaveTextContent("Not read or listedClassic agent instructions and prompt overrides.");
    expect(dialog).not.toHaveTextContent(/Available|Not available|Needs:/);
  });

  it("says what the scan looks for in a source repository host", () => {
    render(<AnalyzeSection providerName="GitHub" statuses={statuses} sourceHost />);
    expect(screen.getByText("What does the scan look for?")).toBeInTheDocument();
    expect(screen.getByText("1 of 2 with these options.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "See what it looks for" }));
    expect(screen.getByRole("dialog")).toHaveTextContent("The scan runs on your machine");
  });

  it("renders nothing for a platform without capabilities", () => {
    const { container } = render(<AnalyzeSection providerName="X" statuses={[]} />);
    expect(container).toBeEmptyDOMElement();
  });
});

const sourceHostSpec = (over: Partial<ShadowProviderSpec> = {}): ShadowProviderSpec => ({
  provider: "github",
  displayName: "GitHub",
  description: "",
  endpoints: [],
  fields: [],
  permissions: [
    {
      title: "Fine-grained personal access token (read-only), for private repositories",
      summary: "The scan command asks for it in your terminal when it runs.",
      items: ["Repository permissions: Contents: Read-only."],
    },
  ],
  docs: ["https://docs.github.com/en/authentication"],
  sourceHost: true,
  capabilities: [],
  ...over,
});

describe("SourceScanGuide", () => {
  it("explains the GitHub scan in a dialog, with worded documentation links", () => {
    render(<SourceScanGuide spec={sourceHostSpec()} />);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "How it works" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("How GitHub scanning works");
    expect(dialog).toHaveTextContent("Save the organization and repositories here");
    expect(dialog).toHaveTextContent("when private repositories are included");
    expect(dialog).toHaveTextContent("Repository permissions: Contents: Read-only.");
    expect(dialog).toHaveTextContent("Your Git token, your LLM key and your code");
    const link = within(dialog).getByRole("link", { name: "GitHub documentation" });
    expect(link).toHaveAttribute("href", "https://docs.github.com/en/authentication");
    expect(link).toHaveAttribute("target", "_blank");
    expect(dialog).not.toHaveTextContent("docs.github.com");
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
  });
});

describe("DocLinks", () => {
  it("numbers several links of one platform instead of showing their addresses", () => {
    render(
      <DocLinks
        spec={sourceHostSpec({
          displayName: "Amazon Bedrock",
          docs: ["https://docs.aws.amazon.com/a", "https://docs.aws.amazon.com/b"],
        })}
      />,
    );
    expect(
      screen.getByRole("link", { name: "Amazon Bedrock documentation (1 of 2)" }),
    ).toHaveAttribute("href", "https://docs.aws.amazon.com/a");
    expect(screen.getByRole("link", { name: "Amazon Bedrock documentation (2 of 2)" })).toBeVisible();
    expect(screen.queryByText(/docs\.aws\.amazon\.com/)).not.toBeInTheDocument();
  });
});

type RunnerMutateOptions = {
  onSuccess: (r: ShadowRunnerScanResponse) => void;
  onError: (e: unknown) => void;
};
const DOTS = "•".repeat(48);
// The copy button of the command, or of the scan token shown under it.
const copyButton = (fieldId: "shadow-scan-command" | "shadow-scan-token") =>
  within(screen.getByTestId(fieldId)).getByRole("button", { name: "Copy code" });
// The clipboard the copy buttons write to (jsdom has none).
const mockClipboard = () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  return writeText;
};
const issuedScan = (over: Partial<ShadowRunnerScanResponse> = {}): ShadowRunnerScanResponse => ({
  scanId: "s9",
  token: "tok-1",
  expiresAt: "2026-11-17T10:00:00Z",
  ampUrl: "https://amp.example.com",
  image: "ghcr.io/wso2/scanner:1.0",
  ...over,
});

describe("GenerateCommandDialog", () => {
  type MutateOptions = RunnerMutateOptions;
  const target = connection({
    id: "c2",
    name: "WSO2 GitHub",
    provider: "github",
    settings: { organization: "wso2", allRepositories: true },
  });
  const spec = sourceHostSpec();

  it("offers AI-enhanced detection with no AI warning", () => {
    render(
      <GenerateCommandDialog orgName="acme" target={target} spec={spec} onClose={vi.fn()} />,
    );
    fireEvent.click(screen.getByRole("switch", { name: /^AI-enhanced detection/ }));
    expect(screen.queryByText(/can make mistakes/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    expect(hoisted.generate).toHaveBeenLastCalledWith(
      { connectionId: "c2", aiReview: true, directUpload: false },
      expect.anything(),
    );
  });

  it("shows the command, composed from the saved settings and the issued scan", () => {
    render(
      <GenerateCommandDialog orgName="acme" target={target} spec={spec} onClose={vi.fn()} />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    expect(hoisted.generate).toHaveBeenLastCalledWith(
      { connectionId: "c2", aiReview: false, directUpload: false },
      expect.anything(),
    );
    const opts = hoisted.generate.mock.lastCall?.[1] as MutateOptions;
    // Without direct upload no token is issued.
    act(() => opts.onSuccess(issuedScan({ token: undefined, expiresAt: undefined })));
    // The command as one line: its " \\" line continuations joined.
    const code = (screen.getByText(/--scan-id s9/).textContent ?? "").replace(/ \\\n\s*/g, " ");
    expect(code).not.toMatch(/AMP_URL|AMP_SCAN_TOKEN/);
    expect(code).toContain("ghcr.io/wso2/scanner:1.0 scan --scan-id s9");
    expect(code).toContain("--github-org wso2 --all-repos");
    expect(screen.getByText(/shows as Waiting for results until you upload/)).toBeInTheDocument();
    expect(screen.queryByText(/Shown once/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate" })).not.toBeInTheDocument();
  });

  it("starts with direct upload off, and with it on issues a command that asks for the token", () => {
    const writeText = mockClipboard();
    render(
      <GenerateCommandDialog orgName="acme" target={target} spec={spec} onClose={vi.fn()} />,
    );
    const direct = screen.getByRole("switch", { name: /^Upload results directly/ });
    expect(direct).not.toBeChecked();
    // Like AI-enhanced detection, it always says what the option does when it is on.
    const help = /When the scan ends, the command asks to upload the results with a one-hour/;
    expect(screen.getByText(help)).toBeInTheDocument();
    fireEvent.click(direct);
    expect(screen.getByText(help)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    expect(hoisted.generate).toHaveBeenLastCalledWith(
      { connectionId: "c2", aiReview: false, directUpload: true },
      expect.anything(),
    );
    const opts = hoisted.generate.mock.lastCall?.[1] as MutateOptions;
    act(() => opts.onSuccess(issuedScan()));
    const code = (screen.getByText(/--scan-id s9/).textContent ?? "").replace(/ \\\n\s*/g, " ");
    expect(code).toContain("-e AMP_URL=https://amp.example.com");
    // The command passes the bare variable: the scan asks for the token.
    expect(code).toContain("-e AMP_SCAN_TOKEN ghcr.io/wso2/scanner:1.0 scan --scan-id s9");
    expect(code).not.toContain("AMP_SCAN_TOKEN=");
    // The token has a field of its own, shown as dots: the page never holds its text.
    expect(within(screen.getByTestId("shadow-scan-token")).getByText(DOTS)).toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain("tok-1");
    expect(screen.getByText(/Shown once. Run the command in a terminal/)).toHaveTextContent(
      "When it asks for the scan token, copy the token with its copy button and paste it there.",
    );
    // The command copies as shown, with no token.
    fireEvent.click(copyButton("shadow-scan-command"));
    const copied = String(writeText.mock.lastCall?.[0]).replace(/ \\\n\s*/g, " ");
    expect(copied).toBe(code);
    expect(copied).not.toContain("tok-1");
    // The token's copy button copies only the token.
    fireEvent.click(copyButton("shadow-scan-token"));
    expect(writeText).toHaveBeenLastCalledWith("tok-1");
  });

  it("never shows a command again after closing, and closes only with Close", () => {
    const onClose = vi.fn();
    const { rerender } = render(
      <GenerateCommandDialog orgName="acme" target={target} spec={spec} onClose={onClose} />,
    );
    fireEvent.click(screen.getByRole("switch", { name: /^Upload results directly/ }));
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    const opts = hoisted.generate.mock.lastCall?.[1] as MutateOptions;
    act(() => opts.onSuccess(issuedScan({ token: "secret", expiresAt: "bad date" })));
    // The command is kept only in the dialog, not in the mutation cache.
    expect(hoisted.resetGenerate).toHaveBeenCalled();
    expect(screen.getByText(/valid for 1 hour, and only for this scan;/)).toBeInTheDocument();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);

    rerender(
      <GenerateCommandDialog orgName="acme" target={null} spec={spec} onClose={onClose} />,
    );
    rerender(
      <GenerateCommandDialog orgName="acme" target={target} spec={spec} onClose={onClose} />,
    );
    expect(screen.queryByText("secret")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Generate" })).toBeInTheDocument();
    // Reopened, direct upload is off again.
    expect(screen.getByRole("switch", { name: /^Upload results directly/ })).not.toBeChecked();
  });

  it("says why the command could not be generated", () => {
    render(
      <GenerateCommandDialog orgName="acme" target={target} spec={spec} onClose={vi.fn()} />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    const opts = hoisted.generate.mock.lastCall?.[1] as MutateOptions;
    act(() => opts.onError({ message: "Not found" }));
    expect(screen.getByText("Not found")).toBeInTheDocument();
  });
});

describe("ConnectionEditor (source code repositories)", () => {
  const githubSpec = (): ShadowProviderSpec =>
    sourceHostSpec({
      // github.com only: no API URL to change.
      fields: [
        { key: "organization", label: "Organization or user account", kind: "text", required: true },
        { key: "allRepositories", label: "Scan every repository", kind: "checkbox", required: false },
        {
          key: "repositories",
          label: "Repositories",
          kind: "list",
          required: true,
          option: "!allRepositories",
        },
        {
          key: "privateRepositories",
          label: "Include private repositories",
          kind: "checkbox",
          required: false,
          defaultBool: true,
        },
        {
          key: "readCiFiles",
          label: "Also read CI pipeline definitions",
          kind: "checkbox",
          required: false,
          defaultBool: true,
        },
      ],
    });
  const openNew = () => {
    hoisted.providers = [githubSpec()];
    router(
      <Routes>
        <Route path="/new" element={<ConnectionEditor orgName="acme" listPath="/list" />} />
        <Route path="/list" element={<div>Platforms list</div>} />
      </Routes>,
      "/new",
    );
    fireEvent.click(screen.getByRole("button", { name: "Connect GitHub" }));
  };
  // The command as one line: its " \\" line continuations joined.
  const commandText = () =>
    (screen.getByText(/--scan-id/).textContent ?? "").replace(/ \\\n\s*/g, " ");

  const openPicker = (providers: ShadowProviderSpec[]) => {
    hoisted.providers = providers;
    router(
      <Routes>
        <Route path="/new" element={<ConnectionEditor orgName="acme" listPath="/list" />} />
      </Routes>,
      "/new",
    );
  };
  const aiPlatform = (provider: ShadowProvider, displayName: string): ShadowProviderSpec =>
    sourceHostSpec({ provider, displayName, sourceHost: false, permissions: [], docs: [] });

  it("groups the platforms to add into AI platforms and Source code, with logos and tags", () => {
    openPicker([
      githubSpec(),
      aiPlatform("anthropic", "Anthropic"),
      aiPlatform("openai", "OpenAI"),
    ]);
    const ai = screen.getByRole("region", { name: "AI platforms" });
    const source = screen.getByRole("region", { name: "Source code repositories" });
    // In display order, whatever order the server lists them in.
    expect(within(ai).getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual([
      "Connect OpenAI",
      "Connect Anthropic",
    ]);
    expect(within(ai).getAllByText("Read-only key")).toHaveLength(2);
    expect(
      screen.getByRole("button", { name: "Connect OpenAI" }),
    ).toHaveAccessibleDescription("Assistants and agents in your OpenAI projects");
    expect(within(source).getByRole("button", { name: "Connect GitHub" })).toBeInTheDocument();
    expect(within(source).getByText("Runs on your machine")).toBeInTheDocument();
    expect(within(source).getByText("Agents in your repositories' code")).toBeInTheDocument();
  });

  it("chooses a platform card from the keyboard", () => {
    openPicker([githubSpec(), aiPlatform("openai", "OpenAI")]);
    const card = screen.getByRole("button", { name: "Connect GitHub" });
    expect(card).toHaveAttribute("tabindex", "0");
    act(() => card.focus());
    expect(card).toHaveFocus();
    fireEvent.keyDown(card, { key: "Enter" });
    expect(screen.getByText("Scan command")).toBeInTheDocument();
  });

  it("chooses a platform card with Space", () => {
    openPicker([aiPlatform("openai", "OpenAI")]);
    const card = screen.getByRole("button", { name: "Connect OpenAI" });
    act(() => card.focus());
    fireEvent.keyDown(card, { key: " " });
    fireEvent.keyUp(card, { key: " " });
    expect(screen.queryByRole("button", { name: "Connect OpenAI" })).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /Name/ })).toHaveValue("OpenAI connector");
  });

  it("puts the chosen source in the URL and shows its form", () => {
    openPicker([githubSpec(), aiPlatform("openai", "OpenAI")]);
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/new$/);
    fireEvent.click(screen.getByRole("button", { name: "Connect GitHub" }));
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/new\?source=github$/);
    expect(screen.getByText("Scan command")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect OpenAI" })).not.toBeInTheDocument();
  });

  it("opens the form of the source in the URL on a direct visit", () => {
    hoisted.providers = [githubSpec()];
    router(
      <Routes>
        <Route path="/new" element={<ConnectionEditor orgName="acme" listPath="/list" />} />
      </Routes>,
      "/new?source=github",
    );
    expect(screen.getByText("Scan command")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /Name/ })).toHaveValue("GitHub connector");
    expect(screen.queryByRole("button", { name: "Connect GitHub" })).not.toBeInTheDocument();
  });

  it("shows the picker for an unknown source in the URL", () => {
    hoisted.providers = [githubSpec()];
    router(
      <Routes>
        <Route path="/new" element={<ConnectionEditor orgName="acme" listPath="/list" />} />
      </Routes>,
      "/new?source=nope",
    );
    expect(screen.getByRole("button", { name: "Connect GitHub" })).toBeInTheDocument();
  });

  it("goes back to the picker from the form's back link, keeping where the user came from", () => {
    hoisted.providers = [githubSpec()];
    render(
      <MemoryRouter
        initialEntries={[{ pathname: "/new", state: { from: "/list?tab=platforms&type=code" } }]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route path="/new" element={<ConnectionEditor orgName="acme" listPath="/list" />} />
        </Routes>
        <ShowLocation />
      </MemoryRouter>,
    );
    expect(screen.getByRole("link", { name: /Back to Shadow Agent Discovery/ })).toHaveAttribute(
      "href",
      "/list?tab=platforms&type=code",
    );
    fireEvent.click(screen.getByRole("button", { name: "Connect GitHub" }));
    const back = screen.getByRole("link", { name: /Back to Add a source/ });
    expect(back).toHaveAttribute("href", "/new");
    fireEvent.click(back);
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/new$/);
    expect(screen.getByRole("button", { name: "Connect GitHub" })).toBeInTheDocument();
    // The state came along: the picker's back link still returns to the filtered list.
    expect(screen.getByRole("link", { name: /Back to Shadow Agent Discovery/ })).toHaveAttribute(
      "href",
      "/list?tab=platforms&type=code",
    );
  });

  it("is not an unsaved change to choose a source; Cancel returns to the picker", () => {
    openNew();
    expect(hoisted.guardDirty).toBe(false);
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    expect(hoisted.guardDirty).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/new$/);
    expect(screen.getByRole("button", { name: "Connect GitHub" })).toBeInTheDocument();
    expect(hoisted.guardDirty).toBe(false);
    // Choosing again starts a fresh form.
    fireEvent.click(screen.getByRole("button", { name: "Connect GitHub" }));
    expect(screen.getByRole("textbox", { name: /Organization or user account/ })).toHaveValue("");
    expect(hoisted.guardDirty).toBe(false);
  });

  it("drops the issued command when the user goes back to the picker", () => {
    openNew();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: "Scan every repository" }));
    fireEvent.click(screen.getByRole("switch", { name: /^Upload results directly/ }));
    fireEvent.click(screen.getByRole("button", { name: "Add source and get command" }));
    const created = hoisted.createConnection.mock.lastCall?.[1] as {
      onSuccess: (c: { id: string; name: string }) => void;
    };
    act(() => created.onSuccess({ id: "c9", name: "GitHub connection" }));
    const opts = hoisted.generate.mock.lastCall?.[1] as RunnerMutateOptions;
    act(() => opts.onSuccess(issuedScan()));
    expect(screen.getByTestId("shadow-scan-token")).toHaveTextContent(DOTS);
    fireEvent.click(screen.getByRole("link", { name: /Back to Add a source/ }));
    fireEvent.click(screen.getByRole("button", { name: "Connect GitHub" }));
    expect(commandText()).not.toMatch(/tok-1|s9/);
    expect(screen.queryByTestId("shadow-scan-token")).not.toBeInTheDocument();
    expect(screen.getByRole("switch", { name: /^Upload results directly/ })).not.toBeChecked();
    expect(screen.getByRole("button", { name: "Add source and get command" })).toBeEnabled();
  });

  it("keeps a command that arrives after going back off the next form", () => {
    openNew();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: "Scan every repository" }));
    fireEvent.click(screen.getByRole("button", { name: "Add source and get command" }));
    const created = hoisted.createConnection.mock.lastCall?.[1] as {
      onSuccess: (c: { id: string; name: string }) => void;
    };
    act(() => created.onSuccess({ id: "c9", name: "GitHub connection" }));
    const opts = hoisted.generate.mock.lastCall?.[1] as RunnerMutateOptions;
    // Back to the picker and GitHub again before the command comes back.
    fireEvent.click(screen.getByRole("link", { name: /Back to Add a source/ }));
    fireEvent.click(screen.getByRole("button", { name: "Connect GitHub" }));
    act(() => opts.onSuccess(issuedScan()));
    expect(commandText()).not.toMatch(/tok-1|s9/);
    expect(screen.getByRole("button", { name: "Add source and get command" })).toBeEnabled();
  });

  it("keeps a save that finishes after going back off the next form of the same source", () => {
    openNew();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: "Scan every repository" }));
    fireEvent.click(screen.getByRole("button", { name: "Add source and get command" }));
    const created = hoisted.createConnection.mock.lastCall?.[1] as {
      onSuccess: (c: { id: string; name: string }) => void;
    };
    fireEvent.click(screen.getByRole("link", { name: /Back to Add a source/ }));
    fireEvent.click(screen.getByRole("button", { name: "Connect GitHub" }));
    hoisted.generate.mockClear();
    act(() => created.onSuccess({ id: "c9", name: "GitHub connection" }));
    expect(hoisted.generate).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Add source and get command" })).toBeEnabled();
    expect(hoisted.guardDirty).toBe(false);
  });

  it("editing: Cancel and the back link still return to where the user came from", () => {
    hoisted.providers = [githubSpec()];
    hoisted.connection = connection({
      id: "c7",
      name: "Acme repos",
      provider: "github",
      settings: { organization: "acme", allRepositories: true },
    });
    render(
      <MemoryRouter
        initialEntries={[{ pathname: "/c7/edit", state: { from: "/list?tab=platforms" } }]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route
            path="/:connectionId/edit"
            element={<ConnectionEditor orgName="acme" listPath="/list" />}
          />
          <Route path="/list" element={<div>Sources list</div>} />
        </Routes>
        <ShowLocation />
      </MemoryRouter>,
    );
    expect(screen.getByRole("link", { name: /Back to Shadow Agent Discovery/ })).toHaveAttribute(
      "href",
      "/list?tab=platforms",
    );
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByTestId("location")).toHaveTextContent("/list?tab=platforms");
    expect(screen.getByText("Sources list")).toBeInTheDocument();
  });

  it("adds --ai-review with AI-enhanced detection", () => {
    openNew();
    const ai = screen.getByRole("switch", { name: /^AI-enhanced detection/ });
    fireEvent.click(ai);
    expect(commandText()).toContain("--ai-review");
    fireEvent.click(ai);
    expect(commandText()).not.toContain("--ai-review");
  });

  it("scans github.com only: no server URL to set and no connection test", () => {
    openNew();
    expect(
      screen.queryByText(/GitHub API URL|Self-hosted|Enterprise Server/),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Advanced configuration/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Test connection" })).not.toBeInTheDocument();
    expect(commandText()).not.toContain("--github-api-url");
  });

  it("never passes a stored self-hosted server URL to the scan command", () => {
    hoisted.providers = [githubSpec()];
    hoisted.connection = connection({
      id: "c7",
      name: "Acme repos",
      provider: "github",
      endpoints: { api: "https://ghes.example.com/api/v3" },
      settings: { organization: "acme", allRepositories: true },
    });
    router(
      <Routes>
        <Route
          path="/:connectionId/edit"
          element={<ConnectionEditor orgName="acme" listPath="/list" />}
        />
      </Routes>,
      "/c7/edit",
    );
    expect(
      screen.getByText(/saved with a self-hosted GitHub server, which is no longer supported/),
    ).toBeInTheDocument();
    expect(commandText()).toContain("--github-org acme --all-repos");
    expect(commandText()).not.toMatch(/github-api-url|ghes\.example\.com/);
    fireEvent.click(screen.getByRole("button", { name: "Save and get command" }));
    // Saved even unchanged, without the stored URL: saving drops it.
    expect(hoisted.updateConnection).toHaveBeenCalledTimes(1);
    expect(hoisted.updateConnection.mock.calls[0][0].endpoints).toEqual({});
  });

  it("treats a source saved with the github.com API URL as an ordinary one", () => {
    hoisted.providers = [githubSpec()];
    hoisted.connection = connection({
      id: "c7",
      name: "Acme repos",
      provider: "github",
      // Earlier versions stored the default.
      endpoints: { api: "https://api.github.com" },
      settings: { organization: "acme", allRepositories: true },
    });
    router(
      <Routes>
        <Route
          path="/:connectionId/edit"
          element={<ConnectionEditor orgName="acme" listPath="/list" />}
        />
      </Routes>,
      "/c7/edit",
    );
    expect(screen.queryByText(/self-hosted GitHub server/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save and get command" }));
    // Unchanged: nothing to save, the command is issued.
    expect(hoisted.updateConnection).not.toHaveBeenCalled();
    expect(hoisted.generate).toHaveBeenCalledTimes(1);
  });

  it("shows the scan command next to the form, following the organization field", () => {
    openNew();
    expect(screen.getByText("Scan command")).toBeInTheDocument();
    expect(commandText()).toContain("--github-org <organization> --repos=<repositories>");
    // Direct upload starts off: no Agent Manager address or token.
    expect(screen.getByRole("switch", { name: /^Upload results directly/ })).not.toBeChecked();
    expect(commandText()).not.toMatch(/AMP_URL|AMP_SCAN_TOKEN/);
    fireEvent.click(screen.getByRole("switch", { name: /^Upload results directly/ }));
    expect(commandText()).toContain("-e AMP_SCAN_TOKEN <scanner-image> scan");
    expect(screen.queryByTestId("shadow-scan-token")).not.toBeInTheDocument();
    // Placeholders do not run: nothing to copy yet.
    expect(screen.queryByRole("button", { name: "Copy code" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    expect(commandText()).toContain("--github-org acme --repos=<repositories>");
    fireEvent.click(screen.getByRole("checkbox", { name: "Scan every repository" }));
    expect(commandText()).toContain("--github-org acme --all-repos --include-private --read-ci");
    expect(screen.getByText(/filled in when you save/)).toBeInTheDocument();
    // The command comes with saving: there is no separate Generate command here.
    expect(screen.queryByRole("button", { name: "Generate command" })).not.toBeInTheDocument();
  });

  it("adds the platform, then issues the command and shows it filled in", () => {
    openNew();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: "Scan every repository" }));
    fireEvent.click(screen.getByRole("switch", { name: /^AI-enhanced detection/ }));
    fireEvent.click(screen.getByRole("switch", { name: /^Upload results directly/ }));
    fireEvent.click(screen.getByRole("button", { name: "Add source and get command" }));
    expect(hoisted.createConnection).toHaveBeenCalledTimes(1);
    expect(hoisted.createConnection.mock.lastCall?.[0]).toMatchObject({
      provider: "github",
      settings: { organization: "acme", allRepositories: true },
    });
    expect(hoisted.generate).not.toHaveBeenCalled();
    const created = hoisted.createConnection.mock.lastCall?.[1] as {
      onSuccess: (c: { id: string; name: string }) => void;
    };
    act(() => created.onSuccess({ id: "c9", name: "GitHub connection" }));
    expect(hoisted.generate).toHaveBeenLastCalledWith(
      { connectionId: "c9", aiReview: true, directUpload: true },
      expect.anything(),
    );
    const opts = hoisted.generate.mock.lastCall?.[1] as RunnerMutateOptions;
    act(() => opts.onSuccess(issuedScan()));
    // Kept only in the page's state, not in the mutation cache.
    expect(hoisted.resetGenerate).toHaveBeenCalled();
    expect(commandText()).toContain("-e AMP_SCAN_TOKEN ghcr.io/wso2/scanner:1.0 scan --scan-id s9");
    expect(commandText()).toContain("--ai-review");
    expect(screen.getByText(/Shown once. Run the command in a terminal/)).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /Organization or user account/ })).toBeDisabled();
    expect(
      screen.queryByRole("button", { name: "Add source and get command" }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByTestId("location")).toHaveTextContent("/list?tab=platforms");
  });

  it("keeps the issued token out of the command, and copies it from its own field", () => {
    const writeText = mockClipboard();
    openNew();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: "Scan every repository" }));
    fireEvent.click(screen.getByRole("switch", { name: /^Upload results directly/ }));
    fireEvent.click(screen.getByRole("button", { name: "Add source and get command" }));
    const created = hoisted.createConnection.mock.lastCall?.[1] as {
      onSuccess: (c: { id: string; name: string }) => void;
    };
    act(() => created.onSuccess({ id: "c9", name: "GitHub connection" }));
    const opts = hoisted.generate.mock.lastCall?.[1] as RunnerMutateOptions;
    act(() => opts.onSuccess(issuedScan({ token: "eyJ.real-token.sig" })));
    expect(commandText()).toContain("-e AMP_SCAN_TOKEN ghcr.io/wso2/scanner:1.0 scan");
    // The real token is nowhere on the page, not even in an attribute.
    expect(document.body.innerHTML).not.toContain("real-token");
    expect(screen.getByText("Scan token")).toBeInTheDocument();
    expect(screen.getByTestId("shadow-scan-token")).toHaveTextContent(DOTS);
    // The command copies without the token.
    fireEvent.click(copyButton("shadow-scan-command"));
    const copied = String(writeText.mock.lastCall?.[0]);
    expect(copied).toContain("-e AMP_SCAN_TOKEN \\\n");
    expect(copied).not.toContain("real-token");
    expect(copied.replace(/ \\\n\s*/g, " ")).toBe(commandText());
    // The token's own copy button copies only the token, to paste at the scan's prompt.
    fireEvent.click(copyButton("shadow-scan-token"));
    expect(writeText).toHaveBeenLastCalledWith("eyJ.real-token.sig");
    expect(writeText).toHaveBeenCalledTimes(2);
  });

  it("retries only the scan command when it fails after the platform is saved", () => {
    openNew();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: "Scan every repository" }));
    fireEvent.click(screen.getByRole("button", { name: "Add source and get command" }));
    const created = hoisted.createConnection.mock.lastCall?.[1] as {
      onSuccess: (c: { id: string; name: string }) => void;
    };
    act(() => created.onSuccess({ id: "c9", name: "GitHub connection" }));
    const opts = hoisted.generate.mock.lastCall?.[1] as RunnerMutateOptions;
    act(() => opts.onError({ message: "Scanner unavailable" }));
    expect(screen.getByText("Scanner unavailable")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(hoisted.createConnection).toHaveBeenCalledTimes(1);
    expect(hoisted.generate).toHaveBeenCalledTimes(2);
    expect(hoisted.generate).toHaveBeenLastCalledWith(
      { connectionId: "c9", aiReview: false, directUpload: false },
      expect.anything(),
    );
  });

  it("keeps the issued command on what was saved: locked chips cannot be removed", () => {
    openNew();
    fireEvent.change(screen.getByRole("textbox", { name: /Organization or user account/ }), {
      target: { value: "acme" },
    });
    const repos = screen.getByRole("textbox", { name: /^Repositories/ });
    fireEvent.change(repos, { target: { value: "payments" } });
    fireEvent.keyDown(repos, { key: "Enter" });
    // Removable while the form is open.
    expect(screen.getByRole("button", { name: "payments" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add source and get command" }));
    const created = hoisted.createConnection.mock.lastCall?.[1] as {
      onSuccess: (c: { id: string; name: string }) => void;
    };
    act(() => created.onSuccess({ id: "c9", name: "GitHub connection" }));
    const opts = hoisted.generate.mock.lastCall?.[1] as RunnerMutateOptions;
    act(() => opts.onSuccess(issuedScan()));
    // Locked: the chip is plain text, not a removable button, so no key removes it.
    expect(screen.queryByRole("button", { name: "payments" })).not.toBeInTheDocument();
    fireEvent.keyUp(screen.getByText("payments"), { key: "Delete" });
    expect(screen.getByText("payments")).toBeInTheDocument();
    expect(commandText()).toContain("--repos=payments");
  });
});

describe("Inventory tab (Bring your own inventory)", () => {
  const INVENTORY = "/organizations/acme/shadow-agent-discovery?tab=platforms&type=inventory";
  const tab = (canManage = true) => (
    <ConnectionsTab orgName="acme" canManage={canManage} onAdd={vi.fn()} onEdit={vi.fn()} />
  );
  const openTab = (canManage = true) => {
    hoisted.providers = [inventorySpec()];
    return router(tab(canManage), INVENTORY);
  };
  const choose = (file: File) =>
    fireEvent.change(screen.getByTestId("inventory-file-input"), { target: { files: [file] } });
  const jsonFile = () => new File(['{"agents":[]}'], "agents.json", { type: "application/json" });
  const upload = () => fireEvent.click(screen.getByRole("button", { name: "Upload" }));
  /** Uploads a file to an org with no inventory source: the source is created first. */
  const firstUpload = (file: File = jsonFile()) => {
    openTab();
    choose(file);
    upload();
    act(() =>
      hoisted.createConnection.mock.calls[0][1].onSuccess(
        connection({ id: "c9", name: "Your inventory", provider: "custom" }),
      ),
    );
  };

  it("shows the upload area on the Inventory tab, with no source added", () => {
    openTab();
    expect(screen.getByRole("tab", { name: "Inventory" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(
      screen.getByText(
        "Agents from the files you upload, in the Agent Manager format (JSON, CSV or Excel).",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Inventory file")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upload" })).toBeDisabled();
    // An upload area, not a list: no search, no Add source, no source table and nothing
    // uploaded yet.
    expect(screen.queryByPlaceholderText("Search connectors")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add source" })).not.toBeInTheDocument();
    expect(screen.queryByText("Other inventory sources")).not.toBeInTheDocument();
    expect(screen.queryByText(/^Last upload/)).not.toBeInTheDocument();
    expect(screen.queryByText("No inventory files added")).not.toBeInTheDocument();
  });

  it("creates Your inventory on the first upload, uploads to it and shows what it gave", async () => {
    const file = jsonFile();
    openTab();
    choose(file);
    upload();
    expect(hoisted.createConnection).toHaveBeenCalledWith(
      { name: "Your inventory", provider: "custom", endpoints: {}, settings: {} },
      expect.anything(),
    );
    expect(hoisted.uploadInventory).not.toHaveBeenCalled();
    act(() =>
      hoisted.createConnection.mock.calls[0][1].onSuccess(
        connection({ id: "c9", name: "Your inventory", provider: "custom" }),
      ),
    );
    expect(hoisted.uploadInventory).toHaveBeenCalledWith(
      { connectionId: "c9", file },
      expect.anything(),
    );
    await act(async () => hoisted.uploadInventory.mock.calls[0][1].onSuccess(uploadResult()));
    // The file is dropped from the mutation's cache.
    expect(hoisted.resetInventory).toHaveBeenCalled();
    const result = screen.getByRole("alert");
    expect(result).toHaveTextContent("12 agents saved, 1 agent left out.");
    expect(result).toHaveTextContent("Ignored column (not stored): secret");
    fireEvent.click(within(result).getByRole("button", { name: "Show details" }));
    expect(within(result).getByText("Left out")).toBeInTheDocument();
    expect(within(result).getByText("Agent 4: no name")).toBeInTheDocument();
    // Upload another file starts afresh.
    fireEvent.click(screen.getByRole("button", { name: "Upload another file" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upload" })).toBeDisabled();
  });

  it("links to the scan the upload recorded", async () => {
    firstUpload();
    await act(async () => hoisted.uploadInventory.mock.calls[0][1].onSuccess(uploadResult()));
    fireEvent.click(within(screen.getByRole("alert")).getByRole("button", { name: "View scan" }));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery/scans/s-up",
    );
  });

  it("names the new source so it does not clash with another source's name", () => {
    hoisted.connections = [connection({ name: "your inventory" })];
    openTab();
    choose(jsonFile());
    upload();
    expect(hoisted.createConnection.mock.calls[0][0].name).toBe("Your inventory 2");
  });

  it("shows why an upload failed, and uploads again to the source it created", async () => {
    firstUpload();
    await act(async () =>
      hoisted.uploadInventory.mock.calls[0][1].onError(
        Object.assign(new Error("The file has no name column."), { status: 400 }),
      ),
    );
    expect(screen.getByText("The file has no name column.")).toBeInTheDocument();
    upload();
    expect(hoisted.createConnection).toHaveBeenCalledTimes(1);
    expect(hoisted.uploadInventory).toHaveBeenCalledTimes(2);
    expect(hoisted.uploadInventory.mock.calls[1][0].connectionId).toBe("c9");
  });

  describe("while Agent Manager is busy", () => {
    const ORG = "Another upload in this organization is being saved. Try again in a few seconds.";
    const orgBusy = () =>
      Object.assign(new Error(ORG), {
        status: 503,
        body: { message: ORG, code: "SHADOW_UPLOAD_ORG_BUSY" },
      });
    const answer = async (call: number, r: { ok: unknown } | { error: unknown }) => {
      const opts = hoisted.uploadInventory.mock.calls[call][1];
      await act(async () => ("ok" in r ? opts.onSuccess(r.ok) : opts.onError(r.error)));
    };
    const wait = async (ms: number) => {
      await act(async () => {
        vi.advanceTimersByTime(ms);
      });
    };

    afterEach(() => {
      vi.useRealTimers();
    });

    it("waits, counting down, then uploads the same file again", async () => {
      vi.useFakeTimers();
      const file = jsonFile();
      firstUpload(file);
      await answer(0, { error: orgBusy() });
      expect(
        screen.getByText(
          statusText(
            "Waiting for another upload in this organization to finish. Trying again in 10 s.",
          ),
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText(ORG)).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Upload" })).toBeDisabled();
      await wait(1000);
      expect(screen.getByText(/Trying again in 9 s\./)).toBeInTheDocument();
      await wait(9000);
      expect(hoisted.uploadInventory).toHaveBeenCalledTimes(2);
      expect(hoisted.uploadInventory.mock.calls[1][0]).toEqual({ connectionId: "c9", file });
      await answer(1, { ok: uploadResult() });
      expect(screen.getByRole("alert")).toHaveTextContent("12 agents saved");
    });

    it("stops waiting on Stop waiting and keeps the file chosen", async () => {
      vi.useFakeTimers();
      firstUpload();
      await answer(0, { error: orgBusy() });
      fireEvent.click(screen.getByRole("button", { name: "Stop waiting" }));
      await wait(30000);
      expect(hoisted.uploadInventory).toHaveBeenCalledTimes(1);
      expect(screen.queryByText(/Trying again/)).not.toBeInTheDocument();
      expect(screen.queryByText(ORG)).not.toBeInTheDocument();
      expect(screen.getByText("agents.json")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Upload" })).toBeEnabled();
    });

    it("shows any other error at once", async () => {
      vi.useFakeTimers();
      firstUpload();
      await answer(0, { error: Object.assign(new Error("audit down"), { status: 503 }) });
      expect(screen.getByText(/couldn't record the upload in the audit log/)).toBeInTheDocument();
      expect(screen.queryByText(/Trying again/)).not.toBeInTheDocument();
      await wait(30000);
      expect(hoisted.uploadInventory).toHaveBeenCalledTimes(1);
    });
  });

  it("creates the source with no notice of its own, and says once, plainly, why it failed", () => {
    openTab();
    // The tab reports the outcome: the hook shows no success or error notice.
    expect(hoisted.createOptions).toEqual({ silent: true });
    choose(jsonFile());
    upload();
    act(() =>
      hoisted.createConnection.mock.calls[0][1].onError(
        Object.assign(new Error("HTTP error! status: 500"), { status: 500 }),
      ),
    );
    expect(
      screen.getByText(
        "The file was not uploaded: its inventory source could not be created. Try again.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/HTTP error/)).not.toBeInTheDocument();
    expect(hoisted.uploadInventory).not.toHaveBeenCalled();
    expect(hoisted.refreshConnections).not.toHaveBeenCalled();
  });

  it("on a name clash, refreshes the sources and uploads to the one the list shows", async () => {
    const view = openTab();
    choose(jsonFile());
    upload();
    await act(async () =>
      hoisted.createConnection.mock.calls[0][1].onError(
        Object.assign(new Error("HTTP error! status: 409"), { status: 409 }),
      ),
    );
    expect(
      screen.getByText("A source with the same name was added at the same time. Try again."),
    ).toBeInTheDocument();
    expect(hoisted.refreshConnections).toHaveBeenCalledTimes(1);
    // The refreshed list has the source another tab just added.
    hoisted.connections = [connection({ id: "c7", name: "Your inventory", provider: "custom" })];
    view.rerender(
      <MemoryRouter
        initialEntries={[INVENTORY]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        {tab()}
        <ShowLocation />
      </MemoryRouter>,
    );
    upload();
    expect(hoisted.createConnection).toHaveBeenCalledTimes(1);
    expect(hoisted.uploadInventory.mock.calls[0][0].connectionId).toBe("c7");
  });

  it("when the created source is gone, refreshes the sources and creates one again", async () => {
    firstUpload();
    await act(async () =>
      hoisted.uploadInventory.mock.calls[0][1].onError(
        Object.assign(new Error("HTTP error! status: 404"), { status: 404 }),
      ),
    );
    expect(
      screen.getByText("The source was not found. It may have been deleted."),
    ).toBeInTheDocument();
    expect(hoisted.refreshConnections).toHaveBeenCalledTimes(1);
    // The list still shows no source: the next Upload creates one, not reuse c9.
    upload();
    expect(hoisted.createConnection).toHaveBeenCalledTimes(2);
    expect(hoisted.uploadInventory).toHaveBeenCalledTimes(1);
  });

  it("keeps Upload disabled, with the file kept, until the sources are refreshed", async () => {
    let refreshed!: () => void;
    hoisted.refreshConnections.mockImplementationOnce(
      () => new Promise<void>((resolve) => { refreshed = resolve; }),
    );
    firstUpload();
    await act(async () =>
      hoisted.uploadInventory.mock.calls[0][1].onError(
        Object.assign(new Error("HTTP error! status: 404"), { status: 404 }),
      ),
    );
    // The list is still the stale one: a second click must not upload to the same source.
    expect(screen.getByRole("button", { name: "Upload" })).toBeDisabled();
    upload();
    expect(hoisted.uploadInventory).toHaveBeenCalledTimes(1);
    expect(hoisted.createConnection).toHaveBeenCalledTimes(1);
    await act(async () => refreshed());
    expect(screen.getByRole("button", { name: "Upload" })).toBeEnabled();
    upload();
    expect(hoisted.createConnection).toHaveBeenCalledTimes(2);
  });

  it("forgets the source it created when the org changes", async () => {
    const view = router(
      <ConnectionsTab orgName="acme" canManage onAdd={vi.fn()} onEdit={vi.fn()} />,
      INVENTORY,
    );
    choose(jsonFile());
    upload();
    act(() =>
      hoisted.createConnection.mock.calls[0][1].onSuccess(
        connection({ id: "c9", name: "Your inventory", provider: "custom" }),
      ),
    );
    await act(async () =>
      hoisted.uploadInventory.mock.calls[0][1].onError(
        Object.assign(new Error("The file has no name column."), { status: 400 }),
      ),
    );
    view.rerender(
      <MemoryRouter
        initialEntries={[INVENTORY]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <ConnectionsTab orgName="other" canManage onAdd={vi.fn()} onEdit={vi.fn()} />
        <ShowLocation />
      </MemoryRouter>,
    );
    // The other org starts afresh: no file chosen, and its first upload creates its source.
    expect(screen.getByRole("button", { name: "Upload" })).toBeDisabled();
    choose(jsonFile());
    upload();
    expect(hoisted.createConnection).toHaveBeenCalledTimes(2);
    expect(hoisted.uploadInventory).toHaveBeenCalledTimes(1);
  });

  it("sends one create and one upload for a quick double click", async () => {
    openTab();
    choose(jsonFile());
    upload();
    upload();
    expect(hoisted.createConnection).toHaveBeenCalledTimes(1);
    act(() =>
      hoisted.createConnection.mock.calls[0][1].onSuccess(
        connection({ id: "c9", name: "Your inventory", provider: "custom" }),
      ),
    );
    upload();
    expect(hoisted.uploadInventory).toHaveBeenCalledTimes(1);
    // Once the upload fails, Upload works again.
    await act(async () =>
      hoisted.uploadInventory.mock.calls[0][1].onError(
        Object.assign(new Error("HTTP error! status: 500"), { status: 500 }),
      ),
    );
    upload();
    upload();
    expect(hoisted.uploadInventory).toHaveBeenCalledTimes(2);
    expect(hoisted.createConnection).toHaveBeenCalledTimes(1);
  });

  it("uploads to the existing source without creating one, and shows the last upload", () => {
    hoisted.connections = [
      connection(),
      connection({
        id: "c3",
        name: "Your inventory",
        provider: "custom",
        lastUploadAt: "2026-11-12T00:00:00Z",
      }),
    ];
    const file = jsonFile();
    openTab();
    expect(screen.getByText("Last upload: 2 days ago")).toBeInTheDocument();
    // One source: no table of sources.
    expect(screen.queryByText("Other inventory sources")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Delete / })).not.toBeInTheDocument();
    choose(file);
    upload();
    expect(hoisted.createConnection).not.toHaveBeenCalled();
    expect(hoisted.uploadInventory).toHaveBeenCalledWith(
      { connectionId: "c3", file },
      expect.anything(),
    );
  });

  it("uploads to the source with the newest upload, and lists no other sources", () => {
    hoisted.connections = [
      connection({
        id: "c3",
        name: "Inventory",
        provider: "custom",
        lastUploadAt: "2026-11-12T00:00:00Z",
      }),
      // Newer, but no file uploaded yet.
      connection({
        id: "c4",
        name: "HR inventory",
        provider: "custom",
        createdAt: "2026-11-20T00:00:00Z",
      }),
      connection({
        id: "c5",
        name: "Sales inventory",
        provider: "custom",
        lastUploadAt: "2026-11-15T00:00:00Z",
      }),
    ];
    openTab();
    expect(screen.queryByText("Other inventory sources")).not.toBeInTheDocument();
    expect(screen.queryByText("HR inventory")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Delete / })).not.toBeInTheDocument();
    choose(jsonFile());
    upload();
    expect(hoisted.createConnection).not.toHaveBeenCalled();
    expect(hoisted.uploadInventory.mock.calls[0][0].connectionId).toBe("c5");
  });

  it("uploads to the newest created source when none has an upload", () => {
    hoisted.connections = [
      connection({ id: "c3", name: "Inventory", provider: "custom" }),
      connection({
        id: "c4",
        name: "HR inventory",
        provider: "custom",
        createdAt: "2026-11-20T00:00:00Z",
      }),
    ];
    openTab();
    choose(jsonFile());
    upload();
    expect(hoisted.uploadInventory.mock.calls[0][0].connectionId).toBe("c4");
  });

  it("offers no upload or delete without the manage permission", () => {
    hoisted.connections = [
      connection({ id: "c3", name: "Inventory", provider: "custom" }),
      connection({ id: "c4", name: "HR inventory", provider: "custom" }),
    ];
    openTab(false);
    expect(
      screen.getByText(
        "You need permission to manage Shadow Agent Discovery to upload an inventory file.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Upload" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("inventory-file-input")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Delete / })).not.toBeInTheDocument();
  });

  it("shows each format's fields, an example and its template", () => {
    openTab();
    const tabs = within(screen.getByRole("tablist", { name: "Inventory file format" }))
      .getAllByRole("tab")
      .map((t) => t.textContent);
    expect(tabs).toEqual(["JSON", "CSV", "Excel"]);
    const fields = screen.getByRole("table", { name: "Inventory fields" });
    expect(within(fields).getAllByRole("row")).toHaveLength(5);
    expect(within(fields).getByText("labels")).toBeInTheDocument();
    // JSON: labels are an object, and the example is a whole file.
    expect(within(fields).getByText('{"team":"support","region":"eu"}')).toBeInTheDocument();
    expect(screen.getByLabelText("Example JSON file")).toHaveTextContent('"agents": [');
    expect(screen.getByText(/an agents array, one object per agent/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Download template" }));
    expect(hoisted.downloadTemplate).toHaveBeenLastCalledWith("json");

    fireEvent.click(screen.getByRole("tab", { name: "CSV" }));
    expect(screen.getByText(/first row is the column names/)).toBeInTheDocument();
    expect(screen.getByLabelText("Example CSV file").textContent).toBe(
      'id,name,owner,labels\nhr-bot,"HR, ""helper""",Ana,team=support; region=eu',
    );
    expect(
      within(screen.getByRole("table", { name: "Inventory fields" })).getByText(
        "team=support; region=eu",
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Download template" }));
    expect(hoisted.downloadTemplate).toHaveBeenLastCalledWith("csv");

    fireEvent.click(screen.getByRole("tab", { name: "Excel" }));
    const sheet = screen.getByRole("table", { name: "Example Excel sheet" });
    expect(within(sheet).getByText("hr-bot")).toBeInTheDocument();
    expect(within(sheet).getByText("D")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Download template" }));
    expect(hoisted.downloadTemplate).toHaveBeenLastCalledWith("xlsx");
  });

  it("rejects a file of another kind or over 5 MB, and opens the tab of a known kind", () => {
    openTab();
    choose(new File(["x"], "agents.txt"));
    expect(screen.getByText("Choose a .json, .csv or .xlsx file.")).toBeInTheDocument();
    const big = new File(["x"], "agents.json");
    Object.defineProperty(big, "size", { value: 5 * 1024 * 1024 + 1 });
    choose(big);
    expect(
      screen.getByText("This file is larger than 5 MB, the most Agent Manager accepts."),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upload" })).toBeDisabled();
    // A CSV chosen on the JSON tab opens the CSV tab.
    choose(new File(["id,name\n"], "agents.csv", { type: "text/csv" }));
    expect(screen.getByRole("tab", { name: "CSV" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("agents.csv")).toBeInTheDocument();
    expect(screen.queryByText(/Choose a \.json/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upload" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Remove agents.csv" }));
    expect(screen.queryByText("agents.csv")).not.toBeInTheDocument();
  });

  it("keeps the chosen file when another format tab is shown", () => {
    openTab();
    choose(new File(["id,name\n"], "agents.csv", { type: "text/csv" }));
    fireEvent.click(screen.getByRole("tab", { name: "JSON" }));
    // The file's name and its format chip.
    const chosen = screen.getByText("agents.csv").parentElement as HTMLElement;
    expect(within(chosen).getByText("CSV")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upload" })).toBeEnabled();
  });

  it("splits rows left out from warnings, in the uploaded file's wording", async () => {
    openTab();
    choose(new File(["id,name\n"], "agents.csv", { type: "text/csv" }));
    // The JSON tab is shown, but the file is CSV: rows, not agents.
    fireEvent.click(screen.getByRole("tab", { name: "JSON" }));
    upload();
    act(() =>
      hoisted.createConnection.mock.calls[0][1].onSuccess(
        connection({ id: "c9", provider: "custom" }),
      ),
    );
    await act(async () =>
      hoisted.uploadInventory.mock.calls[0][1].onSuccess({
        ...uploadResult(),
        agentsSaved: 10,
        leftOut: 1,
        problems: [
          { row: 4, message: "no name", leftOut: true },
          { row: 7, message: "createdAt is not a date; left empty", leftOut: false },
        ],
        problemCount: 2,
      }),
    );
    const result = screen.getByRole("alert");
    expect(result).toHaveTextContent(
      "10 agents saved, 1 row left out. 1 row saved with a warning.",
    );
    fireEvent.click(within(result).getByRole("button", { name: "Show details" }));
    expect(within(result).getByText("Row 4: no name")).toBeInTheDocument();
    expect(within(result).getByText("Saved with a warning")).toBeInTheDocument();
    expect(
      within(result).getByText("Row 7: createdAt is not a date; left empty"),
    ).toBeInTheDocument();
    expect(within(result).queryByText(/Showing the first/)).not.toBeInTheDocument();
  });

  it("says when the server sent only the first problems", async () => {
    firstUpload();
    await act(async () =>
      hoisted.uploadInventory.mock.calls[0][1].onSuccess({
        ...uploadResult(),
        leftOut: 80,
        problemCount: 80,
        problems: Array.from({ length: 50 }, (_v, i) => ({
          row: i + 1,
          message: "no name",
          leftOut: true,
        })),
      }),
    );
    const result = screen.getByRole("alert");
    expect(result).toHaveTextContent("12 agents saved, 80 agents left out.");
    fireEvent.click(within(result).getByRole("button", { name: "Show details" }));
    expect(within(result).getByText("Showing the first 50 of 80.")).toBeInTheDocument();
  });

  it("shows the smaller size limit when the deployment caps request bodies", async () => {
    const { globalConfig } = await import("@agent-management-platform/types");
    const config = globalConfig as unknown as Record<string, unknown>;
    const saved = config.maxRequestBodyBytes;
    config.maxRequestBodyBytes = 57344;
    try {
      openTab();
      // 56 KB for the whole request, less 1 KB for the multipart framing.
      expect(screen.getByText("Up to 55 KB and 5,000 agents")).toBeInTheDocument();
      const big = new File(["x"], "agents.json");
      Object.defineProperty(big, "size", { value: 56321 });
      choose(big);
      expect(
        screen.getByText("This file is larger than 55 KB, the most Agent Manager accepts."),
      ).toBeInTheDocument();
    } finally {
      config.maxRequestBodyBytes = saved;
    }
  });
});

describe("ConnectionEditor (Bring your own inventory links)", () => {
  it("does not offer Bring your own inventory when adding a source", () => {
    hoisted.providers = [
      { ...inventorySpec(), provider: "openai", displayName: "OpenAI", fileUpload: false },
      inventorySpec(),
      sourceHostSpec(),
    ];
    router(
      <Routes>
        <Route path="/new" element={<ConnectionEditor orgName="acme" listPath="/list" />} />
      </Routes>,
      "/new",
    );
    const groups = screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
    expect(groups).toEqual(["AI platforms", "Source code repositories"]);
    expect(
      screen.queryByRole("button", { name: "Connect Bring your own inventory" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("File upload")).not.toBeInTheDocument();
  });

  it("sends a link to add an inventory source to the Inventory tab", () => {
    hoisted.providers = [inventorySpec()];
    page("/organizations/acme/shadow-agent-discovery/platforms/new?source=custom");
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery?tab=platforms&type=inventory",
    );
    expect(screen.getByRole("tab", { name: "Inventory" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(hoisted.createConnection).not.toHaveBeenCalled();
  });

  it("sends a link to edit an inventory source to the Inventory tab", () => {
    hoisted.providers = [inventorySpec()];
    hoisted.connection = connection({ id: "c3", name: "Inventory", provider: "custom" });
    page("/organizations/acme/shadow-agent-discovery/platforms/c3/edit");
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/shadow-agent-discovery?tab=platforms&type=inventory",
    );
  });
});

describe("inventory file helpers", () => {
  it("explains an audit outage", () => {
    expect(inventoryUploadErrorMessage(Object.assign(new Error("x"), { status: 503 }))).toBe(
      "Agent Manager couldn't record the upload in the audit log, so nothing was saved. " +
        "Try again later.",
    );
  });

  it("shows Agent Manager's own message for the hourly limit and a busy server", () => {
    const err = (status: number, message: string) =>
      Object.assign(new Error(message), { status });
    const limit = "This organization uploaded 10 inventory files in the last hour, the most it " +
      "can. Try again after 14:05 UTC.";
    expect(inventoryUploadErrorMessage(err(429, limit))).toBe(limit);
    expect(inventoryUploadErrorMessage(err(429, "HTTP error! status: 429"))).toMatch(
      /the most inventory files it can in an hour/,
    );
    const busy = "Agent Manager is busy saving other uploads. Try again in a few seconds.";
    expect(inventoryUploadErrorMessage(err(503, busy))).toBe(busy);
    const orgBusy = "Another upload in this organization is being saved. Try again in a few " +
      "seconds.";
    expect(
      inventoryUploadErrorMessage(
        Object.assign(err(503, orgBusy), { body: { code: "SHADOW_UPLOAD_ORG_BUSY" } }),
      ),
    ).toBe(orgBusy);
    expect(inventoryUploadErrorMessage(err(503, "audit unavailable"))).toMatch(/audit log/);
  });

  it("shows Agent Manager's own message when the organization stores the most agents", () => {
    const cap = "This organization stores 50,000 discovered agents, the most it can. Delete the agents " +
      "it no longer needs in Unmanaged agents, or delete a source and its agents in Sources, " +
      "then upload again.";
    expect(inventoryUploadErrorMessage(Object.assign(new Error(cap), { status: 409 }))).toBe(cap);
    expect(
      inventoryUploadErrorMessage(Object.assign(new Error("HTTP error! status: 409"), {
        status: 409,
      })),
    ).toMatch(/stores the most discovered agents it can/);
  });

  it("never takes an upload for the latest cloud scan", () => {
    expect(latestCloudScan({ latestScan: scan({ inventoryUpload: true }) })).toBeUndefined();
    expect(latestCloudScan({ latestScan: scan() })?.id).toBe("s1");
    expect(latestCloudScan(undefined)).toBeUndefined();
  });

  it("knows a file's format by its extension", () => {
    expect(inventoryFormatOf("a.JSON")).toBe("json");
    expect(inventoryFormatOf("a.csv")).toBe("csv");
    expect(inventoryFormatOf("a.xlsx")).toBe("xlsx");
    expect(inventoryFormatOf("a.xls")).toBeUndefined();
    expect(inventoryFormatOf("xlsx")).toBeUndefined();
  });

  it("builds the examples from the fields", () => {
    const fields = inventorySpec().inventoryFields ?? [];
    expect(JSON.parse(exampleJson(fields))).toEqual({
      agents: [
        {
          id: "hr-bot",
          name: 'HR, "helper"',
          owner: "Ana",
          labels: { team: "support", region: "eu" },
        },
      ],
    });
    expect(exampleCsv(fields).split("\n")[0]).toBe("id,name,owner,labels");
    expect(csvValue("plain")).toBe("plain");
    expect(csvValue('a "b"')).toBe('"a ""b"""');
  });
});

describe("ConnectionEditor (AI platforms)", () => {
  const openaiSpec = (): ShadowProviderSpec => ({
    provider: "openai",
    displayName: "OpenAI",
    description: "Assistants in your OpenAI organization.",
    endpoints: [
      {
        key: "api",
        label: "API URL",
        default: "https://api.openai.com/v1",
        placeholders: [],
        advanced: true,
      },
    ],
    fields: [
      {
        key: "adminKey",
        label: "Admin API key",
        kind: "secret",
        required: true,
        docsPath: "/guides/shadow-agent-discovery/#openai",
      },
      { key: "note", label: "Note", kind: "text", required: false },
    ],
    permissions: [],
    docs: [],
    capabilities: [],
  });
  const passed = { ok: true, checks: [{ name: "List assistants", outcome: "ok" }] };
  const openNew = () => {
    hoisted.providers = [openaiSpec()];
    router(
      <Routes>
        <Route path="/new" element={<ConnectionEditor orgName="acme" listPath="/list" />} />
        <Route path="/list" element={<div>Platforms list</div>} />
      </Routes>,
      "/new",
    );
    fireEvent.click(screen.getByRole("button", { name: "Connect OpenAI" }));
  };
  const openEdit = () => {
    hoisted.providers = [openaiSpec()];
    hoisted.connection = connection({
      id: "c1",
      name: "OpenAI prod",
      provider: "openai",
      endpoints: { api: "https://api.openai.com/v1" },
      secretHints: { adminKey: "…abcd" },
    });
    router(
      <Routes>
        <Route
          path="/:connectionId/edit"
          element={<ConnectionEditor orgName="acme" listPath="/list" />}
        />
        <Route path="/list" element={<div>Platforms list</div>} />
      </Routes>,
      "/c1/edit",
    );
  };
  const setName = (v: string) =>
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: v } });

  it("links each field with a guide to its docs section, in a new tab", async () => {
    const { globalConfig } = await import("@agent-management-platform/types");
    const config = globalConfig as unknown as Record<string, unknown>;
    const saved = config.docsUrl;
    // The docs site of this version; a trailing slash is not doubled.
    config.docsUrl = "https://wso2.com/agent-platform/docs/v2026.11.0/";
    try {
      openNew();
      const link = screen.getByRole("link", {
        name: "Where do I find this? Admin API key (opens in a new tab)",
      });
      expect(link).toHaveAttribute(
        "href",
        "https://wso2.com/agent-platform/docs/v2026.11.0/guides/shadow-agent-discovery/#openai",
      );
      expect(link).toHaveAttribute("target", "_blank");
      expect(link).toHaveAttribute("rel", "noopener noreferrer");
      expect(link).toHaveTextContent("Where do I find this?");
      // A field without a guide has no link.
      expect(screen.getAllByRole("link", { name: /^Where do I find/ })).toHaveLength(1);
    } finally {
      config.docsUrl = saved;
    }
  });

  it("has no guide links when no docs site is configured", async () => {
    const { globalConfig } = await import("@agent-management-platform/types");
    const config = globalConfig as unknown as Record<string, unknown>;
    const saved = config.docsUrl;
    config.docsUrl = "";
    try {
      openNew();
      expect(screen.getByLabelText(/^Admin API key/, { selector: "input" })).toBeInTheDocument();
      expect(screen.queryByRole("link", { name: /^Where do I find/ })).not.toBeInTheDocument();
    } finally {
      config.docsUrl = saved;
    }
  });

  it("adding: tests the form's values without saving them", async () => {
    openNew();
    setName("OpenAI prod");
    fireEvent.change(screen.getByLabelText(/^Admin API key/, { selector: "input" }), {
      target: { value: "sk-admin" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Test connection" }));
    expect(hoisted.testDraft).toHaveBeenCalledTimes(1);
    const [body, opts] = hoisted.testDraft.mock.calls[0];
    expect(body).toMatchObject({
      name: "OpenAI prod",
      provider: "openai",
      endpoints: { api: "https://api.openai.com/v1" },
      settings: { adminKey: "sk-admin" },
    });
    expect(body).not.toHaveProperty("connectionId");
    expect(hoisted.createConnection).not.toHaveBeenCalled();
    act(() => opts.onSuccess(passed));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("Test results for OpenAI prod")).toBeInTheDocument();
    expect(
      within(dialog).getByText("The tested agent listings were readable."),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(hoisted.createConnection).not.toHaveBeenCalled();
    // What was tested is what Add source saves.
    fireEvent.click(screen.getByRole("button", { name: "Add source" }));
    expect(hoisted.createConnection.mock.calls[0][0]).toEqual(body);
  });

  it("does not test a form with missing values", () => {
    openNew();
    setName("OpenAI prod");
    fireEvent.click(screen.getByRole("button", { name: "Test connection" }));
    expect(hoisted.testDraft).not.toHaveBeenCalled();
    expect(screen.getByText("Admin API key is required")).toBeInTheDocument();
  });

  it("shows why a test could not run", () => {
    openNew();
    setName("OpenAI prod");
    fireEvent.change(screen.getByLabelText(/^Admin API key/, { selector: "input" }), {
      target: { value: "sk-admin" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Test connection" }));
    act(() => hoisted.testDraft.mock.calls[0][1].onError(new Error("unknown endpoint \"x\"")));
    expect(screen.getByText('unknown endpoint "x"')).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("drops a test's error once the values change or the test is tried again", () => {
    openNew();
    setName("OpenAI prod");
    const key = () => screen.getByLabelText(/^Admin API key/, { selector: "input" });
    const error = 'unknown endpoint "x"';
    const fail = (n: number) =>
      act(() => hoisted.testDraft.mock.calls[n][1].onError(new Error(error)));
    fireEvent.change(key(), { target: { value: "sk-admin" } });
    // An edit: the error was about other values.
    fireEvent.click(screen.getByRole("button", { name: "Test connection" }));
    fail(0);
    expect(screen.getByText(error)).toBeInTheDocument();
    fireEvent.change(key(), { target: { value: "sk-admin-2" } });
    expect(screen.queryByText(error)).not.toBeInTheDocument();
    // A retry the form stops before it reaches the service: the error arrives after the
    // key was cleared, then Test connection is clicked again.
    fireEvent.click(screen.getByRole("button", { name: "Test connection" }));
    fireEvent.change(key(), { target: { value: "" } });
    fail(1);
    expect(screen.getByText(error)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Test connection" }));
    expect(hoisted.testDraft).toHaveBeenCalledTimes(2);
    expect(screen.getByText("Admin API key is required")).toBeInTheDocument();
    expect(screen.queryByText(error)).not.toBeInTheDocument();
  });

  it("editing: tests the unsaved values against the saved source", () => {
    openEdit();
    setName("OpenAI renamed");
    fireEvent.click(screen.getByRole("button", { name: "Test connection" }));
    expect(hoisted.testDraft).toHaveBeenCalledTimes(1);
    const [body] = hoisted.testDraft.mock.calls[0];
    // An empty secret keeps the stored one: the service fills it in.
    expect(body).toEqual({
      connectionId: "c1",
      name: "OpenAI renamed",
      provider: "openai",
      endpoints: { api: "https://api.openai.com/v1" },
      settings: { note: "" },
    });
    expect(hoisted.updateConnection).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect({ connectionId: "c1", ...hoisted.updateConnection.mock.calls[0][0] }).toEqual(body);
  });

  it("disables saving, testing and the form while a test runs", () => {
    hoisted.testDraftPending = true;
    openNew();
    expect(screen.getByRole("button", { name: "Testing…" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Add source" })).toBeDisabled();
    expect(screen.getByRole("textbox", { name: "Name" })).toBeDisabled();
  });

  it("says what the test does, also to screen readers", () => {
    openNew();
    expect(screen.getByRole("button", { name: "Test connection" })).toHaveAccessibleDescription(
      "Check the credential and endpoints before you add the source. Nothing is saved.",
    );
  });

  it("drops a test still running for an earlier form", () => {
    openNew();
    expect(hoisted.resetTestDraft).toHaveBeenCalled();
  });
});

describe("ConnectionTestDialog", () => {
  const names = new Map([
    ["assistant", "Assistants"],
    ["vector_store", "Vector stores"],
  ]);

  it("says what each check means for a scan", () => {
    expect(checkUnlocksLine({ name: "a", outcome: "ok", unlocks: ["assistant"] }, names)).toBe(
      "A scan finds: Assistants",
    );
    expect(
      checkUnlocksLine(
        { name: "a", outcome: "permission_denied", unlocks: ["assistant", "vector_store"] },
        names,
      ),
    ).toBe("A scan misses: Assistants, Vector stores");
    expect(checkUnlocksLine({ name: "a", outcome: "skipped", unlocks: ["other"] }, names)).toBe(
      "Not scanned: other",
    );
    expect(checkUnlocksLine({ name: "a", outcome: "ok" }, names)).toBeUndefined();
    expect(checkUnlocksLine({ name: "a", outcome: "ok", unlocks: [] }, names)).toBeUndefined();
  });

  it("explains a failed test in plain words", () => {
    const onClose = vi.fn();
    render(
      <ConnectionTestDialog
        name="OpenAI prod"
        result={{
          ok: false,
          checks: [
            { name: "List assistants", outcome: "ok", unlocks: ["assistant"] },
            {
              name: "List vector stores",
              outcome: "permission_denied",
              message: "403 forbidden",
              unlocks: ["vector_store"],
            },
          ],
        }}
        signalNames={names}
        onClose={onClose}
      />,
    );
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("Test results for OpenAI prod")).toBeInTheDocument();
    expect(
      within(dialog).getByText(
        "Some checks did not pass. See what each check says, fix it, then test again.",
      ),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      "Agent Manager made one read-only call to each agent listing this connector reads.",
    );
    expect(within(dialog).getByText("A scan finds: Assistants")).toBeInTheDocument();
    expect(within(dialog).getByText("A scan misses: Vector stores")).toBeInTheDocument();
    expect(within(dialog).getByText("403 forbidden")).toBeInTheDocument();
    expect(dialog).not.toHaveTextContent(/Unlocks|calls the API/);
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalled();
  });

  it("follows the checks, not only whether the test passed", () => {
    // It speaks only for the listings tested.
    expect(testSummary({ ok: true, checks: [{ name: "a", outcome: "ok" }] })).toEqual({
      severity: "success",
      text: "The tested agent listings were readable.",
    });
    // A service not selected is not a failure, and is not claimed as readable.
    expect(
      testSummary({
        ok: true,
        checks: [
          { name: "a", outcome: "ok" },
          { name: "b", outcome: "skipped" },
        ],
      }),
    ).toEqual({
      severity: "success",
      text: "The tested agent listings were readable. Skipped listings were not tested.",
    });
    // A pass with every listing skipped (Foundry without an AI Services account) says so.
    for (const checks of [[], [{ name: "a", outcome: "skipped" as const }]]) {
      expect(testSummary({ ok: true, checks })).toEqual({
        severity: "info",
        text: "The connection works, but no agent listing was tested, so this does not show what a scan can read.",
      });
    }
    // A connector can pass with an optional listing it could not read.
    expect(
      testSummary({
        ok: true,
        checks: [
          { name: "a", outcome: "ok" },
          { name: "b", outcome: "permission_denied" },
        ],
      }),
    ).toEqual({
      severity: "warning",
      text: "The connection works, but some agent listings could not be read. A scan misses the agents in them.",
    });
    expect(testSummary({ ok: false, checks: [{ name: "a", outcome: "rate_limited" }] })).toEqual({
      severity: "warning",
      text: "Some checks did not pass. See what each check says, fix it, then test again.",
    });
  });

  it("is closed without a result", () => {
    render(
      <ConnectionTestDialog name="x" result={null} signalNames={names} onClose={vi.fn()} />,
    );
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("isSelfHostedGitHub", () => {
  it("is true only for a GitHub source saved with another server", () => {
    const gh = (api?: string) =>
      connection({ provider: "github", endpoints: api === undefined ? {} : { api } });
    expect(isSelfHostedGitHub(gh("https://ghes.example.com/api/v3"))).toBe(true);
    expect(isSelfHostedGitHub(gh("https://api.github.com"))).toBe(false);
    expect(isSelfHostedGitHub(gh(" https://API.github.com/ "))).toBe(false);
    expect(isSelfHostedGitHub(gh())).toBe(false);
    expect(isSelfHostedGitHub(gh(""))).toBe(false);
    expect(isSelfHostedGitHub(connection({ endpoints: { api: "https://proxy.example.com" } })))
      .toBe(false);
    expect(isSelfHostedGitHub(undefined)).toBe(false);
  });
});
