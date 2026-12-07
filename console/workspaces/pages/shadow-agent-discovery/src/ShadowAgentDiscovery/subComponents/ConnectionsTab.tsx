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

import { useEffect, useMemo, useState } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  IconButton,
  ListingTable,
  SearchBar,
  Stack,
  Tab,
  TablePagination,
  Tabs,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  FileText,
  FileUp,
  FolderGit2,
  Pencil,
  PlugZap,
  Plus,
  Radar,
  Search,
  SquareTerminal,
  Trash2,
  TriangleAlert,
  X,
} from "@wso2/oxygen-ui-icons-react";
import {
  isShadowScanActive,
  useDeleteShadowConnection,
  useShadowConnections,
  useShadowProviders,
  useShadowSummary,
  useStartShadowScan,
  useTestShadowConnection,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { returnToState } from "@agent-management-platform/views";
import type {
  ShadowConnectionResponse,
  ShadowConnectionTest,
  ShadowScanResponse,
} from "@agent-management-platform/types";
import {
  FILE_UPLOAD_SOURCES,
  latestCloudScan,
  OutcomeChip,
  providerLabel,
  SOURCE_HOSTS,
  sourceScopeLabel,
  unlockLabels,
} from "../shadowUi";
import { scopedKeyCount } from "../capabilities";
import { ProviderLogo } from "../providerLogos";
import { GenerateCommandDialog } from "./GenerateCommandDialog";
import { InventoryUploadDialog } from "./InventoryUploadDialog";
import { RunScanButton } from "./RunScanButton";
import { scanFindingsPath } from "./ScansTab";
import { isCancelledScan, progressLine } from "./ScanProgress";
import { useConfirmCancelScan } from "./UploadResultsDialog";

/** The rows per page of each table. The connectors are all loaded, so paging is in the browser. */
const ROWS_PER_PAGE_OPTIONS = [10, 25, 50];

/**
 * One table's page of a list, and its pager (shown only when the list is longer
 * than the smallest page). The page stays in range when the list shrinks.
 */
function useClientPaging<T>(list: T[]) {
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);
  const safePage = Math.min(page, Math.max(0, Math.ceil(list.length / rowsPerPage) - 1));
  // Kept, so the list growing back does not jump to the old page.
  if (page !== safePage) setPage(safePage);
  const rows = list.slice(safePage * rowsPerPage, (safePage + 1) * rowsPerPage);
  const pagination =
    list.length > ROWS_PER_PAGE_OPTIONS[0] ? (
      <TablePagination
        rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
        component="div"
        count={list.length}
        rowsPerPage={rowsPerPage}
        page={safePage}
        onPageChange={(_, newPage) => setPage(newPage)}
        onRowsPerPageChange={(e) => {
          setRowsPerPage(parseInt(e.target.value, 10));
          setPage(0);
        }}
      />
    ) : null;
  return { rows, pagination, reset: () => setPage(0) };
}

/** The number of keys an OpenAI or Anthropic platform lists agents with. */
export function ScopedKeysChip({
  provider,
  secretHints,
}: {
  provider: string;
  secretHints: Record<string, string> | undefined;
}) {
  const n = scopedKeyCount(provider, secretHints);
  if (n === undefined) return null;
  const unit = provider === "anthropic" ? "workspace" : "project";
  return (
    <Tooltip title={`Agents are listed in each ${unit} that has a key.`}>
      <Chip size="small" variant="outlined" label={`${n} ${unit} ${n === 1 ? "key" : "keys"}`} />
    </Tooltip>
  );
}

/** The kinds of source, one sub-tab each, in the order the sub-tabs show them. */
type SourceType = "ai" | "code" | "inventory";
const SOURCE_TYPES: SourceType[] = ["ai", "code", "inventory"];

/** Each sub-tab's label, and what it holds in the empty and no-match messages. */
const SOURCE_TYPE_TEXT: Record<
  SourceType,
  { label: string; noun: string; emptyDescription: string; illustration: React.ReactNode }
