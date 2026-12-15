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

/**
 * Reads every page of a list: `page(limit, offset)` returns the page's items and the
 * list's total (undefined when the API sends none, then a short page ends the list).
 */
export async function readAllPages<T>(
  page: (limit: number, offset: number) => Promise<{ items: T[]; total: number | undefined }>,
  pageSize = 100,
): Promise<T[]> {
  const all: T[] = [];
  for (;;) {
    const { items, total } = await page(pageSize, all.length);
    all.push(...items);
    if (items.length === 0) return all;
    if (total === undefined ? items.length < pageSize : all.length >= total) return all;
  }
}
