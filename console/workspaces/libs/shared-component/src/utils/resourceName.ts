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

/**
 * The default resource name for a display name: lowercase letters, numbers and
 * single hyphens, at most `maxLength` characters. The cap matters because a
 * display name allows more characters than a name. The trailing hyphen is
 * stripped again in case the cut lands on one.
 */
export function deriveResourceName(displayName: string, maxLength: number): string {
  return displayName
    .toLowerCase()
    .replace(/\s+/g, "-")
    .replace(/[^a-z0-9-]/g, "")
    .replace(/-+/g, "-")
    .replace(/^-|-$/g, "")
    .slice(0, maxLength)
    .replace(/-$/, "");
}

/**
 * Whether a create was refused because a resource of that kind already has the name. The service
 * answers "… with that name already exists …" for a name, and words other conflicts differently.
 */
export function isNameTaken(error: unknown): boolean {
  const message = (error as { message?: unknown } | null)?.message;
  return typeof message === "string" && /with that name already exists/i.test(message);
}

/**
 * Creates a resource under `name`, or, while that is taken, under `name-2`, `name-3` and so on,
 * each at most `maxLength` characters. The name is derived from a display name the user never
 * sees as a name, so a clash with another resource must not stop the create. Any other refusal,
 * and a name still taken after `attempts` tries, is thrown as it is.
 */
export async function createWithFreeName<T>(
  name: string,
  maxLength: number,
  create: (name: string) => Promise<T>,
  attempts = 20,
): Promise<T> {
  for (let n = 1; ; n++) {
    const suffix = n === 1 ? "" : `-${n}`;
    const candidate = name.slice(0, maxLength - suffix.length).replace(/-$/, "") + suffix;
    try {
      return await create(candidate);
    } catch (error) {
      if (n >= attempts || !isNameTaken(error)) throw error;
    }
  }
}
