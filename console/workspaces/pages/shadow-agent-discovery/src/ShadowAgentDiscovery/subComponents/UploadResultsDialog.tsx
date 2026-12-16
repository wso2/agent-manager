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

import { useEffect, useRef, useState, type DragEvent } from "react";
import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { FileUp } from "@wso2/oxygen-ui-icons-react";
import {
  isRequestTooLargeError,
  useCancelShadowScan,
  useUploadShadowScanResults,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import {
  SHADOW_SCAN_RESULTS_FORMAT,
  type ShadowScanResponse,
  type ShadowScanResults,
  type ShadowScanResultsFile,
  type ShadowScanResultsUploadResponse,
} from "@agent-management-platform/types";
import { formatCount, partsUploadedLabel, SCAN_STATUS_LABELS } from "../shadowUi";
import { busyKind, BusyWaitStatus, BusyWaitStopped, useBusyRetry } from "./BusyRetry";

/** The largest results Agent Manager accepts (as the upload endpoint), as sent. */
export const MAX_RESULTS_BYTES = 8 * 1024 * 1024;

/**
 * The largest results file read. The file wraps the results and may be
 * pretty-printed, so it can be larger than the results it holds; those are
 * checked against MAX_RESULTS_BYTES once parsed.
 */
export const MAX_RESULTS_FILE_BYTES = 32 * 1024 * 1024;

/** The most parts a scan's results come in, so the most files chosen at once. */
export const MAX_RESULTS_PARTS = 8;

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const RESULTS_ID = /^[A-Za-z0-9_-]{1,64}$/;

const CHOOSE_FILE = "Choose the results-<scan ID>.json file the scan command saved.";

export type ParsedResultsFile =
  | { ok: true; file: ShadowScanResultsFile }
  | { ok: false; error: string };

const isObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" && v !== null && !Array.isArray(v);

const isInt = (v: unknown, min: number, max: number): v is number =>
  typeof v === "number" && Number.isInteger(v) && v >= min && v <= max;

/** Whether results carry valid part fields: part 1..parts, parts 1..8 and a results ID. */
function hasValidPart(r: Record<string, unknown>): boolean {
  return (
    isInt(r.parts, 1, MAX_RESULTS_PARTS) &&
    isInt(r.part, 1, r.parts) &&
    typeof r.resultsId === "string" &&
    RESULTS_ID.test(r.resultsId)
  );
}

/**
 * Reads a results file's text: it must be JSON in the scan command's results
 * format, with a scan ID and a results object. Version 1 holds all the results
 * and no part fields; version 2 holds one part, with valid part fields. The
 * results are not checked further here; the server validates them.
 */
export function parseResultsFile(text: string): ParsedResultsFile {
  let data: unknown;
  try {
    data = JSON.parse(text);
  } catch {
    return { ok: false, error: `This file is not valid JSON. ${CHOOSE_FILE}` };
  }
  if (!isObject(data) || data.format !== SHADOW_SCAN_RESULTS_FORMAT) {
    return { ok: false, error: `This is not a scan results file. ${CHOOSE_FILE}` };
  }
  if (data.version !== 1 && data.version !== 2) {
    return {
      ok: false,
      error: "This results file has a version Agent Manager cannot read. Update the scan " +
        "command and scan again.",
    };
  }
  const r = data.results;
  const partOk = isObject(r) &&
    (data.version === 2
      ? hasValidPart(r)
      : r.part === undefined && r.parts === undefined && r.resultsId === undefined);
  if (typeof data.scanId !== "string" || !UUID.test(data.scanId) || !partOk) {
    return { ok: false, error: `This results file is incomplete. ${CHOOSE_FILE}` };
  }
  if (new TextEncoder().encode(JSON.stringify(data.results)).length > MAX_RESULTS_BYTES) {
    return {
      ok: false,
      error: "The results in this file are larger than 8 MiB, the most Agent Manager accepts.",
    };
  }
  return { ok: true, file: data as unknown as ShadowScanResultsFile };
}

/** A readable message for a failed upload. */
export function uploadErrorMessage(e: unknown): string {
  if (isRequestTooLargeError(e)) {
    return "The results are larger than this Agent Manager accepts from the console.";
  }
  const status = (e as { status?: number } | null)?.status;
  const message = (e as { message?: string } | null)?.message ?? "";
  // Agent Manager's own message, when the answer carried one.
  const said = message && !message.startsWith("HTTP error") ? message : "";
  switch (status) {
    case 429:
      return said || "This organization uploaded the most scan results it can in an hour. " +
        "Try again later.";
    case 503:
      return busyKind(e) && said ? said : "The results could not be uploaded. Try again.";
    case 409:
      if (/discovered agents/i.test(said)) {
        return said; // The organization stores the most agents it can.
      }
      return /newer/i.test(message)
        ? "A newer scan of this connector has already uploaded its results, so these are out " +
            "of date. Run a new scan."
        : "This scan is no longer waiting for results.";
    case 413:
      return "The results are larger than Agent Manager accepts.";
    case 400:
      return message && !message.startsWith("HTTP error")
        ? `Agent Manager rejected the results: ${message}`
        : "Agent Manager rejected the results. Scan again and upload the new file.";
    case 404:
      return "The scan was not found. It may have been cleared.";
    default:
      return "The results could not be uploaded. Try again.";
  }
}

/** A summary count, or the length of the matching results list when the summary lacks it. */
function num(v: unknown, fallback: unknown[] | undefined): number | undefined {
  if (typeof v === "number" && Number.isFinite(v)) return v;
  return Array.isArray(fallback) ? fallback.length : undefined;
}

/** The agents a file holds: a part file's own; a whole file's as its summary says. */
function agentCount(f: ShadowScanResultsFile): number {
  if (f.version === 2) return f.results.agents?.length ?? 0;
  return num(f.summary?.agents, f.results.agents) ?? 0;
}

/** Why parsed results files cannot be uploaded together, if they cannot. */
export function filesSetError(files: ShadowScanResultsFile[]): string | null {
  if (files.length < 2) return null;
  if (files.some((f) => f.version !== 2)) {
    return "A results file without parts cannot be uploaded with other files. Choose the one " +
      "results file, or the part files of one run of the scan command.";
  }
  const { resultsId, parts } = files[0].results;
  if (files.some((f) => f.results.resultsId !== resultsId || f.results.parts !== parts)) {
    return "These part files are from different runs of the scan command. Choose the part " +
      "files of one run.";
  }
  const seen = new Set<number | undefined>();
  for (const f of files) {
    if (seen.has(f.results.part)) {
      return `Part ${f.results.part} is chosen twice. Choose each part once.`;
    }
    seen.add(f.results.part);
  }
  return null;
}

/** A chosen file: what it holds or why it cannot be read, and how its upload went. */
interface ChosenFile {
  name: string;
  file: ShadowScanResultsFile | null;
  error: string | null;
  uploaded?: boolean;
  uploadError?: string;
}

function readText(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(typeof reader.result === "string" ? reader.result : "");
    reader.onerror = () => reject(reader.error);
    reader.readAsText(file, "utf-8");
  });
}

