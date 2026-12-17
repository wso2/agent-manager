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

import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "./__test__/helpers";

// The default LLM query is disabled here, but a disabled query can still return
// cached data: the drawer must not read it in place of the caller's catalog.
vi.mock("@agent-management-platform/api-client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@agent-management-platform/api-client")>()),
  useLLMPoliciesCatalog: () => ({
    data: {
      count: 1,
      hubAvailable: true,
      availabilityScope: "deployed",
      availabilityKnown: true,
      data: [
        {
          name: "cached-llm-guardrail",
          version: "v1.0.0",
          displayName: "Cached LLM Guardrail",
          source: "hub",
          status: "installed",
          categories: [],
          parameters: { type: "object", properties: {} },
        },
      ],
    },
    isLoading: false,
    error: null,
  }),
  useTrack: () => ({ track: vi.fn() }),
}));
vi.mock(
  "../ConfirmationDialog/ConfirmationDialogProvider",
  () => ({ useConfirmationDialog: () => ({ addConfirmation: vi.fn() }) }),
);

import { PolicySelectorDrawer } from "./PolicySelectorDrawer";

describe("PolicySelectorDrawer with a caller-supplied catalog", () => {
  it("shows the caller's loading state, not cached LLM data", () => {
    renderWithProviders(
      <PolicySelectorDrawer
        open
        onClose={vi.fn()}
        onSubmit={vi.fn()}
        filterPolicies={(items) => items}
        isLoadingCatalog
        loadingLabel="Loading MCP policies..."
      />,
    );
    expect(screen.getByText("Loading MCP policies...")).toBeInTheDocument();
    expect(screen.queryByText("Cached LLM Guardrail")).not.toBeInTheDocument();
  });

  it("opens the read-only settings of a policy the caller's catalog lacks", () => {
    renderWithProviders(
      <PolicySelectorDrawer
        open
        onClose={vi.fn()}
        onSubmit={vi.fn()}
        filterPolicies={(items) => items}
        catalogData={{
          count: 0,
          hubAvailable: true,
          availabilityScope: "deployed",
          availabilityKnown: true,
          data: [],
        }}
        editPolicyKey="cached-llm-guardrail@v1.0.0"
        unavailablePolicy={{ name: "cached-llm-guardrail" }}
        existingSettings={{ blockedWord: "secret" }}
      />,
    );
    expect(screen.getByText(/not available on this gateway/i)).toBeInTheDocument();
    expect(screen.queryByDisplayValue("secret")).not.toBeInTheDocument();
  });
});
