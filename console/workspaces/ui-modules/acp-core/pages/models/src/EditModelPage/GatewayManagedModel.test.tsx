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
import { EditModelPage } from "./EditModelPage";

const managed = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "default",
  editableFields: ["description"],
};
const LOCKED = /Managed by AI Gateway from default/;

// A Model a gateway created and pushed to AMP, which the AI Gateway module manages; released
// leaves it to users.
const imported = (released = false) =>
  makeModel({ description: "From the edge" }, released ? {} : { managed });

const renderRouting = () => {
  renderWithProviders(<ModelViewPage />, {
    path: "/org/acme/models/view/support-router",
    route: "/org/:orgId/models/view/:modelId",
  });
  fireEvent.click(screen.getByRole("tab", { name: "Routing" }));
};

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
  api.providers = query({ providers: [makeProvider("openai-prod")] }) as never;
});

describe("A Model the AI Gateway manages", () => {
  it("shows its targets read-only on the Routing tab", () => {
    api.model = query(imported()) as never;
    renderRouting();
    expect(screen.getByText(LOCKED)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Add target/ })).not.toBeInTheDocument();
  });

  it("edits only the description", async () => {
    api.model = query(imported()) as never;
    renderWithProviders(<EditModelPage />, {
      path: "/org/acme/models/view/support-router/edit",
      route: "/org/:orgId/models/view/:modelId/edit",
    });
    expect(screen.getByText(LOCKED)).toBeInTheDocument();
    expect(screen.queryByLabelText("Version")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Description/), { target: { value: "Ours" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
    const { body } = vi.mocked(api.updateModel.mutateAsync).mock.calls[0][0] as {
      body: { spec: { description?: string } };
    };
    expect(body.spec.description).toBe("Ours");
  });

  it("shows who manages it next to its name", () => {
    api.model = query(imported()) as never;
    renderRouting();
    expect(screen.getByText("Managed by AI Gateway · default")).toBeInTheDocument();
  });

  it("can't be deleted until it is released", () => {
    api.models = query({ list: [imported()] }) as never;
    const { unmount } = renderWithProviders(<ModelsPage />);
    const row = screen.getAllByRole("row")[1];
    expect(within(row).getByRole("button", { name: /Delete Support Router/ })).toBeDisabled();
    unmount();

    api.models = query({ list: [imported(true)] }) as never;
    renderWithProviders(<ModelsPage />);
    const again = screen.getAllByRole("row")[1];
    expect(within(again).getByRole("button", { name: /Delete Support Router/ })).toBeEnabled();
  });
});
