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
import type { MCPProxy, SubscriptionPlan } from "@agent-management-platform/types";
import {
  charCount,
  definitionFromProxy,
  listingBanner,
  listingPlanOptions,
  MAX_URL,
  toggleAllPlans,
  heldPlanIds,
  unpublishablePlans,
  sameDetails,
  sameDefinition,
  samePlanIds,
  toggleListingPlan,
  urlProblem,
  serverChanges,
  isNewEntrySet,
  syncDefinition,
  stableJSON,
  type ListingDetails,
} from "./listing";

describe("urlProblem", () => {
  it("takes empty and absolute http(s) URLs", () => {
    expect(urlProblem("")).toBeUndefined();
    expect(urlProblem("  ")).toBeUndefined();
    expect(urlProblem("https://api.example.com/mcp")).toBeUndefined();
    expect(urlProblem(" http://localhost:8080 ")).toBeUndefined();
  });

  it("refuses others", () => {
    for (const bad of [
      "/mcp",
      "api.example.com",
      "ftp://x.example.com",
      "javascript:alert(1)",
      "https://",
    ]) {
      expect(urlProblem(bad), bad).toBe("Enter a full URL, for example https://mcp.example.com");
    }
    expect(
      urlProblem(
        `https://example.com/${"a".repeat(MAX_URL)}`,
        MAX_URL,
      ),
    ).toBe(`Use at most ${MAX_URL} characters`);
  });
});

describe("sameDetails", () => {
  const base: ListingDetails = {
    displayName: "A",
    version: "v1",
    description: "",
    agentVisible: true,
    productionUrl: "",
    sandboxUrl: "",
  };
  it("sees a changed URL, not surrounding spaces", () => {
    expect(sameDetails(base, { ...base, sandboxUrl: " " })).toBe(true);
    expect(
      sameDetails(base, { ...base, productionUrl: "https://x.example.com" }),
    ).toBe(false);
    expect(
      sameDetails(base, { ...base, sandboxUrl: "https://x.example.com" }),
    ).toBe(false);
  });
});

const plan = (
  id: string,
  over: Partial<SubscriptionPlan> = {},
): SubscriptionPlan => ({
  id,
  displayName: id.toUpperCase(),
  conditions: [],
  status: "ACTIVE",
  deprecated: false,
  ...over,
});

describe("listing plans", () => {
  const orgPlans = [
    plan("gold"),
    plan("silver", { status: "INACTIVE" }),
    plan("bronze", { deprecated: true }),
    plan("other"),
  ];

  it("shows the server's plans, then the listing's others, with why one can't be offered", () => {
    const options = listingPlanOptions(
      orgPlans,
      ["gold", "silver"],
      ["bronze", "other", "gone"],
      [{ id: "gone", displayName: "Gone plan" }],
    );
    expect(
      options.map((o) => [o.id, o.displayName, o.usable, o.problem]),
    ).toEqual([
      ["gold", "GOLD", true, undefined],
      ["silver", "SILVER", false, "Inactive"],
      ["bronze", "BRONZE", false, "Deprecated"],
      ["other", "OTHER", false, "Not offered"],
      ["gone", "Gone plan", false, "Deleted"],
    ]);
    const picked = ["bronze", "other", "gold", "gone"];
    expect(heldPlanIds(options, picked, [])).toEqual(["gold"]);
    // Only a retired plan can be kept, not one the proxy dropped or one that is gone.
    expect(heldPlanIds(options, picked, ["other", "gone"])).toEqual(["gold"]);
  });

  it("drops a retired plan the proxy no longer offers, even one a published listing has", () => {
    const options = listingPlanOptions(orgPlans, [], ["silver", "bronze"]);
    expect(heldPlanIds(options, ["silver", "bronze"], ["silver", "bronze"])).toEqual([]);
  });

  it("names the ticked plans a publish would refuse", () => {
    const options = listingPlanOptions(orgPlans, ["gold", "silver", "bronze"], []);
    const picked = ["gold", "silver", "bronze"];
    expect(unpublishablePlans(options, picked, []).map((o) => o.id)).toEqual(["silver", "bronze"]);
    expect(unpublishablePlans(options, picked, ["silver", "bronze"]).map((o) => o.id)).toEqual(["bronze"]);
  });

  it("keeps a retired plan of a published listing until it is unticked", () => {
    const options = listingPlanOptions(orgPlans, ["gold", "silver", "bronze"], []);
    expect(heldPlanIds(options, ["gold", "silver", "bronze"], ["bronze"])).toEqual(["gold", "bronze"]);
    expect(heldPlanIds(options, ["gold"], ["bronze"])).toEqual(["gold"]);
  });

  it("refuses an expired plan, not one that expires later", () => {
    const options = listingPlanOptions(
      [
        plan("past", { expiryTime: "2020-01-01T00:00:00Z" }),
        plan("later", { expiryTime: "2999-01-01T00:00:00Z" }),
      ],
      ["past", "later"],
      [],
    );
    expect(options.map((o) => [o.id, o.usable, o.problem])).toEqual([
      ["past", false, "Expired"],
      ["later", true, undefined],
    ]);
  });

  it("doesn't call a plan deleted while the organization's plans aren't all known", () => {
    const options = listingPlanOptions([], ["gold"], ["gold", "old"], [], false);
    expect(options.map((o) => [o.id, o.usable, o.problem])).toEqual([
      ["gold", true, undefined],
      ["old", false, "Not offered"],
    ]);
  });

  it("compares and toggles", () => {
    expect(samePlanIds(["a", "b"], ["b", "a"])).toBe(true);
    expect(samePlanIds(["a"], ["a", "b"])).toBe(false);
    expect(toggleListingPlan(["a"], "b")).toEqual(["a", "b"]);
    expect(toggleListingPlan(["a", "b"], "a")).toEqual(["b"]);
  });
});

