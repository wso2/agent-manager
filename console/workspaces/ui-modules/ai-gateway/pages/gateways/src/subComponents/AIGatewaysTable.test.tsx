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

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import {
  FeatureManagementProvider,
  type FeatureFlags,
} from "@agent-management-platform/feature-management";
import { AIGatewaysTable } from "./AIGatewaysTable";

const gateway = (uuid: string, hosting: "MANAGED" | "SELF_HOSTED") => ({
  uuid,
  name: uuid,
  displayName: `Gateway ${uuid}`,
  hosting,
  status: "ACTIVE",
  gatewayType: "AI",
  updatedAt: new Date().toISOString(),
  environments: [],
});

const hoisted = vi.hoisted(() => ({
  deleteGateway: vi.fn(),
  addConfirmation: vi.fn(),
  gateways: [] as ReturnType<typeof gateway>[],
}));

vi.mock("@agent-management-platform/api-client", () => {
  return {
    useListGateways: () => ({
      data: { gateways: hoisted.gateways },
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    }),
    useListEnvironments: () => ({ data: [], isLoading: false, error: null }),
    useDeleteGateway: () => ({ mutateAsync: hoisted.deleteGateway }),
    useTrack: () => ({ track: vi.fn() }),
    ConsoleAction: {},
  };
});

vi.mock("@agent-management-platform/shared-component", async () => {
  const React = await import("react");
  const { gatewayHostingLabel } = await import("@agent-management-platform/types");
  return {
    GatewayTypeChip: () => React.createElement("span", null, "type"),
    GatewayHostingChip: (props: { gateway: Parameters<typeof gatewayHostingLabel>[0] }) =>
      React.createElement("span", null, gatewayHostingLabel(props.gateway)),
    ResourceListShell: ({
      isEmpty,
      emptyState,
      children,
    }: {
      isEmpty?: boolean;
      emptyState: { action?: React.ReactNode };
      children: React.ReactNode;
    }) => React.createElement("div", null, isEmpty ? emptyState.action : children),
    formatRelativeTime: () => "now",
    getAvatarInitials: () => "G",
    useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
  };
});

let featureFlags: Partial<FeatureFlags> = {};

const renderTable = () =>
  render(
    <FeatureManagementProvider featureFlags={featureFlags}>
      <MemoryRouter
        initialEntries={["/org/acme"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <AIGatewaysTable onAddGateway={vi.fn()} />
      </MemoryRouter>
    </FeatureManagementProvider>,
  );

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.gateways = [gateway("managed-1", "MANAGED"), gateway("self-1", "SELF_HOSTED")];
});

afterEach(() => {
  featureFlags = {};
});

describe("AIGatewaysTable hosting", () => {
  it("shows whether each gateway is managed or self-hosted", () => {
    renderTable();

    expect(screen.getByText("Hosting")).toBeInTheDocument();
    expect(screen.getByText("Self-hosted")).toBeInTheDocument();
    expect(screen.getByText("Managed")).toBeInTheDocument();
  });

  it("shows hosting with only managed gateways", () => {
    hoisted.gateways = [gateway("managed-1", "MANAGED"), gateway("managed-2", "MANAGED")];
    renderTable();

    expect(screen.getByText("Hosting")).toBeInTheDocument();
    expect(screen.queryByText("Self-hosted")).not.toBeInTheDocument();
  });

  it("offers Add Gateway in the empty state", () => {
    hoisted.gateways = [];
    renderTable();

    expect(screen.getByText(/add gateway/i)).toBeInTheDocument();
  });

  it("offers Delete on self-hosted rows only: a managed gateway is read-only", async () => {
    renderTable();

    const buttons = screen.getAllByRole("button", { name: "Delete", hidden: true });
    expect(buttons).toHaveLength(1);
    fireEvent.click(buttons[0]);
    await hoisted.addConfirmation.mock.calls[0][0].onConfirm();
    await waitFor(() =>
      expect(hoisted.deleteGateway).toHaveBeenCalledWith({ orgName: "", gatewayId: "self-1" }),
    );
  });
});
