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

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TraceFilters } from "@agent-management-platform/types";
import type { TraceReader } from "./traceAccess";
import {
  exportTraces,
  getSpanDetail,
  getTraceList,
  isQueryUnreachable,
  listTraceSpans,
  queryGET,
  queryPOST,
  toSpanList,
  toTraceExport,
  toTraceList,
  type ObserverTraceListParams,
} from "./traces";

const QUERY_URL = "http://localhost:9098";

const mockFetch = vi.fn<typeof fetch>();

// Adds the token of a backend session, where there is one.
const { fetchWithBackendToken } = vi.hoisted(() => ({
  fetchWithBackendToken: vi.fn((url: string, init?: RequestInit) => fetch(url, init)),
}));
vi.mock("@agent-management-platform/auth", () => ({ fetchWithBackendToken }));

const reader: TraceReader = async () => ({
  // A trailing slash, as an operator may set it.
  queryUrl: `${QUERY_URL}/`,
  projectId: "p-1",
  agentId: "a-1",
  token: "user-token",
});

/** The URL and init of fetch's call i. */
function sent(i = 0): { url: URL; init: RequestInit } {
  const [url, init] = mockFetch.mock.calls[i];
  return { url: new URL(String(url)), init: init ?? {} };
}

const BASE: ObserverTraceListParams = {
  startTime: "2026-10-02T09:00:00Z",
  endTime: "2026-10-02T10:00:00Z",
  limit: 10,
  sortOrder: "desc",
};

const BASE_QUERY = {
  projectId: "p-1",
  agentId: "a-1",
  startTime: "2026-10-02T09:00:00Z",
  endTime: "2026-10-02T10:00:00Z",
  limit: "10",
  sortOrder: "desc",
};

/** Calls getTraceList and returns the query params it sent. */
async function sentQuery(params: ObserverTraceListParams): Promise<Record<string, string>> {
  await getTraceList(params, reader);
  const { url } = sent();
  expect(`${url.origin}${url.pathname}`).toBe(`${QUERY_URL}/traces`);
  return Object.fromEntries(url.searchParams);
}

