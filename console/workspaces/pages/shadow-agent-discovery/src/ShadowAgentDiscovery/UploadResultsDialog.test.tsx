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
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import type { ShadowScanResponse } from "@agent-management-platform/types";

const SCAN_ID = "0b6c2f3e-1a2b-4c5d-8e9f-0a1b2c3d4e5f";
const OTHER_ID = "9f8e7d6c-5b4a-4321-8fed-cba987654321";

const scan = (over: Partial<ShadowScanResponse> = {}): ShadowScanResponse => ({
  id: SCAN_ID,
  status: "pending",
  connectionIds: ["c1"],
  results: [],
  findingsCount: 0,
  requestedBy: "",
  createdAt: "2026-11-20T00:00:00Z",
  ...over,
});

const results = {
  complete: true,
  scannedRepositories: ["api", "web"],
  failedRepositories: [{ name: "old", reason: "archive too large" }],
  agents: [],
};

const resultsFile = (over: Record<string, unknown> = {}) =>
  JSON.stringify({
    format: "amp-shadow-scan-results",
    version: 1,
    scanId: SCAN_ID,
    createdAt: "2026-11-20T01:00:00Z",
    summary: { organization: "acme", repositoriesScanned: 12, repositoriesFailed: 1, agents: 7 },
    results,
    ...over,
  });

const hoisted = vi.hoisted(() => ({
  scans: [] as ShadowScanResponse[],
  upload: vi.fn(),
  resetUpload: vi.fn(),
  cancel: vi.fn(),
  clear: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useShadowScans: () => ({
    data: { scans: hoisted.scans, total: hoisted.scans.length, limit: 20, offset: 0 },
    isLoading: false,
    error: null,
  }),
  useShadowConnections: () => ({ data: { connections: [] }, isLoading: false, error: null }),
  useClearShadowScans: () => ({ mutate: hoisted.clear, isPending: false }),
  useDeleteShadowScan: () => ({ mutate: vi.fn(), isPending: false }),
  useCancelShadowScan: () => ({ mutate: hoisted.cancel, isPending: false }),
  useUploadShadowScanResults: () => ({
    mutate: hoisted.upload,
    reset: hoisted.resetUpload,
    isPending: false,
  }),
  isShadowScanActive: (s: string | undefined) => s === "queued" || s === "running",
  isRequestTooLargeError: (e: unknown) =>
    (e as { code?: string } | null)?.code === "REQUEST_TOO_LARGE",
}));

vi.mock("@agent-management-platform/shared-component", async () => {
  const React = await import("react");
  return {
    ResourceListShell: ({
      toolbar,
      children,
    }: {
      toolbar?: React.ReactNode;
      children: React.ReactNode;
    }) => React.createElement("div", null, toolbar, children),
    isListEmpty: () => false,
    formatRelativeTime: () => "2 days ago",
    useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
  };
});

import {
  MAX_RESULTS_BYTES,
  MAX_RESULTS_FILE_BYTES,
  parseResultsFile,
  uploadErrorMessage,
  UploadResultsDialog,
} from "./subComponents/UploadResultsDialog";
import { ScansTab } from "./subComponents/ScansTab";

/** Matches the element whose whole text is text, though it spans child elements. */
const statusText = (text: string) => (_: string, el: Element | null) =>
  el?.textContent === text;

type UploadOptions = { onSuccess: (r?: unknown) => void; onError: (e: unknown) => void };

const fileInput = () => screen.getByTestId("results-file-input") as HTMLInputElement;

async function pickFiles(files: { text: string; name?: string; size?: number }[]) {
  const list = files.map(({ text, name, size }) => {
    const f = new File([text], name ?? `results-${SCAN_ID}.json`, { type: "application/json" });
    if (size !== undefined) Object.defineProperty(f, "size", { value: size });
    return f;
  });
  await act(async () => {
    fireEvent.change(fileInput(), { target: { files: list } });
    // FileReader answers on a later task.
    await new Promise((r) => setTimeout(r, 20));
  });
}

const pick = (text: string, size?: number) => pickFiles([{ text, size }]);

/** Answers the last upload call: with the scan's answer, or with an error. */
async function answerUpload(r: { ok: unknown } | { error: unknown }) {
  const opts = hoisted.upload.mock.lastCall?.[1] as UploadOptions;
  await act(async () => {
    if ("ok" in r) opts.onSuccess(r.ok);
    else opts.onError(r.error);
  });
}

