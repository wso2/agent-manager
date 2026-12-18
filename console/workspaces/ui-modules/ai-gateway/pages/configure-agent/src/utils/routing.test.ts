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
import type { CatalogLLMProviderEntry, LLMRoutingConfig } from "@agent-management-platform/types";
import {
  addRoutingProvider,
  canBeRoutingPrimary,
  canBeRoutingTarget,
  routingForRequest,
  routingProblem,
  removeRoutingProvider,
  routedModelsByProvider,
  routingChanged,
  routingShares,
  sharesGateway,
  swapRoutingProviders,
} from "./routing";

const routing = (over: Partial<LLMRoutingConfig> = {}): LLMRoutingConfig => ({
  strategy: "roundRobin",
  targets: [
    { providerName: "openai", model: "gpt-4o" },
    { providerName: "anthropic", model: "claude-sonnet-4-5" },
  ],
  ...over,
});

describe("routing templates", () => {
  it("lets only OpenAI-compatible providers be the primary", () => {
    expect(canBeRoutingPrimary("openai")).toBe(true);
    expect(canBeRoutingPrimary("my-custom-template")).toBe(true);
    expect(canBeRoutingPrimary("anthropic")).toBe(false);
    expect(canBeRoutingPrimary("azure-openai")).toBe(false);
  });

  it("routes to translated providers but not to Azure OpenAI", () => {
    expect(canBeRoutingTarget("anthropic")).toBe(true);
    expect(canBeRoutingTarget("gemini")).toBe(true);
    expect(canBeRoutingTarget("azure-openai")).toBe(false);
  });
});

describe("routingProblem", () => {
  it("accepts a complete routing", () => {
    expect(routingProblem(routing())).toBeUndefined();
  });

  it.each([
    [routing({ targets: [] }), "at least one target"],
    [routing({ targets: [{ providerName: "openai", model: " " }] }), "Enter a model"],
    [routing({ targets: [{ providerName: "", model: "gpt-4o" }] }), "Choose a provider"],
    [routing({ targets: [{ providerName: "openai", model: "a" }, { providerName: "openai", model: "a " }] }), "twice"],
    [routing({ strategy: "weighted", targets: [{ providerName: "openai", model: "a", weight: 0 }] }), "weight"],
    [routing({ strategy: "weighted", targets: [{ providerName: "openai", model: "a", weight: 1001 }] }), "1 to 1000"],
    [routing({ suspendDuration: -1 }), "Suspend duration"],
    [
      routing({ targets: Array.from({ length: 21 }, (_, i) => ({ providerName: "openai", model: `m${i}` })) }),
      "at most 20 targets",
    ],
  ])("refuses %j", (r, message) => {
    expect(routingProblem(r)).toContain(message);
  });

  it("accepts the largest weight", () => {
    expect(
      routingProblem(routing({ strategy: "weighted", targets: [{ providerName: "openai", model: "a", weight: 1000 }] })),
    ).toBeUndefined();
  });
});

describe("routingForRequest", () => {
  it("drops weights from a round robin and trims models", () => {
    const out = routingForRequest(routing({
      targets: [{ providerName: "openai", model: " gpt-4o ", weight: 5 }],
    }));
    expect(out.targets).toEqual([{ providerName: "openai", model: "gpt-4o" }]);
  });

  it("defaults a weighted target's weight to 1", () => {
    const out = routingForRequest(routing({ strategy: "weighted" }));
    expect(out.targets.map((t) => t.weight)).toEqual([1, 1]);
  });
});

describe("routingShares", () => {
  it("splits evenly in a round robin", () => {
    expect(routingShares(routing())).toEqual([50, 50]);
  });

  it("follows the weights when weighted", () => {
    expect(routingShares(routing({
      strategy: "weighted",
      targets: [
        { providerName: "openai", model: "a", weight: 3 },
        { providerName: "anthropic", model: "b", weight: 1 },
      ],
    }))).toEqual([75, 25]);
  });
});

describe("routedModelsByProvider", () => {
  it("groups each provider's models with their shares, in first-seen order", () => {
    const byProvider = routedModelsByProvider(
      routing({
        strategy: "weighted",
        targets: [
          { providerName: "openai", model: "gpt-4o", weight: 2 },
          { providerName: "anthropic", model: "claude-sonnet-4-5", weight: 1 },
          { providerName: "openai", model: "gpt-4o-mini", weight: 1 },
        ],
      }),
    );
    expect([...byProvider.keys()]).toEqual(["openai", "anthropic"]);
    expect(byProvider.get("openai")).toEqual([
      { model: "gpt-4o", share: 50 },
      { model: "gpt-4o-mini", share: 25 },
    ]);
    expect(byProvider.get("anthropic")).toEqual([{ model: "claude-sonnet-4-5", share: 25 }]);
  });
});

