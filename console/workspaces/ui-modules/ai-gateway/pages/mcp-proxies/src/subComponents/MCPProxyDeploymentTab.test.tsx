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

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ManagedStatus, MCPProxy, MCPProxyEndpoint } from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  canWrite: true,
  gateways: { data: undefined as unknown, isLoading: false, error: null as unknown },
  confirm: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useListGateways: () => hoisted.gateways,
}));
vi.mock("@agent-management-platform/feature-management", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.confirm }),
}));

import { MCPProxyDeploymentTab } from "./MCPProxyDeploymentTab";

const gateway = (name: string, displayName: string, envId: string, gatewayType = "EGRESS") => ({
  uuid: `uuid-${name}`,
  name,
  displayName,
  gatewayType,
  vhost: `${name}.example.com`,
  environments: [{ id: envId, name: envId }],
});

const endpoint = (gateways: string[], status = "DEPLOYED"): MCPProxyEndpoint => ({
  id: "endpoint-1",
  gateways,
  placements: gateways.map((name) => ({
    gatewayId: `uuid-${name}`,
    gatewayName: name,
    status,
    endpoint: "endpoint-1",
  })),
});

type Change = (gateways: string[]) => string[];
const onUpdate = vi.fn<(change: Change) => Promise<MCPProxy>>();
/** What the saved change makes of the gateways the proxy is on by then. */
const saved = (on: string[]) => onUpdate.mock.calls[0][0](on);

const renderTab = (
  selected: MCPProxyEndpoint,
  props: { endpoints?: MCPProxyEndpoint[]; managed?: ManagedStatus } = {},
) =>
  render(
    <MCPProxyDeploymentTab
      orgName="acme"
      proxy={{ context: "/default/docs" }}
      endpoint={selected}
      endpoints={[selected]}
      onUpdate={onUpdate}
      isUpdating={false}
      {...props}
    />,
  );

beforeEach(() => {
  hoisted.canWrite = true;
  hoisted.confirm.mockReset();
  onUpdate.mockReset().mockResolvedValue({} as MCPProxy);
  hoisted.gateways = {
    data: {
      gateways: [
        gateway("dev-gw", "Dev", "env-dev"),
        gateway("dev2-gw", "Dev two", "env-dev"),
        gateway("prod-gw", "Prod", "env-prod", "BOTH"),
        gateway("in-gw", "Ingress", "env-prod", "INGRESS"),
      ],
    },
    isLoading: false,
    error: null,
  };
});

describe("MCPProxyDeploymentTab", () => {
  it("lists the gateways with the proxy's state on each", () => {
    renderTab(endpoint(["prod-gw"], "FAILED"));

    const rows = screen.getAllByRole("listitem").map((row) => row.textContent);
    expect(rows).toHaveLength(3);
    expect(rows[0]).toMatch(/Prod.*Failed/);
    expect(rows[1]).toMatch(/Dev.*Not deployed/);
    expect(screen.queryByText("Ingress")).not.toBeInTheDocument();
  });

  it("offers the proxy's URL on a gateway once it is deployed there", () => {
    const view = renderTab(endpoint(["prod-gw"], "DEPLOYING"));
    expect(screen.queryByText(/^Invoke URL/)).not.toBeInTheDocument();
    view.unmount();

    renderTab(endpoint(["prod-gw"]));
    const url = "https://prod-gw.example.com/default/docs/mcp";
    expect(screen.getByLabelText("Invoke URL")).toHaveValue(url);
    expect(screen.getByLabelText("Invoke URL")).toHaveAttribute("readonly");
    expect(screen.getByRole("button", { name: "Copy Invoke URL" })).toBeInTheDocument();
  });

  it("deploys by adding the gateway to those it is on", async () => {
    renderTab(endpoint(["prod-gw"]));

    fireEvent.click(screen.getByRole("button", { name: "Deploy to Dev" }));

    await waitFor(() => expect(onUpdate).toHaveBeenCalledTimes(1));
    expect(saved(["prod-gw"])).toEqual(["prod-gw", "dev-gw"]);
    expect(saved(["prod-gw", "dev-gw"])).toEqual(["prod-gw", "dev-gw"]);
  });

  it("undeploys once confirmed, keeping the other gateways", async () => {
    renderTab(endpoint(["prod-gw", "dev-gw"]));

    fireEvent.click(screen.getByRole("button", { name: "Undeploy from Dev" }));
    expect(onUpdate).not.toHaveBeenCalled();
    hoisted.confirm.mock.calls[0][0].onConfirm();

    await waitFor(() => expect(onUpdate).toHaveBeenCalledTimes(1));
    expect(saved(["prod-gw", "dev-gw"])).toEqual(["prod-gw"]);
    // One deployed to while the confirmation was open stays.
    expect(saved(["dev-gw", "late-gw"])).toEqual(["late-gw"]);
  });

  it("takes one change at a time, from the click until the save settles", async () => {
    let settle!: () => void;
    onUpdate.mockReturnValue(new Promise((resolve) => { settle = () => resolve({} as MCPProxy); }));
    renderTab(endpoint([]));

    fireEvent.click(screen.getByRole("button", { name: "Deploy to Dev" }));
    expect(screen.getByRole("button", { name: "Deploy to Prod" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Deploy to Prod" }));
    expect(onUpdate).toHaveBeenCalledTimes(1);

    await act(async () => settle());
    expect(screen.getByRole("button", { name: "Deploy to Prod" })).toBeEnabled();
  });

  it("does not offer a second gateway of the same environment", () => {
    renderTab(endpoint(["dev-gw"]));

    expect(screen.getByRole("button", { name: "Deploy to Dev two" })).toBeDisabled();
    expect(screen.getByLabelText(/Undeploy it from Dev first/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Deploy to Prod" })).toBeEnabled();
  });

  it("does not offer a gateway another endpoint is on", () => {
    const selected = endpoint([]);
    renderTab(selected, { endpoints: [selected, { id: "other", gateways: ["prod-gw"] }] });

    expect(screen.getByRole("button", { name: "Deploy to Prod" })).toBeDisabled();
  });

  it("shows why the server refused", async () => {
    onUpdate.mockRejectedValue({ message: "Bad request", reason: "gateway is ingress only" });
    renderTab(endpoint([]));

    fireEvent.click(screen.getByRole("button", { name: "Deploy to Dev" }));

    expect(await screen.findByText("gateway is ingress only")).toBeInTheDocument();
  });

  it("still shows and undeploys its gateways when the gateway list cannot be read", () => {
    hoisted.gateways = { data: undefined, isLoading: false, error: new Error("forbidden") };
    renderTab(endpoint(["dev-gw"]));

    expect(screen.getByText(/forbidden/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Undeploy from dev-gw" })).toBeEnabled();
  });

  it("is read only without write access or when a gateway manages the proxy", () => {
    hoisted.canWrite = false;
    const view = renderTab(endpoint(["dev-gw"]));
    expect(screen.queryByRole("button", { name: /deploy/i })).not.toBeInTheDocument();
    view.unmount();

    hoisted.canWrite = true;
    renderTab(endpoint(["dev-gw"]), {
      managed: {
        manager: "ai-gateway",
        managerActive: true,
        sourceLabel: "dev-gw",
        editableFields: ["description"],
      } as ManagedStatus,
    });
    expect(screen.getByText(/^Managed by/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /deploy/i })).not.toBeInTheDocument();
  });
});
