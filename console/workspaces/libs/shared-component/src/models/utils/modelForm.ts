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

// The Model create/edit form's values, their validation, and the spec they become.

import type { PolicySelection } from "../../components/PolicyListSection/PolicyListSection";
import {
  RESERVED_MODEL_ENDPOINT,
  type ModelDocument,
  type ModelGatewayConfig,
  type ModelRouting,
  type ModelRoutingPolicyName,
  type ModelSpec,
} from "@agent-management-platform/types";
import { policyFromSelection, selectionFromPolicy } from "./policies";
import {
  BUILT_IN_ROUTER_VERSION,
  isBuiltInRouter,
  ROUND_ROBIN_ROUTER,
  targetRef,
  WEIGHTED_ROUTER,
} from "./routing";

// Limits from the API's ModelSpec / ModelTarget schemas.
export const DISPLAY_NAME_MAX = 100;
export const IDENTIFIER_MAX = 50;
export const MODEL_NAME_MAX = 256;
export const DESCRIPTION_MAX = 512;
export const TARGET_NAME_MAX = 256;
export const ALIAS_MAX = 100;

export const DISPLAY_NAME_PATTERN = /^[a-zA-Z0-9\-_. ]+$/;
export const IDENTIFIER_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
export const VERSION_PATTERN = /^v\d+\.\d+$/;

export interface TargetFormValue {
  /** Local key for React lists and weights; never sent. */
  key: string;
  provider: string;
  name: string;
  alias: string;
}

export interface ModelFormValues {
  displayName: string;
  /** metadata.name; fixed after create. */
  identifier: string;
  /**
   * What clients send in the model field. Optional on create, where empty sends the
   * identifier; an existing one keeps the name it was saved with.
   */
  modelName: string;
  version: string;
  description: string;
  targets: TargetFormValue[];
  router: ModelRoutingPolicyName;
  /** The router's major version; a built-in router is always at v1. */
  routerVersion?: string;
  /**
   * Params of a router other than the built-in ones, as set in the routing drawer and sent
   * as they are. The built-in routers' params are built from the targets, weights and
   * suspendDuration instead.
   */
  routerParams?: Record<string, unknown>;
  /**
   * Set when a stored Model with several targets has no routing (default target only): its
   * spec keeps no routing until the user picks a router or changes a routing setting.
   */
  routingAbsent?: boolean;
  /** Weight per target key, as typed. */
  weights: Record<string, string>;
  /** Seconds, as typed; empty leaves it out. */
  suspendDuration: string;
  endpoints: string[];
  /** The AI Gateway's: sent to the Model's gateway config, not the Model. */
  policies: PolicySelection[];
  faultPolicies: PolicySelection[];
}

export type ModelFormErrors = Partial<Record<string, string>>;

let keySeq = 0;
export const newTargetKey = () => `t${++keySeq}`;

export const emptyTarget = (): TargetFormValue => ({
  key: newTargetKey(),
  provider: "",
  name: "",
  alias: "",
});

export function emptyModelForm(): ModelFormValues {
  return {
    displayName: "",
    identifier: "",
    modelName: "",
    version: "v1.0",
    description: "",
    targets: [emptyTarget()],
    router: ROUND_ROBIN_ROUTER,
    weights: {},
    suspendDuration: "",
    endpoints: [RESERVED_MODEL_ENDPOINT],
    policies: [],
    faultPolicies: [],
  };
}

/** "Support Router" → "support-router". */
export function toIdentifier(displayName: string): string {
  return displayName
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, IDENTIFIER_MAX)
    .replace(/-+$/g, "");
}

/** The form for a stored Model; `config` (its gateway config) fills the policies. */
export function modelFormFromDocument(
  doc: ModelDocument,
  config?: ModelGatewayConfig,
): ModelFormValues {
  const { spec } = doc;
  const targets = spec.targets.map((t) => ({
    key: newTargetKey(),
    provider: t.provider,
    name: t.name,
    alias: t.alias ?? "",
  }));
  // Only a built-in router's params are weights and a skip time; any other router's params are its
  // own, whatever their shape, and stay in routerParams.
  const builtIn = isBuiltInRouter(spec.routing?.policy.name ?? ROUND_ROBIN_ROUTER);
  const params = builtIn ? spec.routing?.params : undefined;
  const weights: Record<string, string> = {};
  const routed = Array.isArray(params?.models) ? params.models : [];
  targets.forEach((t) => {
    const entry = routed.find((m) => m?.model === targetRef(t));
    if (typeof entry?.weight === "number") weights[t.key] = String(entry.weight);
  });
  const suspend = params?.suspendDuration;
  return {
    displayName: spec.displayName,
    identifier: doc.metadata.name,
    modelName: spec.modelName,
    version: spec.version,
    description: spec.description ?? "",
    targets: targets.length ? targets : [emptyTarget()],
    router: spec.routing?.policy.name ?? ROUND_ROBIN_ROUTER,
    routerVersion: spec.routing?.policy.version ?? BUILT_IN_ROUTER_VERSION,
    routerParams: builtIn ? {} : { ...(spec.routing?.params ?? {}) },
    routingAbsent: !spec.routing && spec.targets.length > 1,
    weights,
    suspendDuration: typeof suspend === "number" ? String(suspend) : "",
    endpoints: spec.endpoints?.length ? [...spec.endpoints] : [RESERVED_MODEL_ENDPOINT],
    policies: (config?.policies ?? []).map(selectionFromPolicy),
    faultPolicies: (config?.faultPolicies ?? []).map(selectionFromPolicy),
  };
}

