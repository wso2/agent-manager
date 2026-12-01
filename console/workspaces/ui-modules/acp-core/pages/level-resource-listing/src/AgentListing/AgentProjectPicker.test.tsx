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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  projects: { data: undefined as unknown, isLoading: false, error: null as unknown },
  canWrite: true,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListAllProjects: () => hoisted.projects,
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
}));

import { AgentProjectPicker } from "./AgentProjectPicker";

const Destination = () => <div>{`at ${useLocation().pathname}`}</div>;

const renderPicker = () =>
  render(
    <MemoryRouter
      initialEntries={["/org/acme/agents"]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route path="/org/:orgId/agents" element={<AgentProjectPicker />} />
        <Route path="*" element={<Destination />} />
      </Routes>
    </MemoryRouter>,
  );

const project = (name: string, displayName: string) => ({
  metadata: { name },
  spec: { displayName },
});

beforeEach(() => {
  hoisted.projects = {
    data: { list: [project("shop", "Shop"), project("support", "Support")] },
    isLoading: false,
    error: null,
  };
  hoisted.canWrite = true;
});

describe("AgentProjectPicker", () => {
  it("asks for a project, the first one chosen, and opens its agents", () => {
    renderPicker();
    expect(screen.getByText("Agents live in a project.")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Project" })).toHaveTextContent("Shop");
    fireEvent.click(screen.getByRole("button", { name: "Go to agents" }));
    expect(screen.getByText("at /org/acme/project/shop/agents")).toBeInTheDocument();
  });

  it("opens the project the user picks", () => {
    renderPicker();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Project" }));
    fireEvent.click(within(screen.getByRole("listbox")).getByText("Support"));
    fireEvent.click(screen.getByRole("button", { name: "Go to agents" }));
    expect(screen.getByText("at /org/acme/project/support/agents")).toBeInTheDocument();
  });

  it("drops a choice the current organization doesn't have", () => {
    const { rerender } = renderPicker();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Project" }));
    fireEvent.click(within(screen.getByRole("listbox")).getByText("Support"));
    // Another organization, with other projects, on the same mounted page.
    hoisted.projects = { data: { list: [project("billing", "Billing")] }, isLoading: false, error: null };
    rerender(
      <MemoryRouter initialEntries={["/org/acme/agents"]}>
        <Routes>
          <Route path="/org/:orgId/agents" element={<AgentProjectPicker />} />
          <Route path="*" element={<Destination />} />
        </Routes>
      </MemoryRouter>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Go to agents" }));
    expect(screen.getByText("at /org/acme/project/billing/agents")).toBeInTheDocument();
  });

  it("offers to create a project when there is none", () => {
    hoisted.projects = { data: { list: [] }, isLoading: false, error: null };
    renderPicker();
    expect(screen.getByText("No projects yet")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create a project" }));
    expect(screen.getByText("at /org/acme/newProject")).toBeInTheDocument();
  });

  it("offers no create without project write access", () => {
    hoisted.projects = { data: { list: [] }, isLoading: false, error: null };
    hoisted.canWrite = false;
    renderPicker();
    expect(screen.queryByRole("button", { name: "Create a project" })).not.toBeInTheDocument();
  });

  it("shows a failed project list as an error, not as no projects", () => {
    hoisted.projects = { data: undefined, isLoading: false, error: new Error("boom") };
    renderPicker();
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(screen.queryByText("No projects yet")).not.toBeInTheDocument();
  });
});