describe("swapRoutingProviders", () => {
  it("leaves a provider whose handle names an inherited property alone", () => {
    const swapped = swapRoutingProviders(
      routing({
        targets: [
          { providerName: "constructor", model: "a" },
          { providerName: "anthropic", model: "b" },
        ],
      }),
      { anthropic: "anthropic-eu" },
    );
    expect(swapped.targets.map((t) => t.providerName)).toEqual(["constructor", "anthropic-eu"]);
  });

  it("moves a provider's targets to its replacement and keeps models and weights", () => {
    const swapped = swapRoutingProviders(
      routing({
        strategy: "weighted",
        targets: [
          { providerName: "openai", model: "gpt-4o", weight: 3 },
          { providerName: "anthropic", model: "claude-sonnet-4-5", weight: 1 },
        ],
      }),
      { anthropic: "anthropic-eu" },
    );
    expect(swapped.targets).toEqual([
      { providerName: "openai", model: "gpt-4o", weight: 3 },
      { providerName: "anthropic-eu", model: "claude-sonnet-4-5", weight: 1 },
    ]);
  });

  it("clears the moved targets' models when the new provider serves other models", () => {
    const swapped = swapRoutingProviders(routing(), { anthropic: "gemini" }, true);
    expect(swapped.targets).toEqual([
      { providerName: "openai", model: "gpt-4o" },
      { providerName: "gemini", model: "" },
    ]);
  });

  it("returns the routing itself when nothing is swapped", () => {
    const r = routing();
    expect(swapRoutingProviders(r, {})).toBe(r);
  });
});

describe("routingChanged", () => {
  it("ignores what the service would drop", () => {
    const saved = routing({ suspendDuration: 30 });
    const edited = routing({
      suspendDuration: 30,
      targets: [
        { providerName: "openai", model: " gpt-4o ", weight: 5 },
        { providerName: "anthropic", model: "claude-sonnet-4-5" },
      ],
    });
    expect(routingChanged(saved, edited)).toBe(false);
  });

  it("sees a changed target, and routing turned on or off", () => {
    const saved = routing();
    expect(
      routingChanged(saved, routing({ targets: [{ providerName: "openai", model: "gpt-4o" }] })),
    ).toBe(true);
    expect(routingChanged(saved, null)).toBe(true);
    expect(routingChanged(undefined, saved)).toBe(true);
    expect(routingChanged(undefined, null)).toBe(false);
  });
});

describe("removeRoutingProvider", () => {
  it("drops every target of the provider", () => {
    expect(removeRoutingProvider(routing(), "anthropic")?.targets).toEqual([
      { providerName: "openai", model: "gpt-4o" },
    ]);
  });

  it("turns routing off when no target is left", () => {
    const r = routing({ targets: [{ providerName: "anthropic", model: "claude-sonnet-4-5" }] });
    expect(removeRoutingProvider(r, "anthropic")).toBeNull();
  });
});

describe("addRoutingProvider", () => {
  it("adds a target on the provider, its model to choose", () => {
    const { targets } = addRoutingProvider(routing(), "openai", "gemini");
    expect(targets[targets.length - 1]).toEqual({
      providerName: "gemini",
      model: "",
      weight: 1,
    });
  });

  it("starts routing with the primary and the provider when it is off", () => {
    expect(addRoutingProvider(null, "openai", "gemini")).toEqual({
      strategy: "roundRobin",
      suspendDuration: 30,
      targets: [
        { providerName: "openai", model: "", weight: 1 },
        { providerName: "gemini", model: "", weight: 1 },
      ],
    });
  });
});

describe("sharesGateway", () => {
  const entry = (deployments: Array<[string, string]>) =>
    ({
      deployments: deployments.map(([environmentName, gatewayId]) => ({
        environmentName,
        gatewayId,
        gatewayName: gatewayId,
        status: "deployed",
      })),
    }) as CatalogLLMProviderEntry;
  const inDev = (name?: string) => name === "dev";

  it("is true for a provider on a gateway the primary uses in the environment", () => {
    expect(sharesGateway(entry([["dev", "g1"]]), entry([["dev", "g1"], ["dev", "g2"]]), inDev)).toBe(true);
  });

  it("is false for a provider only on another gateway, or on that gateway in another environment", () => {
    const primary = entry([["dev", "g1"], ["prod", "g2"]]);
    expect(sharesGateway(primary, entry([["dev", "g2"]]), inDev)).toBe(false);
    expect(sharesGateway(primary, entry([["prod", "g1"]]), inDev)).toBe(false);
  });
});
