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

import { screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  list: { data: undefined as unknown, isLoading: false, error: null as unknown },
  deleteProvider: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListLLMProviders: () => hoisted.list,
  useDeleteLLMProvider: () => ({ mutate: hoisted.deleteProvider }),
  useListLLMProviderTemplates: () => ({ data: { templates: [] } }),
}));

import { renderWithProviders } from "../__test__/renderWithProviders";
import { LLMProviderTable } from "./LLMProviderTable";

const provider = (n: number, extra: Record<string, unknown> = {}) => ({
  uuid: `uuid-${n}`,
  id: `provider-${n}`,
  name: `Provider ${n}`,
  template: "openai",
  createdAt: new Date().toISOString(),
  ...extra,
});

const renderTable = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<LLMProviderTable />, {
    route: "/org/:orgId/llm-providers/*",
    path: "/org/acme/llm-providers",
    access,
  });

const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;
const deleteButton = (name: string) =>
  within(row(name)).getByRole("button", { name: "Delete" });

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.list = {
    data: {
      providers: [
        provider(1),
        provider(2, { readOnly: true, gateways: ["gw-1"] }),
        provider(3, { readOnly: true, gateways: [] }),
      ],
    },
    isLoading: false,
    error: null,
  };
});

describe("LLMProviderTable", () => {
  it("shows the From gateway chip only on providers created on a gateway", () => {
    renderTable();
    expect(within(row("Provider 1")).queryByText("From gateway")).not.toBeInTheDocument();
    expect(within(row("Provider 2")).getByText("From gateway")).toBeInTheDocument();
    expect(within(row("Provider 3")).getByText("From gateway")).toBeInTheDocument();
  });

  it("disables Delete for an imported provider a gateway still runs", () => {
    renderTable();
    expect(deleteButton("Provider 2")).toBeDisabled();
  });

  it("keeps Delete enabled for an AMP-created provider and an imported one on no gateway", () => {
    renderTable();
    expect(deleteButton("Provider 1")).toBeEnabled();
    expect(deleteButton("Provider 3")).toBeEnabled();
  });
});
