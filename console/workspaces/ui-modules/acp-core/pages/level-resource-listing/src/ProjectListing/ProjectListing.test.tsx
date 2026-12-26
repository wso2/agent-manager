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

type Confirmation = { title: string; description: string; onConfirm: () => void };

const hoisted = vi.hoisted(() => ({
  canWrite: true,
  projects: { data: undefined as unknown, isPending: false } as {
    data: unknown;
    isPending: boolean;
    isPlaceholderData?: boolean;
  },
  pageArgs: [] as unknown[][],
  deleteProject: vi.fn(),
  isDeleting: false,
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  // With a search it answers as the server does: only the matches, counted in the total.
  useListProjectsPage: (...args: unknown[]) => {
    hoisted.pageArgs.push(args);
    const term = (args[1] as { search?: string }).search?.trim().toLowerCase();
    const data = hoisted.projects.data as
      | { list: { metadata: { name: string }; spec: { displayName: string } }[] }
      | undefined;
    if (!term || !data) return hoisted.projects;
    const list = data.list.filter((p) =>
      [p.metadata.name, p.spec.displayName].some((f) => f.toLowerCase().includes(term)),
    );
    return { ...hoisted.projects, data: { list, pagination: { total: list.length } } };
  },
  useDeleteProject: () => ({ mutate: hoisted.deleteProject, isPending: hoisted.isDeleting }),
}));
// The search goes out as typed; useDebouncedValue has its own test.
vi.mock("../useDebouncedValue", () => ({ useDebouncedValue: <T,>(value: T) => value }));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
}));

import { ProjectListing } from "./ProjectListing";

const Destination = () => {
  const location = useLocation();
  return <div>{`at ${location.pathname} ${JSON.stringify(location.state)}`}</div>;
};

const renderPage = () =>
  render(
    <MemoryRouter
      initialEntries={["/org/acme/projects"]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route path="/org/:orgId/projects" element={<ProjectListing />} />
        <Route path="*" element={<Destination />} />
      </Routes>
    </MemoryRouter>,
  );

const project = (name: string, displayName: string, description = "") => ({
  metadata: { name, creationTimestamp: "2026-01-01T00:00:00Z" },
  spec: { displayName, description },
});

const twoProjects = {
  data: {
    list: [
      project("shop", "Shop", "Storefront agents"),
      project("support", "Support Desk", "Ticket agents"),
    ],
  },
  isPending: false,
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.canWrite = true;
  hoisted.isDeleting = false;
  hoisted.projects = twoProjects;
  hoisted.pageArgs = [];
});

