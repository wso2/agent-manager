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

import type { AgentCard } from "@agent-management-platform/types";
import {
  MAX_DESCRIPTION,
  MAX_DISPLAY_NAME,
  MAX_VERSION,
  stableJSON,
} from "../MCPProxyListingPage/listing";

type Json = Record<string, unknown>;

// Card content is written by whoever runs the agent: read it as untyped JSON, defensively.
const isObject = (v: unknown): v is Json =>
  typeof v === "object" && v !== null && !Array.isArray(v);
export const cardString = (v: unknown): string | undefined =>
  typeof v === "string" && v.trim() !== "" ? v.trim() : undefined;
export const cardObjects = (v: unknown): Json[] => (Array.isArray(v) ? v.filter(isObject) : []);

/** The same card, however its keys are ordered; two missing cards are the same too. */
export function sameCard(
  a: AgentCard | null | undefined,
  b: AgentCard | null | undefined,
): boolean {
  if (!a || !b) return !a && !b;
  return stableJSON(a) === stableJSON(b);
}

/** An interface an Agent Card lists: where A2A clients call it, and over what. */
export interface CardInterface {
  url: string;
  binding?: string;
}

/**
 * The interfaces an Agent Card lists: its supported interfaces (A2A 1.0), else its url and
 * additional interfaces (A2A 0.x). Those without a URL are left out.
 */
export function cardInterfaces(card: AgentCard | null | undefined): CardInterface[] {
  const v1: CardInterface[] = [];
  for (const i of cardObjects(card?.supportedInterfaces)) {
    const url = cardString(i.url);
    if (url) v1.push({ url, binding: cardString(i.protocolBinding) });
  }
  if (v1.length > 0) return v1;
  const out: CardInterface[] = [];
  const main = cardString(card?.url);
  if (main) out.push({ url: main, binding: cardString(card?.preferredTransport) });
  for (const i of cardObjects(card?.additionalInterfaces)) {
    const url = cardString(i.url);
    if (url && !out.some((o) => o.url === url)) out.push({ url, binding: cardString(i.transport) });
  }
  return out;
}

/** A skill an Agent Card lists, as the page shows it. */
export interface CardSkill {
  id: string;
  name: string;
  description?: string;
  tags: string[];
}

export function cardSkills(card: AgentCard | null | undefined): CardSkill[] {
  return cardObjects(card?.skills).map((s, i) => {
    const id = cardString(s.id) ?? `skill-${i}`;
    return {
      id,
      name: cardString(s.name) ?? id,
      description: cardString(s.description),
      tags: Array.isArray(s.tags)
        ? s.tags.filter((t): t is string => typeof t === "string" && t.trim() !== "")
        : [],
    };
  });
}

/** The version a listing gets when the agent's card names none. */
export const DEFAULT_AGENT_VERSION = "v1";

/**
 * A new listing's name, version and description from the agent's card, cut to the listing's
 * limits: the agent's display name when the card has no name, and v1 when it has no version.
 */
export function detailsFromCard(
  card: AgentCard | null | undefined,
  fallbackName: string,
): { displayName: string; version: string; description: string } {
  return {
    displayName: (cardString(card?.name) ?? fallbackName).slice(0, MAX_DISPLAY_NAME),
    version: (cardString(card?.version) ?? DEFAULT_AGENT_VERSION).slice(0, MAX_VERSION),
    description: (cardString(card?.description) ?? "").slice(0, MAX_DESCRIPTION),
  };
}

/** Text on one line, for a heading or list item. */
function oneLine(text: string): string {
  return text.replace(/\s+/g, " ").trim();
}

/** Angle brackets as entities: shown as written, never read as HTML (which is stripped). */
function noTags(text: string): string {
  return text.replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

/** A name shown as it is: Markdown's emphasis, code and link characters escaped. */
function literal(text: string): string {
  return noTags(oneLine(text).replace(/[\\`*_[\]#|]/g, (c) => `\\${c}`));
}

/** A URL in a code span and fence: backticks can't end them early. */
function codeSafe(url: string): string {
  return url.replace(/`/g, "");
}

/**
 * A starter landing page from what the listing shows: its name, description, the URL A2A
 * clients call and where they read the card, and the skills the Agent Card lists.
 */
export function agentLandingPageFromDetails(
  details: { displayName: string; description: string },
  skills: { name: string; description?: string }[],
  endpoint?: string,
  cardUrl?: string,
): string {
  const sections: string[] = [`# ${literal(details.displayName) || "Agent"}`];
  const description = noTags(details.description.trim());
  if (description) sections.push(description);
  if (endpoint) {
    const card = cardUrl ? ` Its Agent Card is at \`${codeSafe(cardUrl)}\`.` : "";
    sections.push(
      `## Connect\n\nCall this agent over A2A at its URL.${card}\n\n\`\`\`\n${codeSafe(endpoint)}\n\`\`\``,
    );
  }
  if (skills.length > 0) {
    const items = skills.map((skill) => {
      const name = literal(skill.name);
      const text = noTags(oneLine(skill.description ?? ""));
      return text ? `- **${name}**: ${text}` : `- **${name}**`;
    });
    sections.push(`## Skills\n\n${items.join("\n")}`);
  }
  return `${sections.join("\n\n")}\n`;
}
