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
import type { AgentModelConfigResponse, LLMRoutingConfig } from "@agent-management-platform/types";
import {
  buildConfigUpdateBody,
  buildEnvMappingsUpdate,
  generateDisplayName,
  isLLMConfigDirty,
  type LLMConfigDraft,
  validateResilienceByEnv,
  validateResilienceDuration,
} from "./llmConfigForm";

const ROUTING: LLMRoutingConfig = {
  strategy: "roundRobin",
  targets: [
    { providerName: "openai-prod", model: "gpt-4o" },
    { providerName: "anthropic-prod", model: "claude-sonnet-4-5" },
  ],
};

const policy = (name: string, params: Record<string, unknown> = {}) => ({
  name,
  version: "v1",
  paths: [{ path: "/*", methods: ["*"], params }],
});

/** A config with a provider in dev (one guardrail, a timeout) and in prod (a routing). */
const config = (over: Partial<AgentModelConfigResponse> = {}): AgentModelConfigResponse => ({
  uuid: "cfg-1",
  name: "my-config",
  agentId: "agent-1",
  type: "llm",
  organizationName: "org",
  projectName: "proj",
  createdAt: "",
  updatedAt: "",
  environmentVariables: [
    { key: "url", name: "LLM_URL" },
    { key: "apikey", name: "LLM_API_KEY" },
  ],
  envMappings: {
    dev: {
      environmentName: "dev",
      configuration: {
        providerName: "openai-prod",
        policies: [policy("pii", { mask: true })],
        resilience: { timeout: "30s" },
      },
    },
    prod: {
      environmentName: "prod",
      configuration: { providerName: "openai-prod", routing: ROUTING },
    },
  },
  ...over,
});

/** The draft the page seeds from config(): nothing edited yet. */
const seeded = (over: Partial<LLMConfigDraft> = {}): LLMConfigDraft => ({
  guardrailsByEnv: {
    dev: [{ name: "pii", version: "v1", settings: { mask: true } }],
    prod: [],
  },
  resilienceByEnv: {
    dev: { timeout: "30s", idleTimeout: "" },
    prod: { timeout: "", idleTimeout: "" },
  },
  envVarNames: { url: "LLM_URL", apikey: "LLM_API_KEY" },
  pendingProviderByEnv: {},
  routingByEnv: {},
  editedName: null,
  ...over,
});

const ENVS = [{ name: "dev" }, { name: "prod" }];
const PROVIDERS = [
  { uuid: "uuid-openai", id: "openai-prod" },
  { uuid: "uuid-anthropic", id: "anthropic-prod" },
];

describe("validateResilienceDuration", () => {
  it.each(["", "  ", "5s", "500ms", "1m", "2h", " 10s "])("accepts %j", (value) => {
    expect(validateResilienceDuration(value)).toBeNull();
  });

  it.each(["5", "5 s", "1d", "s", "-5s", "1.5s"])("rejects %j", (value) => {
    expect(validateResilienceDuration(value)).toBe("Enter a duration like 5s, 500ms, or 1m");
  });
});

describe("validateResilienceByEnv", () => {
  it("reports each environment's invalid fields", () => {
    expect(
      validateResilienceByEnv({
        dev: { timeout: "5", idleTimeout: "1m" },
        prod: { timeout: "", idleTimeout: "" },
      }),
    ).toEqual({
      hasError: true,
      errors: {
        dev: { timeout: "Enter a duration like 5s, 500ms, or 1m", idleTimeout: null },
        prod: { timeout: null, idleTimeout: null },
      },
    });
  });

  it("passes when every field is blank or a duration", () => {
    expect(validateResilienceByEnv({ dev: { timeout: "5s", idleTimeout: "" } }).hasError).toBe(
      false,
    );
  });
});

describe("generateDisplayName", () => {
  it("describes the API key and the URL", () => {
    expect(generateDisplayName("apikey")).toBe("API Key for authenticating with the LLM provider");
    expect(generateDisplayName("url")).toBe("Base URL of the LLM provider");
  });

  it("title-cases any other key", () => {
    expect(generateDisplayName("model")).toBe("Model");
    expect(generateDisplayName("deploymentName")).toBe("Deployment Name");
  });
});