const partResults = (part: number, over: Record<string, unknown> = {}) => ({
  ...results,
  agents: [
    { externalId: `a${part}`, name: `agent ${part}`, repository: "api", attributes: {}, evidence: [] },
  ],
  part,
  parts: 3,
  resultsId: "run-1",
  ...over,
});

const partFile = (part: number, over: Record<string, unknown> = {}) =>
  resultsFile({ version: 2, results: partResults(part, over) });

const pending = (received: number) => ({
  scanId: SCAN_ID,
  status: "pending",
  findingsCount: received,
  partsReceived: received,
  partsTotal: 3,
});

function openDialog(props: { scan?: ShadowScanResponse; onClose?: () => void } = {}) {
  return render(
    <UploadResultsDialog
      orgName="acme"
      open
      scan={props.scan ?? scan()}
      onClose={props.onClose ?? vi.fn()}
    />,
  );
}

const uploadButton = () => screen.getByRole("button", { name: "Upload" });

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.scans = [scan()];
});

describe("parseResultsFile", () => {
  it("accepts a version 1 results file", () => {
    const r = parseResultsFile(resultsFile());
    expect(r.ok && r.file.scanId).toBe(SCAN_ID);
  });

  it("names what is wrong with other files", () => {
    expect(parseResultsFile("{nope")).toMatchObject({ ok: false, error: /not valid JSON/ });
    expect(parseResultsFile(JSON.stringify({ scanId: SCAN_ID }))).toMatchObject({
      ok: false,
      error: /not a scan results file/,
    });
    expect(parseResultsFile(resultsFile({ version: 3 }))).toMatchObject({
      ok: false,
      error: /version Agent Manager cannot read/,
    });
    expect(parseResultsFile(resultsFile({ scanId: "../x" }))).toMatchObject({
      ok: false,
      error: /incomplete/,
    });
    expect(parseResultsFile(resultsFile({ results: [] }))).toMatchObject({
      ok: false,
      error: /incomplete/,
    });
  });

  it("accepts a version 2 part file with valid part fields", () => {
    const r = parseResultsFile(partFile(2));
    expect(r.ok && r.file.results).toMatchObject({ part: 2, parts: 3, resultsId: "run-1" });
    expect(parseResultsFile(partFile(1, { parts: 1, resultsId: "A_b-9" })).ok).toBe(true);
  });

  it("refuses part fields that are missing or invalid, and a version 1 file with them", () => {
    const incomplete = { ok: false, error: /incomplete/ };
    for (const over of [
      { part: undefined },
      { parts: undefined },
      { resultsId: undefined },
      { part: 0 },
      { part: 4 },
      { part: 1.5 },
      { part: "1" },
      { parts: 9 },
      { resultsId: "" },
      { resultsId: "run 1" },
      { resultsId: "x".repeat(65) },
    ]) {
      expect(parseResultsFile(partFile(1, over))).toMatchObject(incomplete);
    }
    expect(parseResultsFile(resultsFile({ results: partResults(1) }))).toMatchObject(incomplete);
    expect(parseResultsFile(resultsFile({ results: { ...results, part: 1 } }))).toMatchObject(
      incomplete,
    );
  });

  it("measures the results, not the file, against 8 MiB", () => {
    // UTF-8 bytes: each "é" is two.
    const big = { ...results, padding: "é".repeat(MAX_RESULTS_BYTES / 2) };
    expect(parseResultsFile(resultsFile({ results: big }))).toMatchObject({
      ok: false,
      error: /results in this file are larger than 8 MiB/,
    });
    // Pretty-printing makes the file larger, not the results.
    expect(parseResultsFile(JSON.stringify(JSON.parse(resultsFile()), null, 8)).ok).toBe(true);
  });
});