describe("ProjectListing", () => {
  it("shows a card for each project", () => {
    renderPage();

    expect(screen.getByText("All Projects")).toBeInTheDocument();
    expect(screen.getByText("Shop")).toBeInTheDocument();
    expect(screen.getByText("Storefront agents")).toBeInTheDocument();
    expect(screen.getByText("Support Desk")).toBeInTheDocument();
  });

  it("opens a project when its card is clicked", () => {
    renderPage();

    fireEvent.click(screen.getByText("Support Desk"));

    expect(screen.getByText(/^at \/org\/acme\/project\/support/)).toBeInTheDocument();
  });

  it("links Add project to the create page with a way back", () => {
    renderPage();

    fireEvent.click(screen.getByRole("link", { name: "Add project" }));

    expect(
      screen.getByText('at /org/acme/newProject {"from":"/org/acme/projects"}'),
    ).toBeInTheDocument();
  });

  it("filters projects by display name", () => {
    renderPage();

    fireEvent.change(screen.getByPlaceholderText("Search projects"), { target: { value: "supp" } });

    expect(screen.queryByText("Shop")).not.toBeInTheDocument();
    expect(screen.getByText("Support Desk")).toBeInTheDocument();
  });

  it("says when no project matches the search", () => {
    renderPage();

    fireEvent.change(screen.getByPlaceholderText("Search projects"), { target: { value: "zzz" } });

    expect(screen.getByText("No projects match your search")).toBeInTheDocument();
  });

  it("asks before deleting a project and deletes it on confirm", () => {
    renderPage();

    fireEvent.click(screen.getAllByRole("button", { name: "Delete project" })[0]);

    const confirmation = hoisted.addConfirmation.mock.calls[0][0] as Confirmation;
    expect(confirmation.title).toBe("Delete Project?");
    expect(confirmation.description).toContain('"Shop"');
    expect(hoisted.deleteProject).not.toHaveBeenCalled();
    expect(screen.getByText("Shop")).toBeInTheDocument();

    confirmation.onConfirm();

    expect(hoisted.deleteProject).toHaveBeenCalledWith({ orgName: "acme", projName: "shop" });
  });

  it("offers no create or delete without project write access", () => {
    hoisted.canWrite = false;
    renderPage();

    expect(screen.getByText("Shop")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Add project" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete project" })).not.toBeInTheDocument();
  });

  it("shows an empty state with Add project when there are no projects", () => {
    hoisted.projects = { data: { list: [] }, isPending: false };
    renderPage();

    expect(screen.getByText("No projects yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Add project" })).toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Search projects")).not.toBeInTheDocument();
  });

  it("shows no create action in the empty state without write access", () => {
    hoisted.canWrite = false;
    hoisted.projects = { data: { list: [] }, isPending: false };
    renderPage();

    const emptyState = screen.getByText("No projects yet").parentElement as HTMLElement;
    expect(within(emptyState).queryByRole("link", { name: "Add project" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Add project" })).not.toBeInTheDocument();
  });

  it("shows placeholders instead of cards while loading", () => {
    hoisted.projects = { data: undefined, isPending: true };
    renderPage();

    expect(screen.queryByText("No projects yet")).not.toBeInTheDocument();
    expect(screen.queryByText("Shop")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Add project" })).not.toBeInTheDocument();
  });

  it("hides the cards while a project is being deleted", () => {
    hoisted.isDeleting = true;
    renderPage();

    expect(screen.queryByText("Shop")).not.toBeInTheDocument();
  });

  it("asks the server for one page at a time and pages over its total", () => {
    hoisted.projects = {
      data: { ...twoProjects.data, pagination: { total: 30, limit: 12, offset: 0 } },
      isPending: false,
    };
    renderPage();

    expect(hoisted.pageArgs.at(-1)).toEqual([
      { orgName: "acme" },
      { limit: 12, offset: 0, search: "" },
    ]);
    expect(screen.getByText("1–12 of 30")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /next page/i }));

    expect(hoisted.pageArgs.at(-1)?.[1]).toEqual({ limit: 12, offset: 12, search: "" });
  });

  it("goes back to the first page when the page size changes", () => {
    hoisted.projects = {
      data: { ...twoProjects.data, pagination: { total: 30, limit: 12, offset: 0 } },
      isPending: false,
    };
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));

    fireEvent.mouseDown(screen.getByRole("combobox"));
    fireEvent.click(screen.getByRole("option", { name: "24" }));

    expect(hoisted.pageArgs.at(-1)?.[1]).toEqual({ limit: 24, offset: 0, search: "" });
  });

  it("shows no paginator when every project fits on one page", () => {
    renderPage();

    expect(screen.queryByText(/projects per page/i)).not.toBeInTheDocument();
  });

  it("asks the server to search, from the first page, keeping Add project", () => {
    hoisted.projects = {
      data: { ...twoProjects.data, pagination: { total: 30, limit: 12, offset: 0 } },
      isPending: false,
    };
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));

    fireEvent.change(screen.getByPlaceholderText("Search projects"), { target: { value: "zzz" } });

    expect(hoisted.pageArgs.at(-1)?.[1]).toEqual({ limit: 12, offset: 0, search: "zzz" });
    expect(screen.getByText("No projects match your search")).toBeInTheDocument();
    // No match is not an empty org: the header still offers Add project.
    expect(screen.getByRole("link", { name: "Add project" })).toBeInTheDocument();
  });
});
