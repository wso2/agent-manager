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

type Json = Record<string, unknown>;

export const isObject = (v: unknown): v is Json =>
  typeof v === "object" && v !== null && !Array.isArray(v);
const asString = (v: unknown): string | undefined =>
  typeof v === "string" && v !== "" ? v : undefined;
const objectsIn = (v: unknown): Json[] => (Array.isArray(v) ? v.filter(isObject) : []);

/** What the agent map shows of a card. */
export interface AgentCardSummary {
  interfaces: { url: string; binding?: string }[];
  skillNames: string[];
}

/** Card content is third-party: read it defensively, skipping malformed entries. */
export function summarizeAgentCard(card: unknown): AgentCardSummary {
  if (!isObject(card)) {
    return { interfaces: [], skillNames: [] };
  }
  return {
    interfaces: objectsIn(card.supportedInterfaces).flatMap((iface) => {
      const url = asString(iface.url);
      return url ? [{ url, binding: asString(iface.protocolBinding) }] : [];
    }),
    skillNames: objectsIn(card.skills).flatMap((skill) => asString(skill.name) ?? []),
  };
}