describe("API Control Plane parity helpers", () => {
  const rel = (iso: string) => `at ${iso}`;
  it("words the version banner as the API Control Plane", () => {
    const base = { deprecated: false, isDirty: false };
    expect(listingBanner("draft", base, rel)).toBeUndefined();
    expect(listingBanner("draft", { ...base, isDirty: true }, rel)).toEqual({ text: "", unsaved: true });
    expect(listingBanner("draft", { ...base, draftUpdatedAt: "t1" }, rel)).toEqual({
      text: "Edited at t1",
      unsaved: false,
    });
    expect(listingBanner("draft", { ...base, draftUpdatedAt: "t1", isDirty: true }, rel)).toEqual({
      text: "Edited at t1 ·",
      unsaved: true,
    });
    expect(listingBanner("published", { ...base, liveUpdatedAt: "t2" }, rel)?.text).toBe("Updated at t2");
    expect(
      listingBanner("published", { ...base, liveUpdatedAt: "t2", deprecated: true }, rel)?.text,
    ).toBe("Deprecated at t2");
    expect(listingBanner("draft", { ...base, draftUpdatedAt: "t1" }, () => "Just now")?.text).toBe(
      "Edited just now",
    );
  });

  it("selects every usable plan, or clears them all", () => {
    const options = [
      { id: "a", displayName: "A", usable: true },
      { id: "b", displayName: "B", usable: true },
      { id: "x", displayName: "X", usable: false },
    ];
    expect(toggleAllPlans(options, ["b"])).toEqual(["b", "a"]);
    expect(toggleAllPlans(options, ["a", "b"])).toEqual([]);
  });
});

describe("urlProblem", () => {
  it.each(["https:example.com", "https:///path", "https://example.com/%zz", "https://example.com/?a=b#%zz", "https://example.com/#?q=%zz", "ftp://example.com", "example.com"])(
    "refuses %s, as the service does",
    (url) => expect(urlProblem(url)).toMatch(/full URL/),
  );
  it.each(["https://example.com", "HTTP://localhost:8080/mcp", "https://example.com/a%20b", "https://example.com/?q=100%", "https://example.com/?q=100%#ok", ""])(
    "takes %s",
    (url) => expect(urlProblem(url)).toBeUndefined(),
  );
});

describe("text limits", () => {
  it("counts characters as the service does, an emoji being one", () => {
    const emoji = "https://example.com/" + "\u{1F600}".repeat(120);
    expect(charCount(emoji)).toBe(140);
    expect(urlProblem(emoji)).toBeUndefined();
    expect(urlProblem("https://example.com/" + "a".repeat(300))).toMatch(/at most/);
  });
});

describe("definitionFromProxy", () => {
  const tools = [{ name: "read_wiki" }, { name: "ask" }];
  it("takes the MCP server's capabilities from the first endpoint that has any", () => {
    const proxy = {
      endpoints: [{ capabilities: { tools: [] } }, { capabilities: { tools } }],
    } as unknown as MCPProxy;
    expect(definitionFromProxy(proxy)).toEqual({ tools, resources: [], prompts: [] });
  });
  it("skips what isn't an entry", () => {
    const proxy = { endpoints: [{ capabilities: { tools: [null, ...tools, "x"] } }] } as unknown as MCPProxy;
    expect(definitionFromProxy(proxy).tools).toEqual(tools);
  });
  it("offers nothing while the MCP server is unknown", () => {
    const none = { tools: [], resources: [], prompts: [] };
    expect(definitionFromProxy(undefined)).toEqual(none);
    expect(definitionFromProxy({ endpoints: [{}] } as unknown as MCPProxy)).toEqual(none);
  });
});