// Digits only, and small enough to stay an exact number once converted (not Infinity).
const isWholeNumber = (value: string) =>
  /^\d+$/.test(value.trim()) && Number.isSafeInteger(Number(value.trim()));

/**
 * True once every required field has a value: name, identifier (on create), version, a provider
 * and model name on each target, a weight per target under weighted routing, and an endpoint.
 * Format checks stay with validateModelForm.
 */
export function hasRequiredModelFields(
  values: ModelFormValues,
  { isEdit = false }: { isEdit?: boolean } = {},
): boolean {
  const weighted = values.targets.length > 1 && values.router === WEIGHTED_ROUTER;
  return (
    Boolean(values.displayName.trim()) &&
    (isEdit || Boolean(values.identifier.trim())) &&
    Boolean(values.version.trim()) &&
    values.targets.length > 0 &&
    values.targets.every((t) => Boolean(t.provider) && Boolean(t.name.trim())) &&
    (!weighted || values.targets.every((t) => Boolean((values.weights[t.key] ?? "").trim()))) &&
    values.endpoints.length > 0
  );
}

export function validateModelForm(
  values: ModelFormValues,
  { isEdit = false }: { isEdit?: boolean } = {},
): ModelFormErrors {
  const errors: ModelFormErrors = {};
  const displayName = values.displayName.trim();
  if (!displayName) errors.displayName = "Enter a name.";
  else if (!DISPLAY_NAME_PATTERN.test(displayName)) {
    errors.displayName = "Use letters, numbers, spaces, hyphens, underscores and dots.";
  }
  if (!isEdit) {
    const id = values.identifier.trim();
    if (!id) errors.identifier = "Enter an identifier.";
    else if (!IDENTIFIER_PATTERN.test(id)) {
      errors.identifier =
        "Use lowercase letters, numbers and hyphens; start and end with a letter or number.";
    }
  }
  if (values.modelName.trim().length > MODEL_NAME_MAX) {
    errors.modelName = `Use at most ${MODEL_NAME_MAX} characters.`;
  }
  if (!VERSION_PATTERN.test(values.version.trim())) {
    errors.version = "Use the form v1.0.";
  }

  const seen = new Set<string>();
  values.targets.forEach((t, i) => {
    if (!t.provider) errors[`targets.${i}.provider`] = "Choose an LLM provider.";
    if (!t.name.trim()) errors[`targets.${i}.name`] = "Enter the model name the provider knows.";
    const pair = `${t.provider}\u0000${t.name.trim()}`;
    if (t.provider && t.name.trim()) {
      if (seen.has(pair)) errors[`targets.${i}.name`] = "This provider model is already a target.";
      seen.add(pair);
    }
  });
  if (!values.targets.length) errors.targets = "Add at least one target.";

  if (values.targets.length > 1) {
    if (values.router === WEIGHTED_ROUTER) {
      let total = 0;
      values.targets.forEach((t, i) => {
        const raw = values.weights[t.key] ?? "";
        if (!isWholeNumber(raw)) errors[`weights.${i}`] = "Enter a whole number.";
        else total += Number(raw);
      });
      if (total === 0 && !Object.keys(errors).some((k) => k.startsWith("weights."))) {
        errors.weights = "Give at least one target a weight above 0.";
      }
    }
    const suspend = isBuiltInRouter(values.router) ? values.suspendDuration.trim() : "";
    if (suspend && (!isWholeNumber(suspend) || Number(suspend) <= 0)) {
      errors.suspendDuration = "Enter a number of seconds above 0, or leave it empty.";
    }
  }

  if (!values.endpoints.length) errors.endpoints = "Serve the model on at least one endpoint.";
  return errors;
}