describe("uploadErrorMessage", () => {
  const err = (status: number, message = "") => Object.assign(new Error(message), { status });

  it("explains the server's refusals", () => {
    expect(
      uploadErrorMessage(err(409, "a newer scan of this platform has already published results")),
    ).toMatch(/A newer scan of this connector has already uploaded its results/);
    expect(uploadErrorMessage(err(409, "the scan is not waiting for results"))).toBe(
      "This scan is no longer waiting for results.",
    );
    expect(uploadErrorMessage(err(413))).toBe("The results are larger than Agent Manager accepts.");
    expect(uploadErrorMessage(err(400, "invalid input: agents[0].name is empty"))).toBe(
      "Agent Manager rejected the results: invalid input: agents[0].name is empty",
    );
    expect(uploadErrorMessage(err(400, "HTTP error! status: 400"))).toMatch(
      /rejected the results\. Scan again/,
    );
    expect(uploadErrorMessage(err(500))).toBe("The results could not be uploaded. Try again.");
  });

  it("shows Agent Manager's own message when the organization stores the most agents", () => {
    const cap = "This organization stores 50,000 discovered agents, the most it can. Delete the agents " +
      "it no longer needs in Unmanaged agents, or delete a source and its agents in Sources, " +
      "then upload again.";
    expect(uploadErrorMessage(err(409, cap))).toBe(cap);
  });

  it("shows Agent Manager's own message for the hourly limit and a busy server", () => {
    const limit = "This organization uploaded 30 scan results in the last hour, the most it " +
      "can. Try again after 14:05 UTC.";
    expect(uploadErrorMessage(err(429, limit))).toBe(limit);
    expect(uploadErrorMessage(err(429, "HTTP error! status: 429"))).toMatch(
      /the most scan results it can in an hour/,
    );
    const busy = "Agent Manager is busy saving other uploads. Try again in a few seconds.";
    expect(uploadErrorMessage(err(503, busy))).toBe(busy);
    const orgBusy = "Another upload in this organization is being saved. Try again in a few " +
      "seconds.";
    expect(
      uploadErrorMessage(
        Object.assign(err(503, orgBusy), { body: { code: "SHADOW_UPLOAD_ORG_BUSY" } }),
      ),
    ).toBe(orgBusy);
    expect(uploadErrorMessage(err(503))).toBe("The results could not be uploaded. Try again.");
  });

  it("names the console's own size refusal", () => {
    const e = Object.assign(new Error("Request is too large (9 MB of 5 MB)."), {
      status: 413,
      code: "REQUEST_TOO_LARGE",
    });
    expect(uploadErrorMessage(e)).toBe(
      "The results are larger than this Agent Manager accepts from the console.",
    );
  });
});