async function readChosen(f: File): Promise<ChosenFile> {
  const chosen = { name: f.name, file: null };
  if (f.size > MAX_RESULTS_FILE_BYTES) {
    return { ...chosen, error: "This file is larger than 32 MiB, too large for a results file." };
  }
  let text: string;
  try {
    text = await readText(f);
  } catch {
    return { ...chosen, error: "The file could not be read. Try again." };
  }
  const parsed = parseResultsFile(text);
  return parsed.ok
    ? { ...chosen, file: parsed.file, error: null }
    : { ...chosen, error: parsed.error };
}

function PreviewRow({ label, value }: { label: string; value: string }) {
  return (
    <Stack direction="row" spacing={2}>
      <Typography variant="body2" color="text.secondary" sx={{ width: 160, flexShrink: 0 }}>
        {label}
      </Typography>
      <Typography variant="body2" sx={{ minWidth: 0, wordBreak: "break-word" }}>
        {value}
      </Typography>
    </Stack>
  );
}

/**
 * Uploads the results file a scan command saved, or its part files, to the
 * scan it was opened for: each file must be that scan's, and the scan must be
 * waiting for results. The files are read in the browser and only their
 * results are sent, one file at a time in part order. A file that fails can be
 * sent again alone; the dialog closes once the scan has all its results.
 */
