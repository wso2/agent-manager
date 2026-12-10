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

import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import type { AgentModelConfigListItem } from "@agent-management-platform/types";

vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useConfirmationDialog: () => ({ addConfirmation: vi.fn() }),
}));

import { AgentConfigTableSection, configTypeLabel } from "./AgentConfigTableSection";

const item = (name: string, configuration: Record<string, string>): AgentModelConfigListItem => ({
  uuid: name,
  name,
  agentId: "a",
  type: "llm",
  organizationName: "o",
  projectName: "p",
  createdAt: "",
  envMappings: { default: { environmentName: "default", configuration } },
} as unknown as AgentModelConfigListItem);

const model = item("support-llm", { modelName: "support-router", endpointName: "openai" });
const provider = item("openai-direct", { providerName: "openai-prod" });

const labels = {
  title: "Model configurations",
  addButtonLabel: "Add model configuration",
  searchPlaceholder: "Search",
  emptyTitle: "None",
  emptyDescription: "None",
  errorTitle: "Error",
  errorFallback: "Error",
  searchEmptyTitle: "None",
  searchEmptyDescription: "None",
  removeTitle: "Remove",
  removeTooltip: "Remove",
  removeConfirmation: () => "Remove?",
  removeAriaLabel: (c: AgentModelConfigListItem) => `Remove ${c.name}`,
};

const renderTable = (showType: boolean) =>
  render(
    <FeatureManagementProvider featureAccess={{}}>
      <MemoryRouter>
        <AgentConfigTableSection
          configs={[model, provider]}
          isLoading={false}
          error={null}
          labels={labels}
          addPath="/add"
          getViewPath={(id) => `/view/${id}`}
          onRemove={vi.fn()}
          showType={showType}
        />
      </MemoryRouter>
    </FeatureManagementProvider>,
  );

describe("AgentConfigTableSection · Type column", () => {
  it("names what each configuration binds", () => {
    expect(configTypeLabel(model)).toBe("Model");
    expect(configTypeLabel(provider)).toBe("LLM provider");
  });

  it("shows Type next to Name on the LLM tab, without the model name", () => {
    renderTable(true);
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers.slice(0, 2)).toEqual(["Name", "Type"]);
    const rows = screen.getAllByRole("row");
    const modelRow = rows.find((r) => within(r).queryByText("support-llm"))!;
    const providerRow = rows.find((r) => within(r).queryByText("openai-direct"))!;
    expect(within(modelRow).getByText("Model")).toBeInTheDocument();
    expect(within(providerRow).getByText("LLM provider")).toBeInTheDocument();
    expect(screen.queryByText(/Model · /)).not.toBeInTheDocument();
  });

  it("has no Type column unless asked, as on the MCP tab", () => {
    renderTable(false);
    expect(screen.queryByRole("columnheader", { name: "Type" })).not.toBeInTheDocument();
  });
});
