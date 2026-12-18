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
import type { ModelDocument } from "@agent-management-platform/types";
import {
  emptyModelForm,
  modelFormFromDocument,
  modelGatewayConfigFromForm,
  modelSpecFromForm,
  toIdentifier,
  validateModelForm,
  withRoutingNames,
  type ModelFormValues,
  withRouter,
} from "./modelForm";
import { routingLabel, targetWeight, weightShares } from "./routing";
import { majorVersion, policyFromSelection, upsertSelection } from "./policies";

const filled = (): ModelFormValues => {
  const v = emptyModelForm();
  const [first] = v.targets;
  return {
    ...v,
    displayName: "Support Router",
    identifier: "support-router",
    modelName: "support-router",
    targets: [
      { ...first, provider: "openai-prod", name: "gpt-4o-mini", alias: "primary" },
      { key: "k2", provider: "anthropic-prod", name: "claude", alias: "" },
    ],
    router: "model-weighted-round-robin",
    weights: { [first.key]: "3", k2: "1" },
  };
};

describe("toIdentifier", () => {
  it("lowercases and hyphenates", () => {
    expect(toIdentifier("  Support Router v2! ")).toBe("support-router-v2");
  });
});

describe("validateModelForm", () => {
  it("accepts a complete form", () => {
    expect(validateModelForm(filled())).toEqual({});
  });
  it("flags missing fields, a bad version and the same provider model twice", () => {
    const v = filled();
    v.displayName = "";
    v.version = "1.0";
    v.targets[1] = { ...v.targets[1], provider: "openai-prod", name: "gpt-4o-mini" };
    const errors = validateModelForm(v);
    expect(errors.displayName).toBeDefined();
    expect(errors.version).toBeDefined();
    expect(errors["targets.1.name"]).toBe("This provider model is already a target.");
  });
  it("needs a weight above zero", () => {
    const v = filled();
    v.weights = { [v.targets[0].key]: "0", k2: "0" };
    expect(validateModelForm(v).weights).toBeDefined();
  });
  it("rejects weights and a suspend duration too large to stay a finite number", () => {
    const huge = "9".repeat(400);
    const v = filled();
    expect(validateModelForm({ ...v, weights: { ...v.weights, k2: huge } })["weights.1"]).toBe(
      "Enter a whole number.",
    );
    expect(validateModelForm({ ...v, suspendDuration: huge }).suspendDuration).toBeDefined();
    expect(validateModelForm({ ...v, suspendDuration: "30" }).suspendDuration).toBeUndefined();
    expect(validateModelForm({ ...v, weights: { ...v.weights, k2: "0" } })).toEqual({});
  });
  it("skips the identifier on edit", () => {
    const v = filled();
    v.identifier = "";
    expect(validateModelForm(v, { isEdit: true }).identifier).toBeUndefined();
  });
});

describe("routing defaults", () => {
  it("starts a new Model as round robin", () => {
    expect(emptyModelForm().router).toBe("model-round-robin");
    const v = { ...filled(), router: emptyModelForm().router };
    expect(modelSpecFromForm(v).routing).toEqual({
      policy: { name: "model-round-robin", version: "v1" },
      params: { models: [{ model: "primary" }, { model: "claude" }] },
    });
  });
  it("keeps a saved Model with several targets and no routing without routing", () => {
    const spec = { ...modelSpecFromForm(filled()), routing: undefined };
    const doc = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "support-router" },
      spec,
    } as ModelDocument;
    const back = modelFormFromDocument(doc);
    expect(back.routingAbsent).toBe(true);
    expect(modelSpecFromForm({ ...back, description: "edited" }).routing).toBeUndefined();
    expect(modelSpecFromForm(withRouter(back, "model-round-robin")).routing?.policy.name).toBe(
      "model-round-robin",
    );
  });
  it("does not mark a single-target or routed Model as having no routing", () => {
    const routed = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "support-router" },
      spec: modelSpecFromForm(filled()),
    } as ModelDocument;
    expect(modelFormFromDocument(routed).routingAbsent).toBe(false);
    const single = { ...routed, spec: { ...routed.spec, targets: [routed.spec.targets[0]] } };
    delete single.spec.routing;
    expect(modelFormFromDocument(single).routingAbsent).toBe(false);
  });
  it("keeps a custom router's params its own, whatever their shape", () => {
    const routed = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "support-router" },
      spec: {
        ...modelSpecFromForm(filled()),
        routing: {
          policy: { name: "model-failover", version: "v2" },
          params: { models: "auto", suspendDuration: 0 },
        },
      },
    } as unknown as ModelDocument;
    const back = modelFormFromDocument(routed);
    expect(back.routerParams).toEqual({ models: "auto", suspendDuration: 0 });
    expect(back.weights).toEqual({});
    expect(back.suspendDuration).toBe("");
    // Switching to a built-in router starts from no skip time and no weights.
    const rr = withRouter(back, "model-round-robin");
    expect(rr.suspendDuration).toBe("");
    expect(modelSpecFromForm(rr).routing?.params).not.toHaveProperty("suspendDuration");
  });
  it("gives each unweighted target a weight of 1 on a switch to weighted, keeping set ones", () => {
    const v = { ...filled(), router: "model-round-robin" as const, weights: { k2: "4" } };
    const next = withRouter(v, "model-weighted-round-robin");
    expect(next.weights).toEqual({ [v.targets[0].key]: "1", k2: "4" });
    expect(withRouter(next, "model-round-robin").router).toBe("model-round-robin");
  });
});

