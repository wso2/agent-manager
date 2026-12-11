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

import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  provider: { data: undefined as undefined | { id: string; name: string } },
  lookup: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetLLMProvider: (params: unknown) => {
    hoisted.lookup(params);
    return hoisted.provider;
  },
}));
vi.mock("./OverviewCostPanels", () => ({
  LLMProviderCostSection: (p: { orgId: string; providerId: string; providerName?: string }) => (
    <div data-testid="section">
      {p.orgId} {p.providerId} {p.providerName}
    </div>
  ),
}));

import { LLMProviderCostPanel } from "./LLMProviderCostPanel";

const uuid = "3f2c1a9e-0000-4000-8000-000000000001";

beforeEach(() => {
  hoisted.provider = { data: undefined };
  hoisted.lookup.mockClear();
});

describe("LLMProviderCostPanel", () => {
  it("shows the cost under the provider's handle, though the page is addressed by its UUID", () => {
    hoisted.provider = { data: { id: "openai-prod", name: "OpenAI Prod" } };
    render(<LLMProviderCostPanel orgName="acme" providerId={uuid} />);
    expect(hoisted.lookup).toHaveBeenCalledWith({ orgName: "acme", providerId: uuid });
    expect(screen.getByTestId("section")).toHaveTextContent("acme openai-prod OpenAI Prod");
  });

  it("labels the section with the handle when the provider has no name", () => {
    hoisted.provider = { data: { id: "openai-prod", name: "" } };
    render(<LLMProviderCostPanel orgName="acme" providerId="openai-prod" />);
    expect(screen.getByTestId("section")).toHaveTextContent("acme openai-prod openai-prod");
  });

  it("shows nothing until the provider has loaded", () => {
    render(<LLMProviderCostPanel orgName="acme" providerId={uuid} />);
    expect(screen.queryByTestId("section")).toBeNull();
  });
});
