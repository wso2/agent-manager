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

import { describe, expect, it, vi } from "vitest";
import { readAllPages } from "./pagination";

const serve = (total: number | undefined, size: number) =>
  vi.fn(async (limit: number, offset: number) => ({
    items: Array.from(
      { length: Math.max(0, Math.min(limit, size - offset)) },
      (_, i) => offset + i,
    ),
    total,
  }));

describe("readAllPages", () => {
  it("reads every page and stops at the total", async () => {
    const page = serve(250, 250);
    const all = await readAllPages(page);
    expect(all).toHaveLength(250);
    expect(page.mock.calls).toEqual([[100, 0], [100, 100], [100, 200]]);
  });

  it("stops on an empty page when the total is too high", async () => {
    const page = serve(500, 150);
    expect(await readAllPages(page)).toHaveLength(150);
    expect(page).toHaveBeenCalledTimes(3);
  });

  it("makes one request for a single page", async () => {
    const page = serve(3, 3);
    expect(await readAllPages(page)).toEqual([0, 1, 2]);
    expect(page).toHaveBeenCalledTimes(1);
  });

  it("stops at a short page when the total is unknown", async () => {
    const page = serve(undefined, 130);
    expect(await readAllPages(page)).toHaveLength(130);
    expect(page).toHaveBeenCalledTimes(2);
  });
});
