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

import { describe, expect, it } from "vitest";
import {
  agentLandingPageFromDetails,
  cardInterfaces,
  cardSkills,
  detailsFromCard,
  sameCard,
} from "./agentListing";

describe("sameCard", () => {
  it("ignores key order, at every level", () => {
    const one = { a: 1, b: { c: [1, { d: 2, e: 3 }] } };
    const other = { b: { c: [1, { e: 3, d: 2 }] }, a: 1 };
    expect(sameCard(one, other)).toBe(true);
    expect(sameCard({ a: 1 }, { a: 2 })).toBe(false);
    expect(sameCard({ s: [1, 2] }, { s: [2, 1] })).toBe(false);
  });
  it("treats two missing cards as the same, and one missing as different", () => {
    expect(sameCard(null, undefined)).toBe(true);
    expect(sameCard(null, { a: 1 })).toBe(false);
  });
});

describe("cardInterfaces", () => {
  it("reads an A2A 1.0 card's supported interfaces", () => {
    expect(
      cardInterfaces({
        supportedInterfaces: [{ url: " " }, { url: "https://a/v1", protocolBinding: "JSONRPC" }],
        url: "https://ignored",
      }),
    ).toEqual([{ url: "https://a/v1", binding: "JSONRPC" }]);
  });
  it("reads an A2A 0.x card's url and additional interfaces, once each", () => {
    expect(
      cardInterfaces({
        url: "https://a/v0",
        preferredTransport: "JSONRPC",
        additionalInterfaces: [
          { url: "https://a/v0", transport: "JSONRPC" },
          { url: "https://a/grpc", transport: "GRPC" },
        ],
      }),
    ).toEqual([
      { url: "https://a/v0", binding: "JSONRPC" },
      { url: "https://a/grpc", binding: "GRPC" },
    ]);
  });
  it("is empty for no card or a card without URLs", () => {
    expect(cardInterfaces(null)).toEqual([]);
    expect(cardInterfaces({ name: "x", supportedInterfaces: "nope" })).toEqual([]);
  });
});

describe("cardSkills", () => {
  it("reads skills defensively", () => {
    expect(cardSkills({ skills: [{ id: "a", tags: ["x", 1, ""] }, "junk", { name: "B" }] })).toEqual([
      { id: "a", name: "a", description: undefined, tags: ["x"] },
      { id: "skill-1", name: "B", description: undefined, tags: [] },
    ]);
  });
});

describe("detailsFromCard", () => {
  it("takes the card's name, version and description, cut to the listing's limits", () => {
    expect(detailsFromCard({ name: "x".repeat(300), version: " 2.0 ", description: "d" }, "fallback")).toEqual({
      displayName: "x".repeat(255),
      version: "2.0",
      description: "d",
    });
  });
  it("falls back to the agent's name and v1", () => {
    expect(detailsFromCard(null, "Triage")).toEqual({ displayName: "Triage", version: "v1", description: "" });
  });
});

describe("agentLandingPageFromDetails", () => {
  it("lists the name, how to connect and the skills, as text only", () => {
    const page = agentLandingPageFromDetails(
      { displayName: "Tri*age", description: "<b>Sorts</b>" },
      [{ name: "Sort", description: "Sorts\ninvoices" }],
      "https://gw/a2a",
      "https://gw/a2a/card`.json",
    );
    expect(page).toContain("# Tri\\*age");
    expect(page).toContain("&lt;b&gt;Sorts&lt;/b&gt;");
    expect(page).toContain("Its Agent Card is at `https://gw/a2a/card.json`.");
    expect(page).toContain("- **Sort**: Sorts invoices");
  });
  it("leaves out what it doesn't know", () => {
    expect(agentLandingPageFromDetails({ displayName: "", description: "" }, [])).toBe("# Agent\n");
  });
});
