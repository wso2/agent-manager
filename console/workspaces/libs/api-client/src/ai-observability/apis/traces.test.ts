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
import type { ReadTokenSource } from "./readToken";
import {
  exportTraces,
  getSpanDetail,
  getTraceList,
  listTraceSpans,
  toSpanList,
  toTraceExport,
  toTraceList,
  type ObserverTraceListParams,
} from "./traces";

const QUERY_URL = "http://localhost:9098";

const mockFetch = vi.fn<typeof fetch>();

// What each call of readToken asked for: undefined, or true to renew.
let asked: (boolean | undefined)[];

/** A read token source; a renewed token differs from the first. */
const readToken: ReadTokenSource = async (renew) => {
  asked.push(renew);
  return {
    token: renew ? "renewed-read-token" : "read-token",
    expiresAt: "2099-01-01T00:00:00Z",
    // A trailing slash, as an operator may set it.
    queryUrl: `${QUERY_URL}/`,
  };
};

/** The URL and init of fetch's call i. */
function sent(i = 0): { url: URL; init: RequestInit } {
  const [url, init] = mockFetch.mock.calls[i];
  return { url: new URL(String(url)), init: init ?? {} };
}

const BASE: ObserverTraceListParams = {
  organization: "org",
  project: "proj",
  component: "agent",
  environment: "dev",
  startTime: "2026-10-02T09:00:00Z",
  endTime: "2026-10-02T10:00:00Z",
  limit: 10,
  sortOrder: "desc",
};

const BASE_QUERY = {
  organization: "org",
  project: "proj",
  agent: "agent",
  environment: "dev",
  startTime: "2026-10-02T09:00:00Z",
  endTime: "2026-10-02T10:00:00Z",
  limit: "10",
  sortOrder: "desc",
};

/** Calls getTraceList and returns the query params it sent. */
async function sentQuery(params: ObserverTraceListParams): Promise<Record<string, string>> {
  await getTraceList(params, readToken);
  const { url } = sent();
  expect(`${url.origin}${url.pathname}`).toBe(`${QUERY_URL}/traces`);
  return Object.fromEntries(url.searchParams);
}

beforeEach(() => {
  asked = [];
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
  it("send the read token as a bearer, with no cookies", async () => {
    await getTraceList(BASE, readToken);
    const { init } = sent();
    expect(init.credentials).toBe("omit");
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer read-token");
    expect(asked).toEqual([undefined]);
  });

  it("renew the read token once on a 401 and try again", async () => {
    mockFetch.mockResolvedValueOnce(new Response(null, { status: 401 }));
    await expect(getTraceList(BASE, readToken)).resolves.toMatchObject({ traces: [] });
    expect(asked).toEqual([undefined, true]);
    expect(new Headers(sent(1).init.headers).get("Authorization")).toBe("Bearer renewed-read-token");
  });

  it("fail on a second 401, renewing only once", async () => {
    mockFetch.mockImplementation(async () => new Response(null, { status: 401 }));
    await expect(getTraceList(BASE, readToken)).rejects.toMatchObject({ status: 401 });
    expect(mockFetch).toHaveBeenCalledTimes(2);
    expect(asked).toEqual([undefined, true]);
  });

  it("fail on a 403 without renewing", async () => {
    mockFetch.mockResolvedValueOnce(new Response(null, { status: 403 }));
    await expect(getTraceList(BASE, readToken)).rejects.toMatchObject({
      status: 403,
      message: "HTTP error! status: 403",
    });
    expect(asked).toEqual([undefined]);
  });

  it("say observability-query is not reachable when no response comes back", async () => {
    const cause = new TypeError("Failed to fetch");
    mockFetch.mockRejectedValueOnce(cause);
    await expect(getTraceList(BASE, readToken)).rejects.toMatchObject({
      message: "observability-query is not reachable, or doesn't allow this console's address",
      cause,
    });
    expect(asked).toEqual([undefined]);
  });

  it("reject a cancelled request with its AbortError", async () => {
    const abort = new DOMException("The operation was aborted.", "AbortError");
    mockFetch.mockRejectedValueOnce(abort);
    await expect(getTraceList(BASE, readToken)).rejects.toBe(abort);
    expect(asked).toEqual([undefined]);
  });

  it("fail with observability-query's message when it gives one", async () => {
    mockFetch.mockResolvedValueOnce(
      new Response(JSON.stringify({ error: "Forbidden", message: "the read token's agent is bot" }), { status: 403 }),
    );
    await expect(getTraceList(BASE, readToken)).rejects.toMatchObject({
      status: 403,
      message: "the read token's agent is bot",
    });
  });

  it("read a trace's spans and one span at the query URL", async () => {
    mockFetch.mockImplementation(async () => new Response(JSON.stringify({ spans: [] })));
    await listTraceSpans(
      { traceId: "t/1", organization: "org", project: "proj", component: "agent", environment: "dev", startTime: "s", endTime: "e" },
      readToken,
    );
    expect(sent(0).url.pathname).toBe("/traces/t%2F1/spans");
    expect(Object.fromEntries(sent(0).url.searchParams)).toEqual({
      organization: "org", project: "proj", agent: "agent", environment: "dev", startTime: "s", endTime: "e",
    });
    await getSpanDetail({ traceId: "t/1", spanId: "s 1" }, readToken);
    expect(sent(1).url.pathname).toBe("/traces/t%2F1/spans/s%201");
    expect(sent(1).url.origin).toBe(QUERY_URL);
  });
});

describe("getTraceList query string", () => {
  it("sends today's params when no filters, includeModels or cursor are set", async () => {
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

  it.each([
    [true, { include: "models" }],
    [false, {}],
    [undefined, {}],
  ])("includeModels=%s", async (includeModels, extra) => {
    expect(await sentQuery({ ...BASE, includeModels })).toEqual({ ...BASE_QUERY, ...extra });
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
    await exportTraces(params, readToken);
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
      readToken,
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
        lookedBackTo: "2026-10-02T09:40:00Z",
        truncated: true,
      },
    });
    expect(got).toEqual({
      traces: [trace],
      totalCount: 5,
      nextCursor: "c",
      lookedBackTo: "2026-10-02T09:40:00Z",
      truncated: true,
    });
  });

  it("counts the page when the total is unknown", () => {
    expect(toTraceList({ traces: [trace], pagination: { limit: 10 } }).totalCount).toBe(1);
  });

  it.each([
    [false, false, false],
    [true, false, true],
    [false, true, true],
  ])("marks an export truncated=%s, spansTruncated=%s as %s", (truncated, spansTruncated, want) => {
    // An untruncated search sends neither truncated nor lookedBackTo.
    const lookedBackTo = truncated ? "2026-10-02T09:00:00Z" : undefined;
    const got = toTraceExport({
      traces: [],
      pagination: { limit: 100, total: 3, ...(truncated ? { lookedBackTo, truncated } : {}) },
      spansTruncated,
      failedTraceIds: ["x"],
    });
    expect(got).toEqual({
      traces: [],
      totalCount: 3,
      lookedBackTo,
      truncated: want,
      spansTruncated,
      failedTraceIds: ["x"],
    });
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
