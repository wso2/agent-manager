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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpDELETE, httpGET, httpPOSTRaw } from "../../shared/utils";
import {
  contentDispositionFileName,
  deleteShadowScan,
  fetchShadowInventoryTemplate,
  listShadowScans,
  listUnmanagedShadowFindings,
  uploadShadowInventory,
} from "./shadow-ai-discovery";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpDELETE: vi.fn(),
  httpGET: vi.fn(),
  httpPOSTRaw: vi.fn(),
}));

const BASE = "/api/v2/shadow-ai-discovery";
const getToken = async () => "jwt";

beforeEach(() => {
  vi.mocked(httpDELETE).mockReset();
  vi.mocked(httpGET).mockReset();
  vi.mocked(httpPOSTRaw).mockReset();
});

describe("Bring your own inventory API", () => {
  it("fetches the template in the format asked, named as the server says", async () => {
    vi.mocked(httpGET).mockResolvedValue(
      new Response("id,name\n", {
        headers: { "Content-Disposition": 'attachment; filename="agent-inventory-template.csv"' },
      }),
    );
    const { blob, fileName } = await fetchShadowInventoryTemplate("csv", getToken);
    expect(httpGET).toHaveBeenCalledWith(`${BASE}/inventory/template`, {
      searchParams: { format: "csv" },
      token: "jwt",
    });
    expect(fileName).toBe("agent-inventory-template.csv");
    // jsdom's Blob has no text(): its size is the 8 bytes sent.
    expect(blob.size).toBe(8);
  });

  it("names the template by its format when the server gives no name", async () => {
    vi.mocked(httpGET).mockResolvedValue(new Response("x"));
    const { fileName } = await fetchShadowInventoryTemplate("xlsx", getToken);
    expect(fileName).toBe("agent-inventory-template.xlsx");
  });

  it("uploads the file as the multipart part named file", async () => {
    vi.mocked(httpPOSTRaw).mockResolvedValue(new Response(JSON.stringify({ agentsSaved: 1 })));
    const file = new File(["{}"], "agents.json", { type: "application/json" });
    const r = await uploadShadowInventory("c 1", file, getToken);
    expect(r).toEqual({ agentsSaved: 1 });
    const [path, form, params] = vi.mocked(httpPOSTRaw).mock.calls[0];
    expect(path).toBe(`${BASE}/connections/c%201/inventory`);
    expect(params).toEqual({ token: "jwt" });
    const part = (form as FormData).get("file") as File;
    expect(part.name).toBe("agents.json");
    expect(part.size).toBe(2);
  });

  it("reads the file name of a Content-Disposition header", () => {
    expect(contentDispositionFileName(null)).toBeUndefined();
    expect(contentDispositionFileName("attachment")).toBeUndefined();
    expect(contentDispositionFileName("attachment; filename=a.json")).toBe("a.json");
    expect(contentDispositionFileName("attachment; filename=\"a b.csv\"")).toBe("a b.csv");
    expect(
      contentDispositionFileName("attachment; filename=x; filename*=UTF-8''t%C3%A9.xlsx"),
    ).toBe("té.xlsx");
  });
});

describe("Scans API", () => {
  it("lists a page of scans with limit and offset, and the default page without them", async () => {
    vi.mocked(httpGET).mockImplementation(async () => new Response("{}"));
    await listShadowScans(getToken, { limit: 10, offset: 30 });
    expect(httpGET).toHaveBeenLastCalledWith(`${BASE}/scans`, {
      searchParams: { limit: "10", offset: "30" },
      token: "jwt",
    });
    await listShadowScans(getToken);
    expect(httpGET).toHaveBeenLastCalledWith(`${BASE}/scans`, { searchParams: {}, token: "jwt" });
  });

  it("deletes one scan by its ID", async () => {
    vi.mocked(httpDELETE).mockResolvedValue(new Response(null, { status: 204 }));
    await deleteShadowScan("s 1", getToken);
    expect(httpDELETE).toHaveBeenCalledWith(`${BASE}/scans/s%201`, { token: "jwt" });
  });
});

describe("Unmanaged agents API", () => {
  /** A page of the findings list: `count` agents of `total`. */
  const page = (start: number, count: number, total: number) =>
    new Response(
      JSON.stringify({
        findings: Array.from({ length: count }, (_, i) => ({ id: `f${start + i}` })),
        total,
        limit: 200,
        offset: start,
      }),
    );

  it("reads every page of agents that are not onboarded", async () => {
    vi.mocked(httpGET)
      .mockResolvedValueOnce(page(0, 200, 250))
      .mockResolvedValueOnce(page(200, 50, 250));
    const findings = await listUnmanagedShadowFindings(getToken);
    expect(findings).toHaveLength(250);
    expect(findings[249]?.id).toBe("f249");
    expect(httpGET).toHaveBeenCalledTimes(2);
    expect(httpGET).toHaveBeenNthCalledWith(1, `${BASE}/findings`, {
      searchParams: { onboarded: "false", limit: "200", offset: "0" },
      token: "jwt",
    });
    expect(httpGET).toHaveBeenNthCalledWith(2, `${BASE}/findings`, {
      searchParams: { onboarded: "false", limit: "200", offset: "200" },
      token: "jwt",
    });
  });

  it("stops at an empty page, even when the total says there are more", async () => {
    vi.mocked(httpGET).mockResolvedValueOnce(page(0, 0, 3));
    expect(await listUnmanagedShadowFindings(getToken)).toEqual([]);
    expect(httpGET).toHaveBeenCalledTimes(1);
  });
});
