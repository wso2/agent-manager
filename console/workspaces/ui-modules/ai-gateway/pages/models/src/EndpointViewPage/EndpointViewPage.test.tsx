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

import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);

import { api, query, resetApi } from "../__test__/apiClientMock";
import {
  makeEndpoint,
  makeGateway,
  makeModel,
  renderWithProviders,
} from "../__test__/renderWithProviders";
import { EndpointViewPage } from "./EndpointViewPage";

const renderView = (id: string) =>
  renderWithProviders(<EndpointViewPage />, {
    path: `/org/acme/models/endpoints/view/${id}`,
    route: "/org/:orgId/models/endpoints/view/:endpointId",
  });

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
});

describe("EndpointViewPage", () => {
  it("shows the reserved endpoint read-only, with its URL on every gateway", () => {
    api.endpoint = query(
      makeEndpoint("openai", { context: "/openai/v1" }, {
        reserved: true,
        modelCount: 1,
        baseUrls: [
          { gatewayId: "gw-1", url: "http://default/openai/v1" },
          { gatewayId: "gw-2", url: "http://edge/openai/v1" },
        ],
      }),
    ) as never;
    renderView("openai");
    expect(screen.getByText("Default")).toBeInTheDocument();
    expect(screen.getByText("Read-only")).toBeInTheDocument();
    expect(screen.getByText("http://edge/openai/v1")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Edit endpoint" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete endpoint" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
  });

  it("flags a model the gateway doesn't serve here and lists the models that block a delete", async () => {
    api.endpoint = query(
      makeEndpoint("partners", {}, {
        modelCount: 1,
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/partners/v1" }],
      }),
    ) as never;
    api.models = query({
      list: [
        makeModel({ endpoints: ["openai", "partners"] }, {
          gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED", reason: "NOT_SERVED_ON_ENDPOINTS: partners: route denies it" }],
        }),
      ],
    }) as never;
    api.deleteEndpoint.mutateAsync.mockRejectedValue({
      code: "MODEL_ENDPOINT_IN_USE",
      message: "1 model names partners",
      additionalData: { models: [{ model: "support-router" }] },
    });
    renderView("partners");
    expect(screen.getByText("Deployed · not served here")).toBeInTheDocument();
    expect(screen.getByText("route denies it")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Undeploy" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Deploy" })).toBeInTheDocument();
    // No line under the title, and no identifier under the model's name.
    expect(screen.queryByText(/OpenAI format/)).not.toBeInTheDocument();
    expect(screen.queryByText("Models that name this endpoint.")).not.toBeInTheDocument();
    expect(screen.queryByText("support-router")).not.toBeInTheDocument();
    expect(
      screen.getByText(/You can't delete it while any model is exposed through it\./),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Delete endpoint" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("Can't delete partners")).toBeInTheDocument();
    // Once in "Models on this endpoint", once in the refusal.
    expect(await screen.findAllByRole("link", { name: "Support Router" })).toHaveLength(2);
  });
});