describe("UploadResultsDialog", () => {
  it("previews the file of the scan it was opened for and uploads only its results", async () => {
    const onClose = vi.fn();
    openDialog({ scan: scan(), onClose });
    expect(uploadButton()).toBeDisabled();
    await pick(resultsFile());
    expect(screen.getByText("acme")).toBeInTheDocument();
    expect(screen.getByText("2 days ago")).toBeInTheDocument();
    expect(screen.getByText("12 scanned, 1 failed")).toBeInTheDocument();
    expect(screen.getByText("7")).toBeInTheDocument();
    fireEvent.click(uploadButton());
    expect(hoisted.upload).toHaveBeenCalledWith(
      { scanId: SCAN_ID, results },
      expect.anything(),
    );
    await answerUpload({ ok: { scanId: SCAN_ID, status: "succeeded", findingsCount: 7 } });
    expect(onClose).toHaveBeenCalledTimes(1);
    // The file's results do not stay in the mutation cache.
    expect(hoisted.resetUpload).toHaveBeenCalled();
  });

  it("refuses a file of another scan when opened for one", async () => {
    openDialog({ scan: scan() });
    await pick(resultsFile({ scanId: OTHER_ID }));
    expect(screen.getByText(/This file is for another scan/)).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();
  });

  it("says when the file is not JSON, or not a results file", async () => {
    openDialog({ scan: scan() });
    await pick("not json");
    expect(screen.getByText(/This file is not valid JSON/)).toBeInTheDocument();
    await pick(JSON.stringify({ format: "something-else" }));
    expect(screen.getByText(/This is not a scan results file/)).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();
  });

  it("refuses a file larger than 32 MiB without reading it", async () => {
    openDialog({ scan: scan() });
    await pick(resultsFile(), MAX_RESULTS_FILE_BYTES + 1);
    expect(screen.getByText(/larger than 32 MiB/)).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();
  });

  it("reads a file over 8 MiB when its results fit", async () => {
    openDialog({ scan: scan() });
    await pick(resultsFile(), MAX_RESULTS_BYTES + 1);
    expect(screen.queryByText(/larger than/)).not.toBeInTheDocument();
    expect(uploadButton()).toBeEnabled();
  });

  it("matches the file's scan ID whatever its case", async () => {
    openDialog();
    await pick(resultsFile({ scanId: SCAN_ID.toUpperCase() }));
    expect(screen.getByText("12 scanned, 1 failed")).toBeInTheDocument();
    fireEvent.click(uploadButton());
    expect(hoisted.upload).toHaveBeenCalledWith({ scanId: SCAN_ID, results }, expect.anything());
  });

  it("requires the scan to be waiting for results", async () => {
    openDialog({ scan: scan({ status: "failed" }) });
    await pick(resultsFile());
    expect(
      screen.getByText("This scan is no longer waiting for results. Its status is Failed."),
    ).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();
  });

  it("shows the server's refusal and stays open", async () => {
    const onClose = vi.fn();
    openDialog({ scan: scan(), onClose });
    await pick(resultsFile());
    fireEvent.click(uploadButton());
    await answerUpload({
      error: Object.assign(
        new Error("a newer scan of this platform has already published results"),
        { status: 409 },
      ),
    });
    expect(screen.getByText(/A newer scan of this connector/)).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe("UploadResultsDialog part files", () => {
  const parts = (...nums: number[]) =>
    nums.map((n) => ({ text: partFile(n), name: `results-${SCAN_ID}-part-${n}.json` }));
  const sentParts = () =>
    hoisted.upload.mock.calls.map((c) => (c[0] as { results: { part: number } }).results.part);

  it("lists each part and sends them in part order, closing once the scan has all", async () => {
    const onClose = vi.fn();
    openDialog({ onClose });
    await pickFiles(parts(3, 1, 2));
    expect(screen.getByText("3 files chosen")).toBeInTheDocument();
    expect(screen.getByText("Part 2 of 3 · 1 agent")).toBeInTheDocument();
    // The agents of every part, summed.
    expect(screen.getByText("3")).toBeInTheDocument();
    fireEvent.click(uploadButton());
    await answerUpload({ ok: pending(1) });
    await answerUpload({ ok: pending(2) });
    expect(onClose).not.toHaveBeenCalled();
    await answerUpload({ ok: { scanId: SCAN_ID, status: "succeeded", findingsCount: 3 } });
    expect(sentParts()).toEqual([1, 2, 3]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("shows a failed part and sends only that part again", async () => {
    const onClose = vi.fn();
    openDialog({ onClose });
    await pickFiles(parts(2, 3, 1));
    fireEvent.click(uploadButton());
    await answerUpload({ ok: pending(1) });
    await answerUpload({
      error: Object.assign(new Error("server error"), { status: 500 }),
    });
    await answerUpload({ ok: pending(2) });
    expect(sentParts()).toEqual([1, 2, 3]);
    expect(screen.getAllByText("Uploaded")).toHaveLength(2);
    expect(screen.getByText("The results could not be uploaded. Try again.")).toBeInTheDocument();
    expect(
      screen.getByText("2 of 3 parts uploaded. Upload the remaining part files."),
    ).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(uploadButton());
    await answerUpload({ ok: { scanId: SCAN_ID, status: "succeeded", findingsCount: 3 } });
    expect(sentParts()).toEqual([1, 2, 3, 2]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("keeps waiting when the chosen parts are not all of them", async () => {
    const onClose = vi.fn();
    openDialog({ onClose });
    await pickFiles(parts(1));
    fireEvent.click(uploadButton());
    await answerUpload({ ok: pending(1) });
    expect(onClose).not.toHaveBeenCalled();
    expect(
      screen.getByText("1 of 3 parts uploaded. Upload the remaining part files."),
    ).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();
  });

  it("refuses files that do not belong together", async () => {
    openDialog();
    await pickFiles([{ text: resultsFile() }, ...parts(1)]);
    expect(screen.getByText(/A results file without parts cannot be uploaded/)).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();

    await pickFiles([...parts(1), { text: partFile(2, { resultsId: "run-2" }), name: "b.json" }]);
    expect(screen.getByText(/from different runs of the scan command/)).toBeInTheDocument();

    await pickFiles([...parts(1), { text: partFile(2, { parts: 4 }), name: "b.json" }]);
    expect(screen.getByText(/from different runs of the scan command/)).toBeInTheDocument();

    await pickFiles([...parts(1), { text: partFile(1), name: "copy.json" }]);
    expect(screen.getByText("Part 1 is chosen twice. Choose each part once.")).toBeInTheDocument();

    await pickFiles([...parts(1), { text: partFile(2).replace(SCAN_ID, OTHER_ID), name: "b" }]);
    expect(screen.getByText(/This file is for another scan/)).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();
    expect(hoisted.upload).not.toHaveBeenCalled();
  });

  it("refuses more files than a scan has parts", async () => {
    openDialog();
    await pickFiles(Array.from({ length: 9 }, (_, i) => ({ text: partFile(1), name: `${i}` })));
    expect(screen.getByText(/Choose at most 8 files/)).toBeInTheDocument();
    expect(uploadButton()).toBeDisabled();
  });
});

describe("UploadResultsDialog while Agent Manager is busy", () => {
  const SLOTS = "Agent Manager is busy saving other uploads. Try again in a few seconds.";
  const ORG = "Another upload in this organization is being saved. Try again in a few seconds.";
  const busy = (code: string, message: string) =>
    Object.assign(new Error(message), { status: 503, body: { message, code } });
  const wait = async (ms: number) => {
    await act(async () => {
      vi.advanceTimersByTime(ms);
    });
  };

  afterEach(() => {
    vi.useRealTimers();
  });

  it("waits, counting down, then sends the same results again", async () => {
    const onClose = vi.fn();
    openDialog({ onClose });
    await pick(resultsFile());
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    await answerUpload({ error: busy("SHADOW_UPLOAD_BUSY", SLOTS) });
    expect(
      screen.getByText(
        statusText("Agent Manager is busy saving other uploads. Trying again in 10 s."),
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(SLOTS)).not.toBeInTheDocument();
    await wait(1000);
    expect(screen.getByText(/Trying again in 9 s\./)).toBeInTheDocument();
    expect(hoisted.upload).toHaveBeenCalledTimes(1);
    await wait(9000);
    expect(hoisted.upload).toHaveBeenCalledTimes(2);
    expect(hoisted.upload.mock.calls[1][0]).toEqual({ scanId: SCAN_ID, results });
    expect(screen.queryByText(/Trying again/)).not.toBeInTheDocument();
    await answerUpload({ ok: { scanId: SCAN_ID, status: "succeeded", findingsCount: 7 } });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("sends again only the part that was answered busy", async () => {
    openDialog();
    await pickFiles([1, 2].map((n) => ({ text: partFile(n), name: `part-${n}.json` })));
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    await answerUpload({ ok: pending(1) });
    await answerUpload({ error: busy("SHADOW_UPLOAD_ORG_BUSY", ORG) });
    expect(
      screen.getByText(
          statusText(
            "Waiting for another upload in this organization to finish. Trying again in 10 s.",
          ),
        ),
    ).toBeInTheDocument();
    await wait(10000);
    const sent = hoisted.upload.mock.calls.map(
      (c) => (c[0] as { results: { part: number } }).results.part,
    );
    expect(sent).toEqual([1, 2, 2]);
  });

  it("stops waiting on Stop waiting, keeping the file to upload later", async () => {
    openDialog();
    await pick(resultsFile());
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    await answerUpload({ error: busy("SHADOW_UPLOAD_BUSY", SLOTS) });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Stop waiting" }));
    });
    await wait(30000);
    expect(hoisted.upload).toHaveBeenCalledTimes(1);
    expect(screen.queryByText(/Trying again/)).not.toBeInTheDocument();
    expect(screen.queryByText(SLOTS)).not.toBeInTheDocument();
    expect(uploadButton()).toBeEnabled();
  });

  it("stops waiting when the dialog is closed", async () => {
    const onClose = vi.fn();
    openDialog({ onClose });
    await pick(resultsFile());
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    await answerUpload({ error: busy("SHADOW_UPLOAD_BUSY", SLOTS) });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    });
    expect(onClose).toHaveBeenCalledTimes(1);
    await wait(30000);
    expect(hoisted.upload).toHaveBeenCalledTimes(1);
  });

  it("treats a busy message from an older server, without a code, the same way", async () => {
    openDialog();
    await pick(resultsFile());
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    await answerUpload({ error: Object.assign(new Error(SLOTS), { status: 503 }) });
    expect(screen.getByText(/Trying again in 10 s\./)).toBeInTheDocument();
  });

  it("shows the busy message once it has tried for 5 minutes", async () => {
    openDialog();
    await pick(resultsFile());
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    // Tried at 0, 10, ..., 290 s, then at 300 s it gives up.
    for (let i = 0; i < 30; i++) {
      await answerUpload({ error: busy("SHADOW_UPLOAD_ORG_BUSY", ORG) });
      await wait(10000);
    }
    expect(hoisted.upload).toHaveBeenCalledTimes(31);
    await answerUpload({ error: busy("SHADOW_UPLOAD_ORG_BUSY", ORG) });
    expect(screen.getByText(ORG)).toBeInTheDocument();
    expect(screen.queryByText(/Trying again/)).not.toBeInTheDocument();
    await wait(30000);
    expect(hoisted.upload).toHaveBeenCalledTimes(31);
  });

  it("gives up on the later parts too once the time limit is used up", async () => {
    openDialog();
    await pickFiles([1, 2].map((n) => ({ text: partFile(n), name: `part-${n}.json` })));
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    for (let i = 0; i < 30; i++) {
      await answerUpload({ error: busy("SHADOW_UPLOAD_ORG_BUSY", ORG) });
      await wait(10000);
    }
    await answerUpload({ error: busy("SHADOW_UPLOAD_ORG_BUSY", ORG) });
    expect(screen.getByText(ORG)).toBeInTheDocument();
    await wait(30000);
    const sent = hoisted.upload.mock.calls.map(
      (c) => (c[0] as { results: { part: number } }).results.part,
    );
    expect(sent.filter((part) => part === 2)).toEqual([]);
    expect(screen.queryByText(/Trying again/)).not.toBeInTheDocument();
  });

  it("shows any other 503 at once", async () => {
    openDialog();
    await pick(resultsFile());
    vi.useFakeTimers();
    fireEvent.click(uploadButton());
    await answerUpload({ error: Object.assign(new Error("audit down"), { status: 503 }) });
    expect(screen.getByText("The results could not be uploaded. Try again.")).toBeInTheDocument();
    expect(screen.queryByText(/Trying again/)).not.toBeInTheDocument();
  });
});

describe("ScansTab waiting scans", () => {
  const renderTab = (canManage = true) =>
    render(
      <MemoryRouter>
        <ScansTab orgName="acme" canManage={canManage} />
      </MemoryRouter>,
    );

  it("cancels a waiting scan after asking", () => {
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Cancel the scan started 2 days ago" }));
    expect(hoisted.cancel).not.toHaveBeenCalled();
    const confirmation = hoisted.addConfirmation.mock.lastCall?.[0] as {
      confirmButtonText: string;
      onConfirm: () => void;
    };
    expect(confirmation.confirmButtonText).toBe("Cancel scan");
    act(() => confirmation.onConfirm());
    expect(hoisted.cancel).toHaveBeenCalledWith(SCAN_ID, expect.anything());
  });

  it("uploads from a row: the file must be that scan's", async () => {
    renderTab();
    fireEvent.click(
      screen.getByRole("button", { name: "Upload results of the scan started 2 days ago" }),
    );
    expect(screen.getByRole("dialog", { name: "Upload results" })).toBeInTheDocument();
    await pick(resultsFile({ scanId: OTHER_ID }));
    expect(screen.getByText(/This file is for another scan/)).toBeInTheDocument();
  });

  it("shows how many parts a waiting scan has", () => {
    hoisted.scans = [scan({ partsReceived: 2, partsTotal: 3 })];
    renderTab();
    expect(screen.getByText("2 of 3 parts uploaded")).toBeInTheDocument();
  });

  it("offers no upload or cancel without manage permission, or for a finished scan", () => {
    const { unmount } = renderTab(false);
    expect(screen.queryByRole("button", { name: /Upload results|Cancel the scan/ })).toBeNull();
    unmount();
    hoisted.scans = [scan({ status: "succeeded" })];
    renderTab();
    expect(screen.queryByRole("button", { name: /Cancel the scan/ })).toBeNull();
    // Results are uploaded from a waiting scan's row only: there is no button above the table.
    expect(screen.queryByRole("button", { name: /Upload results/ })).toBeNull();
  });
});