describe("syncing a listing with its MCP server", () => {
  const def = (...tools: Record<string, unknown>[]) => ({ tools, resources: [], prompts: [] });
  const ask = { name: "ask", description: "Ask" };
  const read = { name: "read_wiki", description: "Read" };
  const askV2 = { description: "Ask anything", name: "ask" };
  const search = { name: "search" };

  it("finds new, changed and removed entries against what was synced", () => {
    // Synced with ask + read_wiki; read_wiki left out on purpose; now ask changed,
    // read_wiki is gone and search is new.
    expect(serverChanges(def(ask), def(ask, read), def(askV2, search))).toEqual([
      { kind: "tools", name: "ask", change: "changed" },
      { kind: "tools", name: "search", change: "new" },
      { kind: "tools", name: "read_wiki", change: "removed" },
    ]);
  });

  it("sees no change when only the user left entries out, or keys are in another order", () => {
    const sorted = { description: "Read", name: "read_wiki" };
    expect(serverChanges(def(ask), def(ask, read), def(ask, sorted))).toEqual([]);
  });

  it("takes the server's changes, keeps what was left out out, and ticks new entries", () => {
    expect(syncDefinition(def(ask), def(ask, read), def(askV2, read, search))).toEqual(
      def(askV2, search),
    );
  });

  it("tells an entirely different set from a few changes", () => {
    expect(isNewEntrySet(def(ask, read), def(search))).toBe(true);
    expect(isNewEntrySet(def(ask, read), def(ask, search))).toBe(false);
    expect(isNewEntrySet(def(), def(search)), "nothing synced yet").toBe(false);
    expect(isNewEntrySet(def(ask), def()), "the server offers nothing").toBe(false);
  });
});

describe("sameDefinition, as the service returns it", () => {
  it("ignores the order of an entry's keys", () => {
    const one = { tools: [{ name: "ask", inputSchema: { type: "object", x: 1 } }] };
    const other = { tools: [{ inputSchema: { x: 1, type: "object" }, name: "ask" }] };
    expect(sameDefinition(one, other)).toBe(true);
  });
});

describe("resources, told apart by URI", () => {
  const a = { name: "readme", uri: "docs://a" };
  const b = { name: "readme", uri: "docs://b" };
  const resources = (...entries: Record<string, unknown>[]) => ({
    tools: [],
    resources: entries,
    prompts: [],
  });

  it("keeps two that share a name apart when syncing", () => {
    expect(serverChanges(resources(a), resources(a, b), resources(a, b))).toEqual([]);
    expect(serverChanges(resources(a), resources(a), resources(a, b))).toEqual([
      { kind: "resources", name: "readme", change: "new" },
    ]);
    expect(syncDefinition(resources(a), resources(a, b), resources(a, b)).resources).toEqual([a]);
  });

  it("names one without a name by its URI, as a listing needs names", () => {
    const proxy = { endpoints: [{ capabilities: { resources: [{ uri: "docs://a" }] } }] };
    expect(definitionFromProxy(proxy as never).resources).toEqual([
      { uri: "docs://a", name: "docs://a" },
    ]);
  });
});

describe("stableJSON", () => {
  // The recursive form it replaced: the output must stay the same, character for character.
  function recursive(value: unknown): string {
    if (Array.isArray(value)) return `[${value.map(recursive).join(",")}]`;
    if (value && typeof value === "object") {
      const entries = Object.entries(value as Record<string, unknown>)
        .filter(([, v]) => v !== undefined)
        .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
      return `{${entries.map(([k, v]) => `${JSON.stringify(k)}:${recursive(v)}`).join(",")}}`;
    }
    return JSON.stringify(value);
  }

  it.each([
    ["a primitive", "a\"b"],
    ["null", null],
    ["an empty object and array", { a: {}, b: [] }],
    ["unsorted keys at every level", { z: 1, a: { y: [3, { d: true, c: null }], b: "x" } }],
    ["undefined members", { a: undefined, b: [undefined, 1] }],
    ["nested arrays", [[1, [2, [3]]], "s"]],
  ])("writes %s as before", (_what, value) => {
    expect(stableJSON(value)).toBe(recursive(value));
  });

  it("handles content nested deeper than the call stack allows", () => {
    let deep: unknown = "leaf";
    for (let i = 0; i < 100_000; i++) deep = i % 2 ? { n: deep } : [deep];
    const text = stableJSON(deep);
    expect(text.startsWith("{\"n\":[{\"n\":[")).toBe(true);
    expect(text).toContain('"leaf"');
  });
});