describe("isLLMConfigDirty", () => {
  it("is clean before the config loads", () => {
    expect(isLLMConfigDirty(undefined, seeded({ editedName: "x" }))).toBe(false);
  });

  it("is clean while the draft matches the config", () => {
    expect(isLLMConfigDirty(config(), seeded())).toBe(false);
  });

  it("is dirty once a provider is picked", () => {
    expect(
      isLLMConfigDirty(config(), seeded({ pendingProviderByEnv: { dev: "uuid-anthropic" } })),
    ).toBe(true);
  });

  it("is dirty when the routing changes, not when it is set to what is saved", () => {
    expect(isLLMConfigDirty(config(), seeded({ routingByEnv: { prod: null } }))).toBe(true);
    expect(isLLMConfigDirty(config(), seeded({ routingByEnv: { prod: ROUTING } }))).toBe(false);
  });

  it("compares the name trimmed", () => {
    expect(isLLMConfigDirty(config(), seeded({ editedName: " my-config " }))).toBe(false);
    expect(isLLMConfigDirty(config(), seeded({ editedName: "renamed" }))).toBe(true);
  });

  it("is dirty when a variable is renamed", () => {
    expect(
      isLLMConfigDirty(
        config(),
        seeded({ envVarNames: { url: "OPENAI_BASE_URL", apikey: "LLM_API_KEY" } }),
      ),
    ).toBe(true);
  });

  it("is dirty when a guardrail is added, removed or reconfigured", () => {
    const pii = { name: "pii", version: "v1", settings: { mask: true } };
    const added = { dev: [pii, { name: "toxicity", version: "v1" }], prod: [] };
    const removed = { dev: [], prod: [] };
    const reconfigured = { dev: [{ ...pii, settings: { mask: false } }], prod: [] };
    expect(isLLMConfigDirty(config(), seeded({ guardrailsByEnv: added }))).toBe(true);
    expect(isLLMConfigDirty(config(), seeded({ guardrailsByEnv: removed }))).toBe(true);
    expect(isLLMConfigDirty(config(), seeded({ guardrailsByEnv: reconfigured }))).toBe(true);
  });

  it("compares the timeouts trimmed", () => {
    const resilience = (timeout: string) => ({
      dev: { timeout, idleTimeout: "" },
      prod: { timeout: "", idleTimeout: "" },
    });
    expect(isLLMConfigDirty(config(), seeded({ resilienceByEnv: resilience(" 30s ") }))).toBe(
      false,
    );
    expect(isLLMConfigDirty(config(), seeded({ resilienceByEnv: resilience("60s") }))).toBe(true);
  });
});