describe("any routing policy", () => {
  const doc = (routing: unknown) =>
    ({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "support-router" },
      spec: { ...modelSpecFromForm(filled()), routing },
    }) as ModelDocument;

  it("sends another router at its major with its own params, not the targets' weights", () => {
    const v = withRouter(filled(), "model-failover", {
      version: "v2",
      params: { defaultModel: "claude" },
    });
    expect(modelSpecFromForm({ ...v, suspendDuration: "30" }).routing).toEqual({
      policy: { name: "model-failover", version: "v2" },
      params: { defaultModel: "claude" },
    });
  });
  it("reads another router's params back, and drops them on a switch to a built-in router", () => {
    const back = modelFormFromDocument(
      doc({ policy: { name: "model-failover", version: "v2" }, params: { defaultModel: "claude" } }),
    );
    expect(back).toMatchObject({
      router: "model-failover",
      routerVersion: "v2",
      routerParams: { defaultModel: "claude" },
    });
    expect(modelSpecFromForm(back).routing?.params).toEqual({ defaultModel: "claude" });

    const builtIn = withRouter(back, "model-round-robin", { version: "v3", params: { x: 1 } });
    expect(modelSpecFromForm(builtIn).routing).toEqual({
      policy: { name: "model-round-robin", version: "v1" },
      params: { models: [{ model: "primary" }, { model: "claude" }] },
    });
  });
  it("leaves the skip time unchecked for a router that doesn't take it", () => {
    const v = withRouter(filled(), "model-failover", { version: "v1" });
    expect(validateModelForm({ ...v, suspendDuration: "soon" }).suspendDuration).toBeUndefined();
    expect(
      validateModelForm({ ...filled(), router: "model-round-robin", suspendDuration: "soon" })
        .suspendDuration,
    ).toBeDefined();
  });
});

describe("modelSpecFromForm", () => {
  it("builds weighted routing by alias", () => {
    const spec = modelSpecFromForm({ ...filled(), suspendDuration: "30" });
    expect(spec.routing).toEqual({
      policy: { name: "model-weighted-round-robin", version: "v1" },
      params: {
        models: [
          { model: "primary", weight: 3 },
          { model: "claude", weight: 1 },
        ],
        suspendDuration: 30,
      },
    });
    expect(spec).not.toHaveProperty("gateways");
    expect(spec).not.toHaveProperty("policies");
    expect(routingLabel(spec)).toBe("Weighted round robin");
    expect(targetWeight(spec, spec.targets[1])).toBe(1);
  });
  it("has no routing with one target", () => {
    const v = filled();
    v.targets = [v.targets[0]];
    const spec = modelSpecFromForm(v);
    expect(spec.routing).toBeUndefined();
    expect(routingLabel(spec)).toBe("Single target");
  });
  it("round-trips a document", () => {
    const doc = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "support-router" },
      spec: modelSpecFromForm(filled()),
    } as ModelDocument;
    const back = modelFormFromDocument(doc);
    expect(modelSpecFromForm(back)).toEqual(doc.spec);
  });
});