beforeEach(() => {
  fetchWithBackendToken.mockClear();
  mockFetch.mockReset();
  mockFetch.mockImplementation(
    async () =>
      new Response(JSON.stringify({ traces: [], pagination: { limit: 10, total: 0 } })),
  );
  vi.stubGlobal("fetch", mockFetch);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("observability-query calls", () => {
  it("send the user token as a bearer, with no cookies", async () => {
    await getTraceList(BASE, reader);
    const { init } = sent();
    expect(init.credentials).toBe("omit");
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer user-token");
  });

  it("leave the token to a backend session when the browser holds none", async () => {
    await getTraceList(BASE, async () => ({ ...(await reader()), token: "" }));
    expect(fetchWithBackendToken).toHaveBeenCalledTimes(1);
    expect(new Headers(sent().init.headers).has("Authorization")).toBe(false);
  });

  it.each([401, 403])("fail on a %s", async (status) => {
    mockFetch.mockResolvedValueOnce(new Response(null, { status }));
    await expect(getTraceList(BASE, reader)).rejects.toMatchObject({
      status,
      message: `HTTP error! status: ${status}`,
    });
    expect(mockFetch).toHaveBeenCalledTimes(1);
  });

  it("fail with the reader's error, asking observability-query nothing", async () => {
    const err = new Error("HTTP error! status: 404");
    await expect(getTraceList(BASE, () => Promise.reject(err))).rejects.toBe(err);
    expect(mockFetch).not.toHaveBeenCalled();
  });

  it("say observability-query is not reachable when no response comes back", async () => {
    const cause = new TypeError("Failed to fetch");
    mockFetch.mockRejectedValueOnce(cause);
    await expect(getTraceList(BASE, reader)).rejects.toMatchObject({
      message: "observability-query is not reachable, or doesn't allow this console's address",
      cause,
    });
  });

  it("tell a missing answer from observability-query apart from a refusal", async () => {
    /** getTraceList's error once observability-query answers status. */
    const failure = (status: number) => {
      mockFetch.mockResolvedValueOnce(new Response(null, { status }));
      return getTraceList(BASE, reader).catch((e: unknown) => e);
    };
    mockFetch.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const noAnswer = await getTraceList(BASE, reader).catch((e: unknown) => e);
    expect(isQueryUnreachable(noAnswer)).toBe(true);
    for (const status of [502, 503, 504]) {
      expect(isQueryUnreachable(await failure(status))).toBe(true);
    }
    for (const status of [400, 403, 404, 500, 501]) {
      expect(isQueryUnreachable(await failure(status))).toBe(false);
    }
    expect(isQueryUnreachable(new Error("boom"))).toBe(false);
    expect(isQueryUnreachable(undefined)).toBe(false);
  });

  it("not take an Agent Manager lookup's gateway status for observability-query's", async () => {
    const lookup = Object.assign(new Error("HTTP error! status: 503"), { status: 503 });
    const err = await getTraceList(BASE, () => Promise.reject(lookup)).catch((e: unknown) => e);
    expect(err).toBe(lookup);
    expect(isQueryUnreachable(err)).toBe(false);
    expect(mockFetch).not.toHaveBeenCalled();
  });

  it("reject a cancelled request with its AbortError", async () => {
    const abort = new DOMException("The operation was aborted.", "AbortError");
    mockFetch.mockRejectedValueOnce(abort);
    await expect(getTraceList(BASE, reader)).rejects.toBe(abort);
  });

  it("fail with observability-query's message when it gives one", async () => {
    mockFetch.mockResolvedValueOnce(
      new Response(JSON.stringify({ error: "Forbidden", message: "the permission to read traces is required" }), { status: 403 }),
    );
    await expect(getTraceList(BASE, reader)).rejects.toMatchObject({
      status: 403,
      message: "the permission to read traces is required",
    });
  });

  it("GET and POST a path at the query URL with the project, the agent and the user token", async () => {
    await queryGET("/monitors/m-1/runs", { limit: "5" }, reader);
    await queryPOST("/monitors/m-1/runs/r-1/rerun", {}, reader);
    expect(sent(0).init.method).toBe("GET");
    expect(sent(0).url.pathname).toBe("/monitors/m-1/runs");
    expect(Object.fromEntries(sent(0).url.searchParams)).toEqual({
      projectId: "p-1", agentId: "a-1", limit: "5",
    });
    const post = sent(1);
    expect(post.init.method).toBe("POST");
    expect(post.init.body).toBeUndefined();
    expect(post.init.credentials).toBe("omit");
    expect(new Headers(post.init.headers).get("Authorization")).toBe("Bearer user-token");
    expect(`${post.url.origin}${post.url.pathname}`).toBe(`${QUERY_URL}/monitors/m-1/runs/r-1/rerun`);
    expect(Object.fromEntries(post.url.searchParams)).toEqual({ projectId: "p-1", agentId: "a-1" });
  });

  it("send a list's key once per value, a comma in a value included", async () => {
    await queryGET("/monitors/m-1/scores/timeseries", { evaluator: ["Tone, formal", "Help"] }, reader);
    expect(sent().url.searchParams.getAll("evaluator")).toEqual(["Tone, formal", "Help"]);
    expect(sent().url.search).toBe("?projectId=p-1&agentId=a-1&evaluator=Tone%2C+formal&evaluator=Help");
  });

  it("read a trace's spans and one span at the query URL", async () => {
    mockFetch.mockImplementation(async () => new Response(JSON.stringify({ spans: [] })));
    await listTraceSpans(
      { traceId: "t/1", startTime: "s", endTime: "e" },
      reader,
    );
    expect(sent(0).url.pathname).toBe("/traces/t%2F1/spans");
    expect(Object.fromEntries(sent(0).url.searchParams)).toEqual({
      projectId: "p-1", agentId: "a-1", startTime: "s", endTime: "e",
    });
    await getSpanDetail({ traceId: "t/1", spanId: "s 1" }, reader);
    expect(sent(1).url.pathname).toBe("/traces/t%2F1/spans/s%201");
    expect(sent(1).url.origin).toBe(QUERY_URL);
    expect(Object.fromEntries(sent(1).url.searchParams)).toEqual({ projectId: "p-1", agentId: "a-1" });
  });
});

describe("getTraceList query string", () => {
  it("sends today's params when no filters or cursor are set", async () => {
    expect(await sentQuery(BASE)).toEqual(BASE_QUERY);
  });

  it("sends every set filter", async () => {
    const query = await sentQuery({
      ...BASE,
      filters: {
        status: "error",
        minDurationMs: 5000,
        minTokens: 1000,
        minSpanCount: 20,
        model: "gpt-4o",
        conversationId: "conv-1",
      },
    });
    expect(query).toEqual({
      ...BASE_QUERY,
      status: "error",
      minDurationMs: "5000",
      minTokens: "1000",
      minSpanCount: "20",
      model: "gpt-4o",
      conversationId: "conv-1",
    });
  });

  it("omits unset and empty filters but keeps a zero threshold", async () => {
    const query = await sentQuery({
      ...BASE,
      filters: { minTokens: 0, model: "", conversationId: undefined },
    });
    expect(query).toEqual({ ...BASE_QUERY, minTokens: "0" });
  });

  it("sends the cursor only when set", async () => {
    expect(await sentQuery({ ...BASE, cursor: "abc" })).toEqual({ ...BASE_QUERY, cursor: "abc" });
    mockFetch.mockClear();
    expect(await sentQuery({ ...BASE, cursor: "" })).toEqual(BASE_QUERY);
  });
});

describe("exportTraces query string", () => {
  /** Calls exportTraces and returns the query params it sent. */
  async function sentExportQuery(params: ObserverTraceListParams): Promise<Record<string, string>> {
    await exportTraces(params, reader);
    const { url } = sent();
    expect(`${url.origin}${url.pathname}`).toBe(`${QUERY_URL}/traces/export`);
    return Object.fromEntries(url.searchParams);
  }

  it("sends today's params when no filters are set", async () => {
    expect(await sentExportQuery(BASE)).toEqual(BASE_QUERY);
  });

  it("sends every set filter", async () => {
    const query = await sentExportQuery({
      ...BASE,
      filters: {
        status: "ok",
        minDurationMs: 5000,
        minTokens: 1000,
        minSpanCount: 20,
        model: "gpt-4o",
        conversationId: "conv-1",
      },
    });
    expect(query).toEqual({
      ...BASE_QUERY,
      status: "ok",
      minDurationMs: "5000",
      minTokens: "1000",
      minSpanCount: "20",
      model: "gpt-4o",
      conversationId: "conv-1",
    });
  });

  it("omits unset and empty filters but keeps a zero threshold", async () => {
    const query = await sentExportQuery({
      ...BASE,
      filters: { status: undefined, minSpanCount: 0, model: "" },
    });
    expect(query).toEqual({ ...BASE_QUERY, minSpanCount: "0" });
  });
});

describe("getTraceList tool and MCP server filters", () => {
  it.each([
    [{ tool: "search_web" }, { tool: "search_web" }],
    [{ toolError: true }, { toolError: "true" }],
    [{ mcpServer: "github" }, { mcpServer: "github" }],
  ] satisfies [TraceFilters, Record<string, string>][])("sends %o", async (filters, extra) => {
    expect(await sentQuery({ ...BASE, filters })).toEqual({ ...BASE_QUERY, ...extra });
  });

  it("sends tool and toolError together", async () => {
    const query = await sentQuery({ ...BASE, filters: { tool: "search_web", toolError: true } });
    expect(query).toEqual({ ...BASE_QUERY, tool: "search_web", toolError: "true" });
  });

  it.each([false, undefined])("sends nothing for toolError=%s", async (toolError) => {
    expect(await sentQuery({ ...BASE, filters: { toolError } })).toEqual(BASE_QUERY);
  });

  it("omits empty strings", async () => {
    const query = await sentQuery({ ...BASE, filters: { tool: "", mcpServer: "" } });
    expect(query).toEqual(BASE_QUERY);
  });

  it("exports with the same filters", async () => {
    await exportTraces(
      {
        ...BASE,
        filters: { tool: "search_web", toolError: true, mcpServer: "github" },
      },
      reader,
    );
    const { url } = sent();
    expect(url.pathname).toBe("/traces/export");
    expect(Object.fromEntries(url.searchParams)).toEqual({
      ...BASE_QUERY, tool: "search_web", toolError: "true", mcpServer: "github",
    });
  });
});

describe("getTraceList missing filter", () => {
  it.each([
    [{ missing: ["conversationId"] }, { missing: "conversationId" }],
    [{ missing: [] }, {}],
  ] satisfies [TraceFilters, Record<string, string>][])("sends %o", async (filters, extra) => {
    expect(await sentQuery({ ...BASE, filters })).toEqual({ ...BASE_QUERY, ...extra });
  });
});

describe("module list responses", () => {
  const trace = {
    traceId: "a",
    rootSpanId: "root",
    rootSpanName: "invoke_agent",
    startTime: "2026-10-02T09:40:00Z",
    endTime: "2026-10-02T09:40:01Z",
    durationInNanos: 1,
    spanCount: 1,
  };

  it("reads the trace list's paging state from pagination", () => {
    const got = toTraceList({
      traces: [trace],
      pagination: {
        limit: 1,
        total: 5,
        nextCursor: "c",
      },
    });
    expect(got).toEqual({ traces: [trace], totalCount: 5, nextCursor: "c" });
  });

  it("counts the page when the total is unknown", () => {
    expect(toTraceList({ traces: [trace], pagination: { limit: 10 } }).totalCount).toBe(1);
  });

  it.each([false, true])("reads an export with spansTruncated=%s", (spansTruncated) => {
    const got = toTraceExport({
      traces: [],
      pagination: { limit: 100, total: 3 },
      spansTruncated,
      failedTraceIds: ["x"],
    });
    expect(got).toEqual({ traces: [], totalCount: 3, spansTruncated, failedTraceIds: ["x"] });
  });

  it("reads the span list", () => {
    const span = {
      spanId: "s",
      spanName: "chat",
      startTime: "2026-10-02T09:00:00Z",
      endTime: "2026-10-02T10:00:00Z",
      durationNs: 1,
    };
    expect(toSpanList({ spans: [span], pagination: { limit: 10, total: 4 } })).toEqual({
      spans: [span],
      totalCount: 4,
    });
  });
});

describe("score filter and scores", () => {
  const SCORE_FILTERS: TraceFilters = {
    minScore: 0.5,
    maxScore: 0.9,
    evaluator: "Helpfulness",
    scoreLevel: "span",
  };

  it("sends the score filter and asks for scores on the list", async () => {
    expect(await sentQuery({ ...BASE, filters: SCORE_FILTERS, includeScores: true })).toEqual({
      ...BASE_QUERY,
      minScore: "0.5",
      maxScore: "0.9",
      evaluator: "Helpfulness",
      scoreLevel: "span",
      includeScores: "true",
    });
  });

  it("keeps a zero bound and doesn't ask for scores unless told to", async () => {
    expect(await sentQuery({ ...BASE, filters: { minScore: 0 } })).toEqual({
      ...BASE_QUERY,
      minScore: "0",
    });
  });

  it("exports with the same score filter, without scores", async () => {
    mockFetch.mockResolvedValueOnce(new Response(JSON.stringify({ traces: [] })));
    await exportTraces({ ...BASE, filters: SCORE_FILTERS }, reader);
    const { url } = sent();
    expect(url.pathname).toBe("/traces/export");
    expect(Object.fromEntries(url.searchParams)).toEqual({
      ...BASE_QUERY,
      minScore: "0.5",
      maxScore: "0.9",
      evaluator: "Helpfulness",
      scoreLevel: "span",
    });
  });

  it("asks for a trace's scores with its spans and keeps them", async () => {
    const scores = { traceId: "t", monitors: [] };
    mockFetch.mockResolvedValueOnce(new Response(JSON.stringify({ spans: [], scores })));
    const got = await listTraceSpans(
      { traceId: "t", startTime: BASE.startTime, endTime: BASE.endTime, includeScores: true },
      reader,
    );
    expect(sent().url.searchParams.get("includeScores")).toBe("true");
    expect(got.scores).toEqual(scores);
  });
});