/**
 * Targets with the alias routing names them by. The form shows no alias: a target
 * keeps the one it was saved with, and one whose model name another target also
 * uses is named after its provider (or "<provider>-<n>" if that is taken too).
 */
export function withRoutingNames(targets: TargetFormValue[]): TargetFormValue[] {
  const count = new Map<string, number>();
  targets.forEach((t) => {
    const ref = targetRef(t);
    count.set(ref, (count.get(ref) ?? 0) + 1);
  });
  const renamed = (t: TargetFormValue) => !t.alias.trim() && (count.get(targetRef(t)) ?? 0) > 1;
  // Every name a target keeps is taken, so a generated alias can't route to another target.
  const used = new Set(targets.filter((t) => !renamed(t)).map(targetRef));
  return targets.map((t, i) => {
    if (!renamed(t)) return t;
    const base =
      t.provider.replace(/[^a-zA-Z0-9\-_]/g, "-").slice(0, ALIAS_MAX) || `target-${i + 1}`;
    let alias = base;
    for (let n = i + 1; used.has(alias); n++) {
      const suffix = `-${n}`;
      alias = `${base.slice(0, ALIAS_MAX - suffix.length)}${suffix}`;
    }
    used.add(alias);
    return { ...t, alias };
  });
}

/**
 * Switches the router. A built-in router is named at v1 and takes no params of its own; a switch
 * to weighted gives each target without a weight a weight of 1. Any other router keeps the
 * version and params it was picked with.
 */
export function withRouter(
  values: ModelFormValues,
  router: ModelRoutingPolicyName,
  { version, params }: { version?: string; params?: Record<string, unknown> } = {},
): ModelFormValues {
  if (!isBuiltInRouter(router)) {
    return {
      ...values,
      router,
      routerVersion: version ?? BUILT_IN_ROUTER_VERSION,
      routerParams: { ...(params ?? {}) },
      routingAbsent: false,
    };
  }
  const base = {
    ...values,
    router,
    routerVersion: BUILT_IN_ROUTER_VERSION,
    routerParams: {},
    routingAbsent: false,
  };
  if (router !== WEIGHTED_ROUTER) return base;
  const weights = { ...values.weights };
  values.targets.forEach((t) => {
    if (!(weights[t.key] ?? "").trim()) weights[t.key] = "1";
  });
  return { ...base, weights };
}

export function routingFromForm(values: ModelFormValues): ModelRouting | undefined {
  if (values.targets.length < 2 || values.routingAbsent) return undefined;
  if (!isBuiltInRouter(values.router)) {
    return {
      policy: { name: values.router, version: values.routerVersion ?? BUILT_IN_ROUTER_VERSION },
      params: { ...(values.routerParams ?? {}) },
    };
  }
  const targets = withRoutingNames(values.targets);
  const weighted = values.router === WEIGHTED_ROUTER;
  const suspend = values.suspendDuration.trim();
  return {
    policy: { name: values.router, version: BUILT_IN_ROUTER_VERSION },
    params: {
      models: targets.map((t) =>
        weighted
          ? { model: targetRef(t), weight: Number(values.weights[t.key] ?? 0) }
          : { model: targetRef(t) },
      ),
      ...(suspend ? { suspendDuration: Number(suspend) } : {}),
    },
  };
}

/** The core spec the form describes (no gateway settings). */
export function modelSpecFromForm(values: ModelFormValues): ModelSpec {
  const description = values.description.trim();
  const routing = routingFromForm(values);
  return {
    displayName: values.displayName.trim(),
    ...(description ? { description } : {}),
    version: values.version.trim(),
    modelName: values.modelName.trim() || values.identifier.trim(),
    endpoints: [...values.endpoints],
    targets: withRoutingNames(values.targets).map((t) => {
      const alias = t.alias.trim();
      return { provider: t.provider, name: t.name.trim(), ...(alias ? { alias } : {}) };
    }),
    ...(routing ? { routing } : {}),
  };
}

/**
 * The gateway config the form describes: the policies, which a PUT replaces, and `gateways`
 * (handles) only when the placement changes, as an absent list keeps it.
 */
export function modelGatewayConfigFromForm(
  values: ModelFormValues,
  gateways?: string[],
): ModelGatewayConfig {
  return {
    policies: values.policies.map(policyFromSelection),
    faultPolicies: values.faultPolicies.map(policyFromSelection),
    ...(gateways ? { gateways } : {}),
  };
}

/** The form's values without the local target keys, for comparing two states. */
export function comparableModelForm(values: ModelFormValues): unknown {
  return {
    ...values,
    targets: values.targets.map(({ provider, name, alias }) => ({ provider, name, alias })),
    weights: values.targets.map((t) => values.weights[t.key] ?? ""),
  };
}