> = {
  ai: {
    label: "AI platforms",
    noun: "AI platforms",
    emptyDescription:
      "Connect OpenAI, Anthropic, Amazon Bedrock, Google Agent Platform or Microsoft Foundry with a read-only credential, and a scan reads their agent listings.",
    illustration: <PlugZap size={48} />,
  },
  code: {
    label: "Source code",
    noun: "source code repositories",
    emptyDescription:
      "Add a GitHub organization, and a command you run on your machine scans its repositories. No token is stored in Agent Manager.",
    illustration: <FolderGit2 size={48} />,
  },
  inventory: {
    label: "Inventory",
    noun: "inventory files",
    emptyDescription:
      "Add a Bring your own inventory source, then upload a file that lists your agents in the Agent Manager format (JSON, CSV or Excel).",
    illustration: <FileText size={48} />,
  },
};

/** The connectors of each sub-tab: AI platforms, source code repositories and inventories. */
function groupByType(
  list: ShadowConnectionResponse[],
): Record<SourceType, ShadowConnectionResponse[]> {
  return {
    ai: list.filter(
      (c) => !SOURCE_HOSTS.includes(c.provider) && !FILE_UPLOAD_SOURCES.includes(c.provider),
    ),
    code: list.filter((c) => SOURCE_HOSTS.includes(c.provider)),
    inventory: list.filter((c) => FILE_UPLOAD_SOURCES.includes(c.provider)),
  };
}

/** What a sub-tab of the Sources tab holds, with what scans that kind of source. */
function SectionHeading({
  description,
  action,
}: {
  description: string;
  action?: React.ReactNode;
}) {
  return (
    <Stack direction="row" spacing={2} alignItems="flex-end">
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Typography variant="body2" color="text.secondary">
          {description}
        </Typography>
      </Box>
      {action && <Box sx={{ flexShrink: 0 }}>{action}</Box>}
    </Stack>
  );
}

/** The connectors a scan covers: their names when there are few, else how many. */
function scanTargets(ids: string[], connections: ShadowConnectionResponse[]): string {
  const names = ids
    .map((id) => connections.find((c) => c.id === id)?.name)
    .filter((n): n is string => !!n);
  const n = ids.length;
  if (names.length === n && n > 0 && n <= 2) return names.join(" and ");
  return `${n} ${n === 1 ? "connector" : "connectors"}`;
}

/**
 * Above the tables while a scan runs, so a disabled Scan button is explained: what is
 * being scanned, since when, how far it got, and a way to the scan or to cancel it.
 * Once a scan seen running here finishes, it says how it went until dismissed.
 */
function ScanProgressNotice({
  scan,
  running,
  connections,
  onView,
  onCancel,
  onDismiss,
}: {
  scan: ShadowScanResponse;
  running: boolean;
  connections: ShadowConnectionResponse[];
  onView: () => void;
  /** Set when the user may cancel the scan. */
  onCancel?: () => void;
  onDismiss: () => void;
}) {
  const view = (
    <Button color="inherit" size="small" onClick={onView}>
      View scan
    </Button>
  );
  const targets = scanTargets(scan.connectionIds, connections);
  if (running) {
    return (
      <Alert
        severity="info"
        icon={<CircularProgress size={18} color="inherit" />}
        action={
          <Stack direction="row" spacing={0.5} alignItems="center">
            {view}
            {onCancel && (
              <Button color="error" size="small" onClick={onCancel}>
                Cancel scan
              </Button>
            )}
          </Stack>
        }
      >
        Scanning {targets}, started{" "}
        {formatRelativeTime(scan.startedAt ?? scan.createdAt).replace(/^Just now$/, "just now")}.
        {/* Inline, so it shares the line when it fits and wraps only when it doesn't. */}{" "}
        {progressLine(scan, connections)}
      </Alert>
    );
  }
  const found = `${scan.findingsCount} ${scan.findingsCount === 1 ? "agent" : "agents"} found`;
  const outcome = isCancelledScan(scan)
    ? {
        severity: "info" as const,
        text:
          scan.findingsCount > 0
            ? `Scan of ${targets} cancelled: ${found} before it stopped.`
            : `Scan of ${targets} cancelled.`,
      }
    : scan.status === "succeeded"
      ? { severity: "success" as const, text: `Scan of ${targets} finished: ${found}.` }
      : scan.status === "partial"
        ? {
            severity: "warning" as const,
            text: `Scan of ${targets} finished, but some calls failed: ${found}.`,
          }
        : { severity: "error" as const, text: `Scan of ${targets} failed.` };
  return (
    <Alert
      severity={outcome.severity}
      action={
        <Stack direction="row" spacing={0.5} alignItems="center">
          {view}
          <IconButton size="small" color="inherit" aria-label="Dismiss" onClick={onDismiss}>
            <X size={16} />
          </IconButton>
        </Stack>
      }
    >
      {outcome.text}
    </Alert>
  );
}

