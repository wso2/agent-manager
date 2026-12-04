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
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  PolicyListSection: ({ title }: { title: string }) => <div>{title}</div>,
}));

import { api, query, resetApi } from "../__test__/apiClientMock";
import { makeEndpoint, makeGateway, renderWithProviders } from "../__test__/renderWithProviders";
import { EndpointForm } from "./EndpointForm";

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway()] }) as never;
  api.endpoints = query({
    list: [
      makeEndpoint("openai", { context: "/openai/v1" }, {
        reserved: true,
        baseUrls: [{ gatewayId: "gw-1", url: "http://gw:19080/openai/v1" }],
      }),
    ],
  }) as never;
});

const renderCreate = () =>
  renderWithProviders(<EndpointForm orgId="acme" />, {
    path: "/org/acme/models/endpoints/add",
    route: "/org/:orgId/models/endpoints/add",
  });

describe("EndpointForm · create", () => {
  it("creates an OpenAI endpoint with the default transformers on the only gateway", async () => {
    api.createEndpoint.mutateAsync.mockResolvedValue(makeEndpoint("partners"));
    renderCreate();
    type("Display name", "Partners");
    type("Context path", "/partners/v1");
    expect(
      screen.getByText("Clients call http://gw:19080/partners/v1"),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("row")).toHaveLength(6);
    fireEvent.click(screen.getByRole("button", { name: "Create endpoint" }));
    await waitFor(() => expect(api.createEndpoint.mutateAsync).toHaveBeenCalled());
    const { body } = api.createEndpoint.mutateAsync.mock.calls[0][0];
    expect(body.metadata.name).toBe("partners");
    expect(body.spec).toMatchObject({
      context: "/partners/v1",
      inboundFormat: "openai",
      security: { enabled: true },
      gateways: ["gw-1"],
    });
    expect(body.spec.transformers).toHaveLength(5);
  });

  it("refuses the reserved identifier and warns when security is off", async () => {
    renderCreate();
    type("Display name", "OpenAI");
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Security" }));
    fireEvent.click(await screen.findByRole("option", { name: "None" }));
    expect(
      screen.getByText("Anyone who can reach the gateway can call the models on this endpoint."),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create endpoint" }));
    expect(screen.getByText("'openai' is reserved.")).toBeInTheDocument();
    expect(api.createEndpoint.mutateAsync).not.toHaveBeenCalled();
  });

  it("restores the default transformers after one is removed", () => {
    renderCreate();
    fireEvent.click(screen.getByRole("button", { name: "Remove anthropic transformer" }));
    expect(screen.getAllByRole("row")).toHaveLength(5);
    fireEvent.click(screen.getByRole("button", { name: "Reset to default transformers" }));
    expect(screen.getAllByRole("row")).toHaveLength(6);
  });
});

describe("EndpointForm · edit", () => {
  it("lists the Models it would stop serving, with Cancel only", async () => {
    const endpoint = makeEndpoint("partners");
    api.updateEndpoint.mutateAsync.mockRejectedValue({
      code: "MODEL_ENDPOINT_UNSERVABLE",
      message: "unservable",
      additionalData: {
        models: [{ model: "support-router", reason: "endpoint partners has no transformer for provider anthropic-prod" }],
      },
    });
    renderWithProviders(<EndpointForm orgId="acme" endpoint={endpoint} />, {
      path: "/org/acme/models/endpoints/view/partners/edit",
      route: "/org/:orgId/models/endpoints/view/:endpointId/edit",
    });
    fireEvent.click(screen.getByRole("button", { name: "Remove anthropic transformer" }));
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Can't save: partners would stop serving 1 model")).toBeInTheDocument();
    expect(
      within(dialog).getByText(/no transformer for provider anthropic-prod/),
    ).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Change anyway" })).not.toBeInTheDocument();
  });

  it("asks before a change that affects agents and forces on confirm", async () => {
    const endpoint = makeEndpoint("partners");
    api.updateEndpoint.mutateAsync
      .mockRejectedValueOnce({
        code: "MODEL_ENDPOINT_IN_USE",
        message: "in use",
        additionalData: {
          affectedBindings: [
            { agentName: "partner-assistant", projectName: "portal", configurationName: "llm", model: "support-router", endpoint: "partners" },
          ],
        },
      })
      .mockResolvedValueOnce(endpoint);
    renderWithProviders(<EndpointForm orgId="acme" endpoint={endpoint} />, {
      path: "/org/acme/models/endpoints/view/partners/edit",
      route: "/org/:orgId/models/endpoints/view/:endpointId/edit",
    });
    type("Context path", "/partners/v2");
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(new RegExp("URL changes from http://gw:19080/partners/v1 to " +
        "http://gw:19080/partners/v2")),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Change anyway" }));
    await waitFor(() => expect(api.updateEndpoint.mutateAsync).toHaveBeenCalledTimes(2));
    expect(api.updateEndpoint.mutateAsync.mock.calls[1][0]).toMatchObject({ force: true });
  });
});
