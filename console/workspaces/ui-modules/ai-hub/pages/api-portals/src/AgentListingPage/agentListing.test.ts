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
  it("compares a deeply nested card without overflowing the stack", () => {
    const nest = (leaf: string) => {
      let v: unknown = leaf;
      for (let i = 0; i < 100_000; i++) v = { x: v };
      return { name: "Deep", nested: v };
    };
    expect(sameCard(nest("a"), nest("a"))).toBe(true);
    expect(sameCard(nest("a"), nest("b"))).toBe(false);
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
  it("cuts by character, never through an emoji", () => {
    const { displayName, version } = detailsFromCard({ name: "x".repeat(254) + "😀😀", version: "v😀".repeat(20) }, "f");
    expect(displayName).toBe("x".repeat(254) + "😀");
    // A cut by UTF-16 unit would leave half an emoji in the name, and only 20 characters in
    // the version.
    expect(version).toBe("v😀".repeat(15));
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
      "https://gw/a2a?q=`x`",
      "https://gw/a2a/card`.json",
    );
    expect(page).toContain("# Tri\\*age");
    expect(page).toContain("&lt;b&gt;Sorts&lt;/b&gt;");
    expect(page).toContain("Its Agent Card is at `https://gw/a2a/card%60.json`.");
    expect(page).toContain("```\nhttps://gw/a2a?q=%60x%60\n```");
    expect(page).toContain("- **Sort**: Sorts invoices");
  });
  it("copies no links or images from the card's text", () => {
    const page = agentLandingPageFromDetails(
      { displayName: "Triage", description: "See ![](https://x/p) and [a](https://y)." },
      [{ name: "Sort", description: "Uses [docs](https://y/d) \\[x](https://z)" }],
    );
    expect(page).toContain("See !\\[\\](https://x/p) and \\[a\\](https://y).");
    expect(page).toContain("- **Sort**: Uses \\[docs\\](https://y/d) \\\\\\[x\\](https://z)");
    // No "[" is left unescaped, so Markdown reads no link or image.
    expect(page).not.toMatch(/(^|[^\\])\[/m);
  });
  it("leaves out any URL that carries a user name or password", () => {
    const page = agentLandingPageFromDetails(
      { displayName: "Triage", description: "" },
      [],
      "https://gw/a2a",
      "https://user:secret@gw/a2a/card.json",
    );
    expect(page).not.toContain("secret");
    expect(page).not.toContain("Agent Card is at");
    expect(page).toContain("```\nhttps://gw/a2a\n```");
    // A production URL with credentials: no Connect section at all.
    expect(
      agentLandingPageFromDetails(
        { displayName: "Triage", description: "" },
        [],
        "https://token@gw/a2a",
        "https://gw/a2a/card.json",
      ),
    ).toBe("# Triage\n");
    // Not a URL the browser reads, but it looks like one with credentials.
    expect(
      agentLandingPageFromDetails(
        { displayName: "Triage", description: "" },
        [],
        "not a url://me:pw@x/a2a",
      ),
    ).toBe("# Triage\n");
  });

  it("leaves out what it doesn't know", () => {
    expect(agentLandingPageFromDetails({ displayName: "", description: "" }, [])).toBe("# Agent\n");
  });
});
