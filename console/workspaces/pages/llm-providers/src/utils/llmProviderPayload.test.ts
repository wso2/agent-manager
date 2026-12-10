/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { describe, expect, it } from "vitest";
import type { LLMProviderTemplateResponse } from "@agent-management-platform/types";
import type { AddLLMProviderFormValues } from "../subComponents/AddLLMProviderForm";
import { buildCreateLLMProviderRequest, mapLLMProviderTemplatesToCards } from "./llmProviderPayload";

const SPEC = "openapi: 3.0.0\ninfo: {title: Acme, version: '1'}\npaths: {}\n";

const template = (openapi?: string): LLMProviderTemplateResponse => ({
  uuid: "6f1c0c5e-2f7e-4d5b-9a0c-1a2b3c4d5e6f",
  id: "acme-llm",
  name: "Acme",
  openapi,
  createdAt: "2026-12-10T00:00:00Z",
  updatedAt: "2026-12-10T00:00:00Z",
});

const values = {
  templateId: "acme-llm",
  displayName: "Acme provider",
  version: "v1.0",
  context: "/acme",
  upstreamUrl: "https://inference.acme.example/v1",
  apiKey: "",
} as AddLLMProviderFormValues;

describe("buildCreateLLMProviderRequest", () => {
  it("copies the spec uploaded with the template into the provider", () => {
    const cards = mapLLMProviderTemplatesToCards([template(SPEC)]);
    expect(buildCreateLLMProviderRequest(values, [], cards).openapi).toBe(SPEC);
  });

  it("sends no spec when the template has none", () => {
    const cards = mapLLMProviderTemplatesToCards([template(undefined), template("  ")]);
    expect(buildCreateLLMProviderRequest(values, [], cards.slice(0, 1)).openapi).toBeUndefined();
    expect(buildCreateLLMProviderRequest(values, [], cards.slice(1)).openapi).toBeUndefined();
  });
});
