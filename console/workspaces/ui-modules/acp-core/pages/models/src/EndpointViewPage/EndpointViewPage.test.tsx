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

import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);

import { PageTabsProvider, type PageTabOption } from "@agent-management-platform/views";
import { api, query, resetApi } from "../__test__/apiClientMock";
import { makeEndpoint, makeModel, renderWithProviders } from "../__test__/renderWithProviders";
import { EndpointViewPage } from "./EndpointViewPage";

const deploymentTab: PageTabOption = {
  key: "model-gateway:deployment",
  pluginId: "model-gateway",
  type: "page-tab",
  id: "deployment",
  page: "model-endpoint",
  label: "Deployment",
  order: 10,
  Component: (p: Record<string, unknown>) => (
    <div>{`deployment tab for ${String(p.orgName)}/${String(p.endpointId)}`}</div>
  ),
};

const renderView = (id: string) =>
  renderWithProviders(
    <PageTabsProvider value={[deploymentTab]}>
      <EndpointViewPage />
    </PageTabsProvider>,
    {
      path: `/org/acme/models/endpoints/view/${id}`,
      route: "/org/:orgId/models/endpoints/view/:endpointId",
    },
  );

const managed = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "default",
  editableFields: ["description"],
};

beforeEach(() => {
  resetApi();
});

describe("EndpointViewPage", () => {
  it("shows the built-in endpoint read-only", () => {
    api.endpoint = query(makeEndpoint("openai", { context: "/openai/v1" })) as never;
    renderView("openai");
    expect(screen.getByText("Default")).toBeInTheDocument();
    expect(screen.getByText("Managed on the gateway")).toBeInTheDocument();
    expect(
      screen.getByText(
        /This endpoint is provisioned by the AI Gateway and cannot be edited or deleted/,
      ),
    ).toBeInTheDocument();
    // In effect or not is the AI Gateway's Overview summary to say, not the core page's.
    expect(screen.queryByText(/effective yet/)).not.toBeInTheDocument();
    expect(screen.getByText("/openai/v1")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Edit endpoint" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete endpoint" })).not.toBeInTheDocument();
  });

  it("shows an endpoint a gateway created read-only, with who manages it", () => {
    api.endpoint = query(
      makeEndpoint("partners", { context: "/partners/v1" }, { managed, modelCount: 0 }),
    ) as never;
    renderView("partners");
    expect(screen.getByText("Gateway import")).toBeInTheDocument();
    expect(screen.getByText(/Managed by the gateway "default"/)).toBeInTheDocument();
    expect(screen.queryByText("Default")).not.toBeInTheDocument();
  });

  it("lists the models that name the endpoint", () => {
    api.endpoint = query(makeEndpoint("partners", {}, { modelCount: 1 })) as never;
    api.models = query({ list: [makeModel({ endpoints: ["openai", "partners"] })] }) as never;
    renderView("partners");
    expect(screen.getByText("Models on this endpoint")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Support Router" })).toHaveAttribute(
      "href",
      "/org/acme/models/view/support-router",
    );
    // Where they are deployed is the AI Gateway's to show.
    expect(screen.queryByText(/Deployed/)).not.toBeInTheDocument();
  });

  it("shows a spinner while the models on the endpoint load", () => {
    api.endpoint = query(makeEndpoint("partners", {}, { modelCount: 1 })) as never;
    api.models = { ...query(), isLoading: true } as never;
    renderView("partners");
    expect(
      screen.getByRole("progressbar", { name: "Loading models on this endpoint" }),
    ).toBeInTheDocument();
  });

  it("adds the tabs modules contribute, with the endpoint they are on", () => {
    api.endpoint = query(makeEndpoint("partners")) as never;
    renderView("partners");
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs).toEqual(["Overview", "Deployment"]);
    fireEvent.click(screen.getByRole("tab", { name: "Deployment" }));
    expect(screen.getByText("deployment tab for acme/partners")).toBeInTheDocument();
  });
});