interface ConnectionsTabProps {
  orgName: string | undefined;
  canManage: boolean;
  onAdd: () => void;
  onEdit: (c: ShadowConnectionResponse) => void;
}

/**
 * The sources, one kind per sub-tab (kept in the URL as `type`): the AI platforms
 * Agent Manager scans (how their last test went, and a Scan action to scan one on
 * its own), the source code repositories a scan command scans on the customer's
 * machine, and the Bring your own inventory sources whose agents come from uploaded
 * files. Each sub-tab's label counts the sources the search matches.
 */
export function ConnectionsTab({ orgName, canManage, onAdd, onEdit }: ConnectionsTabProps) {
  const [search, setSearch] = useState("");
  const [commandFor, setCommandFor] = useState<ShadowConnectionResponse | null>(null);
  const [uploadFor, setUploadFor] = useState<ShadowConnectionResponse | null>(null);
  const [testResult, setTestResult] = useState<{
    name: string;
    result: ShadowConnectionTest;
  } | null>(null);
  const { data, isLoading, error } = useShadowConnections(orgName);
  const remove = useDeleteShadowConnection(orgName);
  const test = useTestShadowConnection(orgName);
  const scan = useStartShadowScan(orgName);
  const summary = useShadowSummary(orgName);
  const latestScan = latestCloudScan(summary.data);
  const scanActive = isShadowScanActive(latestScan?.status);
  // A scan started or seen running on this tab: the notice follows it until it ends,
  // then says how it went. Until the summary catches up, it is the scan just started.
  const [watchedScan, setWatchedScan] = useState<ShadowScanResponse | null>(null);
  useEffect(() => {
    if (scanActive && latestScan) setWatchedScan((w) => (w?.id === latestScan.id ? w : latestScan));
  }, [scanActive, latestScan]);
  const showScan = scanActive
    ? latestScan
    : watchedScan && latestScan?.id === watchedScan.id
      ? latestScan
      : (watchedScan ?? undefined);
  const scanRunning = !!showScan && isShadowScanActive(showScan.status);
  // The connectors of a scan this tab is starting, until the request returns.
  const [starting, setStarting] = useState<string[] | null>(null);
  // Only the connectors still waiting or being scanned: a finished one loses its chip.
  const unfinished = scanRunning
    ? showScan.connectionIds.filter((id) => {
        const o = showScan.results.find((r) => r.connectionId === id)?.outcome;
        return !o || o === "queued" || o === "running";
      })
    : [];
  const scanning = new Set([...unfinished, ...(starting ?? [])]);
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const providers = useShadowProviders(orgName);
  const signalNames = useMemo(
    () => new Map((providers.data?.signals ?? []).map((d) => [d.code, d.name])),
    [providers.data],
  );
  const { addConfirmation } = useConfirmationDialog();
  const confirmCancel = useConfirmCancelScan(orgName);
  const connections = useMemo(() => data?.connections ?? [], [data]);
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return connections;
    return connections.filter(
      (c) =>
        c.name.toLowerCase().includes(q) || providerLabel(c.provider).toLowerCase().includes(q),
    );
  }, [connections, search]);

  const all = useMemo(() => groupByType(connections), [connections]);
  const shown = useMemo(() => groupByType(filtered), [filtered]);
  // A missing or unknown type opens the first sub-tab that has sources. It is chosen once,
  // when the list first loads, so deleting a source never moves the view to another sub-tab.
  const firstWithSources = SOURCE_TYPES.find((t) => all[t].length > 0) ?? "ai";
  const [defaultType, setDefaultType] = useState<SourceType | null>(null);
  useEffect(() => {
    if (data && defaultType === null) setDefaultType(firstWithSources);
  }, [data, defaultType, firstWithSources]);
  const requestedType = searchParams.get("type") as SourceType | null;
  const type: SourceType =
    requestedType && SOURCE_TYPES.includes(requestedType)
      ? requestedType
      : (defaultType ?? firstWithSources);
  const setType = (t: SourceType) =>
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("type", t);
        return next;
      },
      { replace: true },
    );
  // An empty sub-tab offers Add source in its empty state, so the toolbar hides
  // its own: one create button on screen. When the search matches nothing at all, the
  // sub-tabs and that empty state are not shown, so the toolbar keeps its button.
  const typeEmpty = !isLoading && filtered.length > 0 && all[type].length === 0;

  const addButton = canManage ? (
    <Button variant="outlined" startIcon={<Plus size={16} />} onClick={onAdd}>
      Add source
    </Button>
  ) : undefined;

  const { ai: aiPlatforms, code: sourceHosts, inventory: inventories } = shown;
  const aiPage = useClientPaging(aiPlatforms);
  const hostPage = useClientPaging(sourceHosts);
  const inventoryPage = useClientPaging(inventories);
  // A new search starts each table on its first page.
  const changeSearch = (v: string) => {
    setSearch(v);
    aiPage.reset();
    hostPage.reset();
    inventoryPage.reset();
  };
  // Run scan sits with the connectors a scan calls: the AI platforms only.
  const runScan = canManage ? <RunScanButton orgName={orgName} /> : undefined;

  const handleDelete = (c: ShadowConnectionResponse) =>
    addConfirmation({
      title: `Delete ${c.name}?`,
      description: SOURCE_HOSTS.includes(c.provider)
        ? "Every agent found in these repositories is deleted from Agent Manager. The repositories are not changed."
        : FILE_UPLOAD_SOURCES.includes(c.provider)
          ? "Every agent from its uploaded files is deleted from Agent Manager."
          : "The stored credential and every agent this connector found are deleted from Agent Manager. The platform account is not changed.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      onConfirm: () => remove.mutate(c.id),
    });

  const handleTest = (c: ShadowConnectionResponse) =>
    test.mutate(c.id, { onSuccess: (result) => setTestResult({ name: c.name, result }) });

  // The table of AI platforms: Scan, Test connector, Edit and Delete on each row.
  const cloudTable = (list: ShadowConnectionResponse[]) => (
      <ListingTable>
        <ListingTable.Head>
          <ListingTable.Row>
            <ListingTable.Cell>Name</ListingTable.Cell>
            <ListingTable.Cell>Source</ListingTable.Cell>
            <ListingTable.Cell>Last test</ListingTable.Cell>
            <ListingTable.Cell>Created</ListingTable.Cell>
            <ListingTable.Cell align="right" />
          </ListingTable.Row>
        </ListingTable.Head>
        <ListingTable.Body>
          {list.map((c) => (
            <ListingTable.Row key={c.id}>
              <ListingTable.Cell>
                <Stack direction="row" spacing={1} alignItems="center">
                  <Typography variant="body2" fontWeight={500}>
                    {c.name}
                  </Typography>
                  {scanning.has(c.id) && (
                    <Chip
                      size="small"
                      variant="outlined"
                      color="info"
                      icon={<CircularProgress size={12} color="inherit" />}
                      label="Scanning"
                    />
                  )}
                  {c.endpointWarnings.length > 0 && (
                    <Tooltip title={c.endpointWarnings.join(". ")}>
                      <Box
                        component="span"
                        aria-label="Custom endpoint"
                        sx={{ display: "inline-flex", color: "warning.main" }}
                      >
                        <TriangleAlert size={16} />
                      </Box>
                    </Tooltip>
                  )}
                </Stack>
              </ListingTable.Cell>
              <ListingTable.Cell>
                <Stack
                  direction="row"
                  spacing={1}
                  alignItems="center"
                  flexWrap="wrap"
                  useFlexGap
                >
                  <ProviderLogo provider={c.provider} size={18} />
                  <Typography variant="body2">{providerLabel(c.provider)}</Typography>
                  <ScopedKeysChip provider={c.provider} secretHints={c.secretHints} />
                </Stack>
              </ListingTable.Cell>
              <ListingTable.Cell>
                {c.lastTest ? (
                  <Stack direction="row" spacing={1} alignItems="center">
                    <OutcomeChip outcome={c.lastTest.ok ? "ok" : "failed"} />
                    <Typography variant="caption" color="text.secondary">
                      {c.lastTestedAt ? formatRelativeTime(c.lastTestedAt) : ""}
                    </Typography>
                  </Stack>
                ) : (
                  <Typography variant="body2" color="text.secondary">
                    Not tested
                  </Typography>
                )}
              </ListingTable.Cell>
              <ListingTable.Cell>
                <Typography variant="body2" color="text.secondary">
                  {formatRelativeTime(c.createdAt)}
                </Typography>
              </ListingTable.Cell>
              <ListingTable.Cell align="right">
                {canManage && (
                  <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                    <Tooltip
                      title={
                        scanning.has(c.id)
                          ? "Scanning this connector"
                          : scanRunning
                            ? "Another scan is running. Wait for it to finish."
                            : "Scan this connector"
                      }
                    >
                      <span>
                        <IconButton
                          size="small"
                          aria-label={`Scan ${c.name}`}
                          disabled={scanRunning || scan.isPending}
                          onClick={() => {
                            setStarting([c.id]);
                            scan.mutate(
                              { connectionIds: [c.id] },
                              {
                                onSuccess: (started) => setWatchedScan(started),
                                onSettled: () => setStarting(null),
                              },
                            );
                          }}
                        >
                          <Radar size={18} />
                        </IconButton>
                      </span>
                    </Tooltip>
                    <Tooltip title="Test connector">
                      <span>
                        <IconButton
                          size="small"
                          aria-label={`Test ${c.name}`}
                          disabled={test.isPending}
                          onClick={() => handleTest(c)}
                        >
                          <PlugZap size={18} />
                        </IconButton>
                      </span>
                    </Tooltip>
                    <Tooltip title="Edit">
                      <IconButton
                        size="small"
                        aria-label={`Edit ${c.name}`}
                        onClick={() => onEdit(c)}
                      >
                        <Pencil size={18} />
                      </IconButton>
                    </Tooltip>
                    <Tooltip title="Delete">
                      <IconButton
                        size="small"
                        aria-label={`Delete ${c.name}`}
                        onClick={() => handleDelete(c)}
                      >
                        <Trash2 size={18} />
                      </IconButton>
                    </Tooltip>
                  </Stack>
                )}
              </ListingTable.Cell>
            </ListingTable.Row>
          ))}
        </ListingTable.Body>
      </ListingTable>
  );

  const toolbar = (
    <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} alignItems={{ sm: "center" }}>
      <Box sx={{ width: { xs: "100%", sm: 400 } }}>
        <SearchBar
          placeholder="Search connectors"
          size="small"
          fullWidth
          value={search}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) => changeSearch(e.target.value)}
        />
      </Box>
      <Box sx={{ flex: 1 }} />
      {!typeEmpty && addButton}
    </Stack>
  );

  const typeText = SOURCE_TYPE_TEXT[type];

  return (
    <>
      <ResourceListShell
        resourceName="shadow-agent-platforms"
        disablePaper
        searchValue={search}
        onSearchChange={changeSearch}
        toolbar={toolbar}
        error={
          error
            ? new Error("Couldn't load the connectors. Reload the page to try again.")
            : undefined
        }
        isLoading={isLoading}
        isEmpty={isListEmpty({ isLoading, count: connections.length, isFiltered: !!search })}
        isSearchEmpty={!isLoading && connections.length > 0 && filtered.length === 0}
        emptyState={{
          illustration: <PlugZap size={64} />,
          title: "No sources added",
          description:
            "Connect an AI platform (OpenAI, Anthropic, Amazon Bedrock, Google Agent Platform, Microsoft Foundry) with a read-only credential, a GitHub organization to scan its source code, or upload a file that lists your agents with Bring your own inventory.",
          action: addButton,
        }}
        searchEmptyState={{
          illustration: <PlugZap size={64} />,
          title: "No connectors match your search",
          description: "Try another name or source.",
        }}
      >
        <Stack spacing={2.5}>
          {starting && !scanRunning ? (
            <Alert severity="info" icon={<CircularProgress size={18} color="inherit" />}>
              Starting a scan of {scanTargets(starting, connections)}…
            </Alert>
          ) : (
            showScan && (
              <ScanProgressNotice
                scan={showScan}
                running={scanRunning}
                connections={connections}
                onView={() =>
                  navigate(scanFindingsPath(orgName ?? "", showScan.id), {
                    state: returnToState(location),
                  })
                }
                onCancel={canManage && scanRunning ? () => confirmCancel(showScan) : undefined}
                onDismiss={() => setWatchedScan(null)}
              />
            )
          )}
          <Box>
            <Tabs
              value={type}
              onChange={(_, v: SourceType) => setType(v)}
              variant="scrollable"
              allowScrollButtonsMobile
              aria-label="Source types"
            >
              {SOURCE_TYPES.map((t) => (
                <Tab
                  key={t}
                  value={t}
                  label={`${SOURCE_TYPE_TEXT[t].label} (${shown[t].length})`}
                />
              ))}
            </Tabs>
            <Divider />
          </Box>
          {all[type].length === 0 ? (
            <ListingTable.EmptyState
              minHeight={200}
              illustration={typeText.illustration}
              title={`No ${typeText.noun} added`}
              description={typeText.emptyDescription}
              action={addButton}
            />
          ) : (
            shown[type].length === 0 && (
              // The search matches sources of another kind: the sub-tab counts show where.
              <ListingTable.EmptyState
                minHeight={200}
                illustration={<Search size={48} />}
                title={`No ${typeText.noun} match your search`}
                description="Your search matches sources on the other tabs."
              />
            )
          )}
          {type === "ai" && aiPlatforms.length > 0 && (
            <Stack spacing={1.5}>
              <SectionHeading
                description="Agent Manager reads their agent listings with a read-only credential when you run a scan."
                action={runScan}
              />
              {cloudTable(aiPage.rows)}
              {aiPage.pagination}
            </Stack>
          )}
          {type === "code" && sourceHosts.length > 0 && (
            <Stack spacing={1.5}>
              <SectionHeading
                description="Scanned by a command you run on your machine. No token is stored in Agent Manager."
              />
              <ListingTable>
                <ListingTable.Head>
                  <ListingTable.Row>
                    <ListingTable.Cell>Name</ListingTable.Cell>
                    <ListingTable.Cell>Source</ListingTable.Cell>
                    <ListingTable.Cell>What it scans</ListingTable.Cell>
                    <ListingTable.Cell>Created</ListingTable.Cell>
                    <ListingTable.Cell align="right" />
                  </ListingTable.Row>
                </ListingTable.Head>
                <ListingTable.Body>
                  {hostPage.rows.map((c) => (
                    <ListingTable.Row key={c.id}>
                      <ListingTable.Cell>
                        <Typography variant="body2" fontWeight={500}>
                          {c.name}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Stack direction="row" spacing={1} alignItems="center">
                          <ProviderLogo provider={c.provider} size={18} />
                          <Typography variant="body2">{providerLabel(c.provider)}</Typography>
                        </Stack>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Typography variant="body2">
                          {sourceScopeLabel(c.provider, c.settings)}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Typography variant="body2" color="text.secondary">
                          {formatRelativeTime(c.createdAt)}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell align="right">
                        {canManage && (
                          <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                            <Tooltip title="Generate command">
                              <IconButton
                                size="small"
                                aria-label={`Generate command for ${c.name}`}
                                onClick={() => setCommandFor(c)}
                              >
                                <SquareTerminal size={18} />
                              </IconButton>
                            </Tooltip>
                            <Tooltip title="Edit">
                              <IconButton
                                size="small"
                                aria-label={`Edit ${c.name}`}
                                onClick={() => onEdit(c)}
                              >
                                <Pencil size={18} />
                              </IconButton>
                            </Tooltip>
                            <Tooltip title="Delete">
                              <IconButton
                                size="small"
                                aria-label={`Delete ${c.name}`}
                                onClick={() => handleDelete(c)}
                              >
                                <Trash2 size={18} />
                              </IconButton>
                            </Tooltip>
                          </Stack>
                        )}
                      </ListingTable.Cell>
                    </ListingTable.Row>
                  ))}
                </ListingTable.Body>
              </ListingTable>
              {hostPage.pagination}
            </Stack>
          )}
          {type === "inventory" && inventories.length > 0 && (
            <Stack spacing={1.5}>
              <SectionHeading
                description="Agents from the files you upload, in the Agent Manager format (JSON, CSV or Excel)."
              />
              <ListingTable>
                <ListingTable.Head>
                  <ListingTable.Row>
                    <ListingTable.Cell>Name</ListingTable.Cell>
                    <ListingTable.Cell>Source</ListingTable.Cell>
                    <ListingTable.Cell>Agents updated</ListingTable.Cell>
                    <ListingTable.Cell>Created</ListingTable.Cell>
                    <ListingTable.Cell align="right" />
                  </ListingTable.Row>
                </ListingTable.Head>
                <ListingTable.Body>
                  {inventoryPage.rows.map((c) => (
                    <ListingTable.Row key={c.id}>
                      <ListingTable.Cell>
                        <Typography variant="body2" fontWeight={500}>
                          {c.name}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Stack direction="row" spacing={1} alignItems="center">
                          <ProviderLogo provider={c.provider} size={18} />
                          <Typography variant="body2">{providerLabel(c.provider)}</Typography>
                        </Stack>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Typography variant="body2" color="text.secondary">
                          {c.lastUploadAt
                            ? formatRelativeTime(c.lastUploadAt)
                            : "No file uploaded yet"}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Typography variant="body2" color="text.secondary">
                          {formatRelativeTime(c.createdAt)}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell align="right">
                        {canManage && (
                          <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                            <Tooltip title="Upload file">
                              <IconButton
                                size="small"
                                aria-label={`Upload a file to ${c.name}`}
                                onClick={() => setUploadFor(c)}
                              >
                                <FileUp size={18} />
                              </IconButton>
                            </Tooltip>
                            <Tooltip title="Edit">
                              <IconButton
                                size="small"
                                aria-label={`Edit ${c.name}`}
                                onClick={() => onEdit(c)}
                              >
                                <Pencil size={18} />
                              </IconButton>
                            </Tooltip>
                            <Tooltip title="Delete">
                              <IconButton
                                size="small"
                                aria-label={`Delete ${c.name}`}
                                onClick={() => handleDelete(c)}
                              >
                                <Trash2 size={18} />
                              </IconButton>
                            </Tooltip>
                          </Stack>
                        )}
                      </ListingTable.Cell>
                    </ListingTable.Row>
                  ))}
                </ListingTable.Body>
              </ListingTable>
              {inventoryPage.pagination}
            </Stack>
          )}
        </Stack>
      </ResourceListShell>

      <InventoryUploadDialog
        orgName={orgName}
        target={uploadFor}
        spec={providers.data?.providers.find((p) => p.provider === uploadFor?.provider)}
        onClose={() => setUploadFor(null)}
      />

      <GenerateCommandDialog
        orgName={orgName}
        target={commandFor}
        spec={providers.data?.providers.find((p) => p.provider === commandFor?.provider)}
        onClose={() => setCommandFor(null)}
      />

      <Dialog open={!!testResult} onClose={() => setTestResult(null)} maxWidth="sm" fullWidth>
        <DialogTitle>Test of {testResult?.name}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5}>
            <Typography variant="body2" color="text.secondary">
              One read per agent listing. A failed check names the agents a scan will miss.
            </Typography>
            {testResult?.result.checks.map((ch) => (
              <Box
                key={ch.name}
                sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5 }}
              >
                <Stack
                  direction="row"
                  spacing={1}
                  alignItems="center"
                  justifyContent="space-between"
                >
                  <Typography variant="body2" fontWeight={500}>
                    {ch.name}
                  </Typography>
                  <OutcomeChip outcome={ch.outcome} />
                </Stack>
                {ch.message && (
                  <Typography variant="caption" color="text.secondary" component="p">
                    {ch.message}
                  </Typography>
                )}
                {ch.unlocks && ch.unlocks.length > 0 && (
                  <Typography variant="caption" color="text.secondary" component="p">
                    Lists: {unlockLabels(ch.unlocks, signalNames).join(", ")}
                  </Typography>
                )}
              </Box>
            ))}
          </Stack>
        </DialogContent>
        <DialogActions sx={{ justifyContent: "flex-start", px: 3, pb: 2 }}>
          <Button variant="outlined" onClick={() => setTestResult(null)}>
            Close
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}

export default ConnectionsTab;
