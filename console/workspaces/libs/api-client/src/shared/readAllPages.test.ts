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
import { ALL_PAGES_LIMIT, readAllPages } from "./readAllPages";

const items = (from: number, count: number) => Array.from({ length: count }, (_, i) => from + i);

describe("readAllPages", () => {
  it("reads pages until the total is reached", async () => {
    const total = ALL_PAGES_LIMIT * 2 + 5;
    const fetchPage = vi.fn(async ({ limit, offset }: { limit: number; offset: number }) => ({
      list: items(offset, Math.min(limit, total - offset)),
      pagination: { total },
    }));
    const result = await readAllPages(fetchPage);
    expect(result.list).toHaveLength(total);
    expect(result.list[total - 1]).toBe(total - 1);
    expect(fetchPage.mock.calls.map(([q]) => q.offset)).toEqual([
      0,
      ALL_PAGES_LIMIT,
      ALL_PAGES_LIMIT * 2,
    ]);
  });

  it("stops on a short page when the total is missing", async () => {
    const fetchPage = vi.fn(async () => ({ list: items(0, 3) }));
    expect((await readAllPages(fetchPage)).list).toEqual([0, 1, 2]);
    expect(fetchPage).toHaveBeenCalledTimes(1);
  });
});