describe("modelGatewayConfigFromForm", () => {
  const policy = { name: "rl", version: "v1.0.2", settings: { a: 1 } };

  it("sends every policy, and the placement only when given", () => {
    const v = { ...filled(), policies: [policy] };
    const config = modelGatewayConfigFromForm(v);
    expect(config).toEqual({
      policies: [{ name: "rl", version: "v1", params: { a: 1 } }],
      faultPolicies: [],
    });
    expect(modelGatewayConfigFromForm(v, []).gateways).toEqual([]);
  });

  it("reads the policies back from a gateway config", () => {
    const doc = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "support-router" },
      spec: modelSpecFromForm(filled()),
    } as ModelDocument;
    const back = modelFormFromDocument(doc, { policies: [{ name: "rl", version: "v1" }] });
    expect(back.policies).toEqual([{ name: "rl", version: "v1", settings: undefined }]);
    expect(modelFormFromDocument(doc).policies).toEqual([]);
  });
});

describe("names the form leaves out", () => {
  it("sends the identifier as the model name on create and keeps a saved one", () => {
    const v = { ...filled(), modelName: "" };
    expect(modelSpecFromForm(v).modelName).toBe("support-router");
    expect(modelSpecFromForm({ ...v, modelName: "Support-Legacy" }).modelName).toBe(
      "Support-Legacy",
    );
  });

  it("names two targets with the same model after their providers", () => {
    const v = filled();
    v.targets = [
      { ...v.targets[0], alias: "" },
      { ...v.targets[1], provider: "azure-prod", name: "gpt-4o-mini" },
    ];
    expect(withRoutingNames(v.targets).map((t) => t.alias)).toEqual(["openai-prod", "azure-prod"]);
    expect(modelSpecFromForm(v).routing?.params?.models).toEqual([
      { model: "openai-prod", weight: 3 },
      { model: "azure-prod", weight: 1 },
    ]);
  });

  it("keeps a generated alias off a name another target keeps", () => {
    const targets = [
      { key: "a", provider: "a", name: "x", alias: "" },
      { key: "b", provider: "b", name: "x", alias: "" },
      { key: "c", provider: "c", name: "a", alias: "" },
    ];
    const named = withRoutingNames(targets);
    expect(named.map((t) => t.alias)).toEqual(["a-1", "b", ""]);
    const v: ModelFormValues = {
      ...filled(),
      targets,
      weights: { a: "3", b: "1", c: "2" },
    };
    const doc = {
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "support-router" },
      spec: modelSpecFromForm(v),
    } as ModelDocument;
    const back = modelFormFromDocument(doc);
    expect(back.targets.map((t) => back.weights[t.key])).toEqual(["3", "1", "2"]);
  });

  it("tries further suffixes until a generated alias is free", () => {
    const targets = [
      { key: "a", provider: "p", name: "x", alias: "" },
      { key: "b", provider: "p", name: "x", alias: "p-1" },
      { key: "c", provider: "q", name: "x", alias: "" },
      { key: "d", provider: "p", name: "p", alias: "" },
    ];
    // "p" is kept by the fourth target and "p-1" by the second.
    expect(withRoutingNames(targets).map((t) => t.alias)).toEqual(["p-2", "p-1", "q", ""]);
  });

  it("leaves targets with distinct model names unnamed", () => {
    const v = filled();
    v.targets = v.targets.map((t) => ({ ...t, alias: "" }));
    expect(modelSpecFromForm(v).targets.every((t) => !("alias" in t))).toBe(true);
  });
});

describe("routing and policies helpers", () => {
  it("computes shares", () => {
    expect(weightShares([6, 3, 1])).toEqual([60, 30, 10]);
    expect(weightShares([0, 0])).toEqual([0, 0]);
  });
  it("sends a policy's major version", () => {
    expect(majorVersion("v1.2.3")).toBe("v1");
    expect(majorVersion("0.3.1")).toBe("v0");
    expect(policyFromSelection({ name: "rl", version: "v1.0.2", settings: { a: 1 } })).toEqual({
      name: "rl",
      version: "v1",
      params: { a: 1 },
    });
  });
  it("replaces a saved policy edited in the picker", () => {
    const list = upsertSelection([{ name: "rl", version: "v1" }], {
      name: "rl",
      version: "v1.0.2",
    });
    expect(list).toEqual([{ name: "rl", version: "v1.0.2" }]);
  });
});
