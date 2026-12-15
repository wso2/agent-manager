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

/** The largest page the list endpoints accept. */
export const ALL_PAGES_LIMIT = 100;

interface Page<T> {
  list: T[];
  pagination?: { total?: number };
}

/**
 * Reads every page of a list endpoint, for views that rank across the whole list rather
 * than show one page of it. Returns the last page with `list` holding every item.
 */
export async function readAllPages<T, P extends Page<T>>(
  fetchPage: (query: { limit: number; offset: number }) => Promise<P>,
): Promise<P> {
  const all: T[] = [];
  for (;;) {
    const page = await fetchPage({ limit: ALL_PAGES_LIMIT, offset: all.length });
    all.push(...page.list);
    const total = page.pagination?.total ?? all.length;
    if (page.list.length < ALL_PAGES_LIMIT || all.length >= total) {
      return { ...page, list: all };
    }
  }
}