export function UploadResultsDialog({
  orgName,
  open,
  scan,
  onClose,
}: {
  orgName: string | undefined;
  open: boolean;
  /** The scan the dialog was opened for, as last read. */
  scan: ShadowScanResponse | null;
  onClose: () => void;
}) {
  const upload = useUploadShadowScanResults(orgName);
  const retry = useBusyRetry();
  const inputRef = useRef<HTMLInputElement>(null);
  // The newest files read win when files are picked one after another.
  const readSeq = useRef(0);
  const [chosen, setChosen] = useState<ChosenFile[]>([]);
  const [pickError, setPickError] = useState<string | null>(null);
  // The scan's answer to the last part sent: how many parts it has.
  const [answer, setAnswer] = useState<ShadowScanResultsUploadResponse | null>(null);
  const [sending, setSending] = useState(false);
  const [dragging, setDragging] = useState(false);

  const { reset } = upload;
  const clear = () => {
    readSeq.current += 1;
    setChosen([]);
    setPickError(null);
    setAnswer(null);
    setSending(false);
    setDragging(false);
  };
  // Every opening starts empty; reset() drops the last upload from the cache.
  useEffect(() => {
    if (!open) return;
    reset();
    readSeq.current += 1;
    setChosen([]);
    setPickError(null);
    setAnswer(null);
    setSending(false);
    setDragging(false);
  }, [open, reset]);

  const busy = sending || upload.isPending;
  const fileError = (c: ChosenFile): string | null =>
    c.error ??
    (c.file && scan && c.file.scanId.toLowerCase() !== scan.id.toLowerCase()
      ? `This file is for another scan. Choose results-${scan.id}.json.`
      : null);
  const files = chosen.flatMap((c) => (c.file ? [c.file] : []));
  const allRead = chosen.length > 0 && chosen.every((c) => !fileError(c));
  const groupError = allRead ? filesSetError(files) : null;
  let scanError: string | null = null;
  if (files.length > 0 && scan && scan.status !== "pending") {
    scanError =
      "This scan is no longer waiting for results. Its status is " +
      `${SCAN_STATUS_LABELS[scan.status] ?? scan.status}.`;
  }
  const ready = allRead && !groupError && !scanError && !!scan;
  // The files not uploaded yet, by their place in the list, in part order.
  const toSend = chosen
    .map((c, i) => ({ c, i }))
    .filter(({ c }) => !c.uploaded)
    .sort((a, b) => (a.c.file?.results.part ?? 0) - (b.c.file?.results.part ?? 0));
  // How many parts the scan has so far: the last answer, or the scan as last read.
  const partsLine = partsUploadedLabel(answer ?? scan ?? { status: "failed" });

  const read = async (list: FileList | null | undefined) => {
    const picked = Array.from(list ?? []);
    if (picked.length === 0) return;
    const seq = ++readSeq.current;
    setChosen([]);
    setPickError(null);
    if (picked.length > MAX_RESULTS_PARTS) {
      setPickError(
        `Choose at most ${MAX_RESULTS_PARTS} files: the results file, or its part files.`,
      );
      return;
    }
    const results = await Promise.all(picked.map(readChosen));
    if (seq === readSeq.current) setChosen(results);
  };

  const finish = () => {
    clear();
    reset();
    onClose();
  };
  // Closing is held while the upload runs; it stops a wait for a busy Agent Manager.
  const close = () => {
    if (busy && !retry.waiting) return;
    retry.stop();
    finish();
  };

  // While Agent Manager is busy, the same part is sent again after a wait.
  // All the parts of one upload share one time limit, from since.
  const send = (scanId: string, results: ShadowScanResults, since: { at: number }) =>
    retry.run(() => {
      return new Promise<ShadowScanResultsUploadResponse | undefined>((resolve, reject) =>
        upload.mutate({ scanId, results }, { onSuccess: resolve, onError: reject }),
      ).catch((e: unknown) => {
        if (busyKind(e) && !since.at) since.at = Date.now();
        throw e;
      });
    }, since.at || undefined);
  const mark = (i: number, change: Partial<ChosenFile>) =>
    setChosen((list) => list.map((c, j) => (j === i ? { ...c, ...change } : c)));

  const submit = async () => {
    if (!ready || !scan || busy) return;
    const seq = readSeq.current;
    setSending(true);
    const since = { at: 0 };
    for (const { c, i } of toSend) {
      if (!c.file) continue;
      try {
        const r = await send(scan.id, c.file.results, since);
        if (seq !== readSeq.current) return;
        mark(i, { uploaded: true, uploadError: undefined });
        if (r) setAnswer(r);
        // The scan has all its results (or no longer waits): done.
        if (r?.status !== "pending") {
          finish();
          return;
        }
      } catch (e) {
        if (seq !== readSeq.current) return;
        // Stopped waiting: this part and the rest can be uploaded later.
        if (e instanceof BusyWaitStopped) break;
        mark(i, { uploadError: uploadErrorMessage(e) });
        // Still busy after the time limit: the rest are not sent either.
        if (busyKind(e)) break;
      }
    }
    setSending(false);
  };

  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setDragging(false);
    if (!busy) void read(e.dataTransfer.files);
  };

  const first = files[0];
  const summary = first?.summary;
  const scanned = num(summary?.repositoriesScanned, first?.results.scannedRepositories);
  const failed = num(summary?.repositoriesFailed, first?.results.failedRepositories);
  const agents = files.reduce((n, f) => n + agentCount(f), 0);
  const started = scan ? formatRelativeTime(scan.startedAt ?? scan.createdAt) : "";
  let dropLabel = "Drop the results file or its part files here, or click to choose them";
  if (chosen.length === 1) dropLabel = chosen[0].name;
  else if (chosen.length > 1) dropLabel = `${chosen.length} files chosen`;

  return (
    <Dialog open={open} onClose={close} maxWidth="sm" fullWidth>
      <DialogTitle>Upload results</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          <Typography variant="body2" color="text.secondary">
            Upload the results-&lt;scan ID&gt;.json file the scan command saved in the folder you
            ran it from. If it saved the results in parts, choose all the part files. Only the
            agents it confirmed are sent.
          </Typography>
          <Box
            role="button"
            tabIndex={0}
            aria-label="Choose results files"
            onClick={() => !busy && inputRef.current?.click()}
            onKeyDown={(e) => {
              if (e.key !== "Enter" && e.key !== " ") return;
              e.preventDefault();
              if (!busy) inputRef.current?.click();
            }}
            onDragOver={(e) => {
              e.preventDefault();
              setDragging(true);
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={onDrop}
            sx={{
              border: 1,
              borderStyle: "dashed",
              borderColor: dragging ? "primary.main" : "divider",
              borderRadius: 1,
              bgcolor: dragging ? "action.hover" : "transparent",
              p: 3,
              textAlign: "center",
              cursor: "pointer",
            }}
          >
            <Stack spacing={1} alignItems="center">
              <FileUp size={24} />
              <Typography variant="body2">{dropLabel}</Typography>
              <Typography variant="caption" color="text.secondary">
                .json files with up to 8 MiB of results each, up to {MAX_RESULTS_PARTS} part files
              </Typography>
            </Stack>
          </Box>
          <input
            ref={inputRef}
            type="file"
            accept=".json,application/json"
            multiple
            hidden
            data-testid="results-file-input"
            onChange={(e) => {
              void read(e.target.files);
              e.target.value = "";
            }}
          />
          {pickError && <Alert severity="error">{pickError}</Alert>}
          {chosen.length > 0 && (
            <Stack component="ul" aria-label="Chosen files" spacing={1} sx={{ m: 0, p: 0 }}>
              {chosen.map((c, i) => {
                const error = fileError(c) ?? c.uploadError;
                const n = c.file ? agentCount(c.file) : 0;
                const details = c.file
                  ? [
                      c.file.version === 2
                        ? `Part ${c.file.results.part} of ${c.file.results.parts}`
                        : "",
                      `${formatCount(n)} ${n === 1 ? "agent" : "agents"}`,
                    ].filter(Boolean)
                  : [];
                return (
                  <Box component="li" key={i} sx={{ listStyle: "none" }}>
                    <Typography variant="body2" sx={{ wordBreak: "break-word" }}>
                      {c.name}
                    </Typography>
                    {details.length > 0 && (
                      <Typography variant="caption" color="text.secondary">
                        {details.join(" · ")}
                      </Typography>
                    )}
                    {c.uploaded && (
                      <Typography variant="body2" color="success.main">
                        Uploaded
                      </Typography>
                    )}
                    {error && (
                      <Typography variant="body2" color="error">
                        {error}
                      </Typography>
                    )}
                  </Box>
                );
              })}
            </Stack>
          )}
          {groupError && <Alert severity="error">{groupError}</Alert>}
          {scanError && <Alert severity="error">{scanError}</Alert>}
          {ready && (
            <Stack spacing={1} sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 2 }}>
              <PreviewRow label="Organization" value={summary?.organization || "Not given"} />
              <PreviewRow label="Scan started" value={started} />
              <PreviewRow
                label="Repositories"
                value={`${formatCount(scanned)} scanned, ${formatCount(failed)} failed`}
              />
              <PreviewRow label="Agents" value={formatCount(agents)} />
            </Stack>
          )}
          {partsLine && (
            <Alert severity="info">{partsLine}. Upload the remaining part files.</Alert>
          )}
          {retry.waiting && <BusyWaitStatus waiting={retry.waiting} onStop={retry.stop} />}
        </Stack>
      </DialogContent>
      <DialogActions sx={{ justifyContent: "flex-start", px: 3, pb: 2 }}>
        <Button
          variant="contained"
          onClick={() => void submit()}
          disabled={!ready || toSend.length === 0 || busy}
        >
          Upload
        </Button>
        <Button variant="outlined" onClick={close} disabled={busy && !retry.waiting}>
          Cancel
        </Button>
      </DialogActions>
    </Dialog>
  );
}

/**
 * Cancel scan: asks to confirm, then cancels a scan that is waiting for
 * results, queued or running. Returns the function that asks.
 */
export function useConfirmCancelScan(orgName: string | undefined) {
  const cancel = useCancelShadowScan(orgName);
  const { addConfirmation } = useConfirmationDialog();
  return (scan: ShadowScanResponse, onDone?: () => void) => {
    const waiting = scan.status === "pending";
    addConfirmation({
      title: "Cancel this scan?",
      description: waiting
        ? "The scan stops waiting for results and shows as Failed. Its results file can no " +
          "longer be uploaded. To scan again, generate a new command."
        : "Agents already found stay. Connectors not finished yet are not scanned.",
      confirmButtonText: "Cancel scan",
      cancelButtonText: waiting ? "Keep waiting" : "Keep scanning",
      confirmButtonColor: "error",
      onConfirm: () => cancel.mutate(scan.id, { onSuccess: () => onDone?.() }),
    });
  };
}

export default UploadResultsDialog;