describe("buildEnvMappingsUpdate", () => {
  it("sends each environment's provider, guardrails and timeouts as edited", () => {
    expect(buildEnvMappingsUpdate(config(), ENVS, seeded(), PROVIDERS)).toEqual({
      dev: {
        providerName: "openai-prod",
        configuration: {
          policies: [policy("pii", { mask: true })],
          resilience: { timeout: "30s", idleTimeout: undefined },
        },
      },
      prod: {
        providerName: "openai-prod",
        configuration: { policies: undefined, resilience: undefined },
      },
    });
  });

  it("sends a picked provider by its handle, for an environment that had none too", () => {
    const envMappings = buildEnvMappingsUpdate(
      config(),
      [...ENVS, { name: "staging" }],
      seeded({ pendingProviderByEnv: { dev: "uuid-anthropic", staging: "uuid-openai" } }),
      PROVIDERS,
    );
    expect(envMappings.dev.providerName).toBe("anthropic-prod");
    expect(envMappings.staging).toEqual({
      providerName: "openai-prod",
      configuration: { policies: undefined, resilience: undefined },
    });
  });

  it("keeps the saved provider when the picked one is no longer in the catalog", () => {
    const envMappings = buildEnvMappingsUpdate(
      config(),
      ENVS,
      seeded({ pendingProviderByEnv: { dev: "uuid-gone" } }),
      PROVIDERS,
    );
    expect(envMappings.dev.providerName).toBe("openai-prod");
  });

  it("leaves out a deleted environment, which the backend keys by its UUID", () => {
    const withDeleted = config({
      envMappings: {
        ...config().envMappings,
        "3f6c1c1e-0000-4000-8000-000000000000": {
          environmentName: "3f6c1c1e-0000-4000-8000-000000000000",
          configuration: { providerName: "openai-prod" },
        },
      },
    });
    const envMappings = buildEnvMappingsUpdate(
      withDeleted,
      ENVS,
      seeded({ pendingProviderByEnv: { "3f6c1c1e-0000-4000-8000-000000000000": "uuid-openai" } }),
      PROVIDERS,
    );
    expect(Object.keys(envMappings)).toEqual(["dev", "prod"]);
  });

  it("leaves out an environment with neither a saved nor a picked provider", () => {
    const noProvider = config({
      envMappings: { dev: { environmentName: "dev", configuration: {} } },
    });
    expect(buildEnvMappingsUpdate(noProvider, ENVS, seeded(), PROVIDERS)).toEqual({});
  });

  it("omits blank timeouts so the gateway default applies, and trims the rest", () => {
    const envMappings = buildEnvMappingsUpdate(
      config(),
      ENVS,
      seeded({
        resilienceByEnv: {
          dev: { timeout: "  ", idleTimeout: "" },
          prod: { timeout: "", idleTimeout: " 2m " },
        },
      }),
      PROVIDERS,
    );
    expect(envMappings.dev.configuration.resilience).toBeUndefined();
    expect(envMappings.prod.configuration.resilience).toEqual({
      timeout: undefined,
      idleTimeout: "2m",
    });
  });

  it("keeps the saved guardrails and timeouts of an environment the page never loaded", () => {
    const envMappings = buildEnvMappingsUpdate(
      config(),
      ENVS,
      seeded({ guardrailsByEnv: {}, resilienceByEnv: {} }),
      PROVIDERS,
    );
    expect(envMappings.dev).toEqual({
      providerName: "openai-prod",
      configuration: {
        policies: [policy("pii", { mask: true })],
        resilience: { timeout: "30s", idleTimeout: undefined },
      },
    });
  });

  it("sends a routing turned off as null", () => {
    const envMappings = buildEnvMappingsUpdate(
      config(),
      ENVS,
      seeded({ routingByEnv: { prod: null } }),
      PROVIDERS,
    );
    expect(envMappings.prod.routing).toBeNull();
    expect("routing" in envMappings.dev).toBe(false);
  });

  it("sends an edited routing as the request shape, and an unchanged one not at all", () => {
    const weighted: LLMRoutingConfig = {
      strategy: "weighted",
      targets: [{ providerName: "openai-prod", model: " gpt-4o " }],
    };
    const edited = buildEnvMappingsUpdate(
      config(),
      ENVS,
      seeded({ routingByEnv: { prod: weighted } }),
      PROVIDERS,
    );
    expect(edited.prod.routing).toEqual({
      strategy: "weighted",
      suspendDuration: undefined,
      targets: [{ providerName: "openai-prod", model: "gpt-4o", weight: 1 }],
    });
    const unchanged = buildEnvMappingsUpdate(
      config(),
      ENVS,
      seeded({ routingByEnv: { prod: ROUTING } }),
      PROVIDERS,
    );
    expect("routing" in unchanged.prod).toBe(false);
  });
});

describe("buildConfigUpdateBody", () => {
  it("keeps the saved name unless a non-blank one is typed", () => {
    expect(buildConfigUpdateBody(config(), ENVS, seeded(), PROVIDERS).name).toBe("my-config");
    expect(
      buildConfigUpdateBody(config(), ENVS, seeded({ editedName: "  " }), PROVIDERS).name,
    ).toBe("my-config");
    expect(
      buildConfigUpdateBody(config(), ENVS, seeded({ editedName: " renamed " }), PROVIDERS).name,
    ).toBe("renamed");
  });

  it("sends the variable names trimmed, without blank ones", () => {
    const body = buildConfigUpdateBody(
      config(),
      ENVS,
      seeded({ envVarNames: { url: " BASE_URL ", apikey: " " } }),
      PROVIDERS,
    );
    expect(body.environmentVariables).toEqual([{ key: "url", name: "BASE_URL" }]);
  });

  it("sends no variables when there are none", () => {
    expect(
      buildConfigUpdateBody(config(), ENVS, seeded({ envVarNames: {} }), PROVIDERS)
        .environmentVariables,
    ).toBeUndefined();
  });

  it("carries the envMappings the builder makes", () => {
    const draft = seeded({ pendingProviderByEnv: { dev: "uuid-anthropic" } });
    expect(buildConfigUpdateBody(config(), ENVS, draft, PROVIDERS).envMappings).toEqual(
      buildEnvMappingsUpdate(config(), ENVS, draft, PROVIDERS),
    );
  });
});
