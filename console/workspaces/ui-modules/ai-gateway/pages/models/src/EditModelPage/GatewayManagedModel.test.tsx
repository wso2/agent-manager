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

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);

import { api, query, resetApi } from "../__test__/apiClientMock";
import {
  makeGateway,
  makeModel,
  makeProvider,
  renderWithProviders,
} from "../__test__/renderWithProviders";
import { ModelsPage } from "../ModelsPage/ModelsPage";
import { ModelViewPage } from "../ModelViewPage/ModelViewPage";
import { GATEWAY_MANAGED_MESSAGES } from "../utils/gatewayManaged";
import { EditModelPage } from "./EditModelPage";

// A Model a gateway created and pushed to AMP, running on that gateway.
const imported = (status = "DEPLOYED") =>
  makeModel(
    { gateways: ["default"], description: "From the edge" },
    {
      origin: "gateway_api",
      readOnly: true,
      gateways: [{ gatewayId: "gw-1", gatewayName: "default", status }],
    },
  );

const renderTab = (tab: "routing" | "policies" | "deployments") =>
  renderWithProviders(<ModelViewPage />, {
    path: `/org/acme/models/view/support-router/${tab}`,
    route: `/org/:orgId/models/view/:modelId/${tab}`,
  });

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
  api.providers = query({ providers: [makeProvider("openai-prod")] }) as never;
});

describe("A gateway-created Model", () => {
  it("shows its targets read-only on the Routing tab", () => {
    api.model = query(imported()) as never;
    renderTab("routing");
    expect(screen.getByText(GATEWAY_MANAGED_MESSAGES.routing)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Add target/ })).not.toBeInTheDocument();
  });

  it("shows its policies read-only", () => {
    api.model = query(imported()) as never;
    renderTab("policies");
    expect(screen.getByText(GATEWAY_MANAGED_MESSAGES.policies)).toBeInTheDocument();
    expect(screen.getByText("Model policies")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("offers no deploy or undeploy", () => {
    api.model = query(imported()) as never;
    renderTab("deployments");
    expect(screen.getByText(GATEWAY_MANAGED_MESSAGES.deployments)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Deploy/ })).not.toBeInTheDocument();
  });

  it("edits only the description, and sends no placement", async () => {
    api.model = query(imported()) as never;
    renderWithProviders(<EditModelPage />, {
      path: "/org/acme/models/view/support-router/edit",
      route: "/org/:orgId/models/view/:modelId/edit",
    });
    expect(screen.getByText(GATEWAY_MANAGED_MESSAGES.edit)).toBeInTheDocument();
    expect(screen.queryByLabelText("Version")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Description/), { target: { value: "Ours" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
    const { body } = vi.mocked(api.updateModel.mutateAsync).mock.calls[0][0] as {
      body: { spec: { description?: string; gateways?: string[] } };
    };
    expect(body.spec.description).toBe("Ours");
    expect(body.spec.gateways).toBeUndefined();
  });

  it("can't be deleted while a gateway runs it, and can once it is removed there", () => {
    api.models = query({ list: [imported()] }) as never;
    const { unmount } = renderWithProviders(<ModelsPage />);
    const row = screen.getAllByRole("row")[1];
    expect(within(row).getByRole("button", { name: /Delete Support Router/ })).toBeDisabled();
    unmount();

    api.models = query({ list: [imported("UNDEPLOYED")] }) as never;
    renderWithProviders(<ModelsPage />);
    const again = screen.getAllByRole("row")[1];
    expect(within(again).getByRole("button", { name: /Delete Support Router/ })).toBeEnabled();
  });
});
