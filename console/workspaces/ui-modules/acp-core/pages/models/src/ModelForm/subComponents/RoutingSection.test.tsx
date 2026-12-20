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
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, query, resetApi } from "../../__test__/apiClientMock";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../../__test__/apiClientMock")).apiClientMock(),
);

import { BUILT_IN_ROUTING_CATALOG, RoutingSection } from "./RoutingSection";

const targets = [
  { key: "a", provider: "openai-main", name: "gpt-4o", alias: "" },
  { key: "b", provider: "azure-openai", name: "gpt-4o-mini", alias: "" },
];

function renderSection() {
  render(
    <MemoryRouter>
      <RoutingSection
        orgId="acme"
        targets={targets}
        router={undefined}
        weights={{}}
        suspendDuration=""
        errors={{}}
        onRouterChange={vi.fn()}
        onWeightChange={vi.fn()}
        onSuspendDurationChange={vi.fn()}
      />
    </MemoryRouter>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Choose routing policy" }));
}

beforeEach(() => {
  resetApi();
});

describe("RoutingSection", () => {
  it("offers the built-in routers when the catalog can't be read", () => {
    // Without the AI Gateway module the catalog query never runs.
    api.routingPolicies = query(undefined);
    renderSection();
    expect(screen.getByText("Round robin")).toBeInTheDocument();
    expect(screen.getByText("Weighted round robin")).toBeInTheDocument();
  });

  it("lists the catalog's routing policies when it has them", () => {
    api.routingPolicies = query({
      ...BUILT_IN_ROUTING_CATALOG,
      count: 1,
      data: [{ ...BUILT_IN_ROUTING_CATALOG.data[0], name: "model-failover", displayName: "Failover" }],
    });
    renderSection();
    expect(screen.getByText("Failover")).toBeInTheDocument();
    expect(screen.queryByText("Weighted round robin")).not.toBeInTheDocument();
  });

  it("shows a spinner and no built-in routers while the catalog loads", () => {
    api.routingPolicies = { ...query(undefined), isLoading: true };
    renderSection();
    expect(screen.getByRole("progressbar", { name: "Loading routing policies..." })).toBeInTheDocument();
    expect(screen.queryByText("Round robin")).not.toBeInTheDocument();
  });
});
