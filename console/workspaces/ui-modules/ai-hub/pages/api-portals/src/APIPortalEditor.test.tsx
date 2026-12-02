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

import type { ChangeEvent, ReactNode } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { APIPortal } from "@agent-management-platform/types";
import { APIPortalEditor } from "./APIPortalEditor";

const KEY = "ab".repeat(32);

const state = vi.hoisted(() => ({
  portal: undefined as APIPortal | undefined,
  isLoading: false,
  error: null as unknown,
  canWrite: true,
  create: vi.fn(),
  update: vi.fn(),
  pending: false,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAPIPortal: () => ({ data: state.portal, isLoading: state.isLoading, error: state.error }),
  useCreateAPIPortal: () => ({ mutateAsync: state.create, isPending: state.pending }),
  useUpdateAPIPortal: () => ({ mutateAsync: state.update, isPending: false }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: state.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  getErrorMessage: (err: Error) => err.message,
  useUnsavedChangesGuard: () => ({ allowNavigation: (go: () => void) => go() }),
}));
vi.mock("@agent-management-platform/views", () => ({
  useReturnTo: (fallback: string) => fallback,
  PageLayout: ({ title, children }: { title: string; children: ReactNode }) => (
    <div>
      <h1>{title}</h1>
      {children}
    </div>
  ),
  StateNotice: ({ title, description }: { title: string; description: string }) => (
    <div role="status">
      {title}: {description}
    </div>
  ),
  TextInput: ({
    label,
    value,
    onChange,
    helperText,
    disabled,
    type,
  }: {
    label: string;
    value: string;
    onChange: (e: ChangeEvent<HTMLInputElement>) => void;
    helperText?: string;
    disabled?: boolean;
    type?: string;
  }) => (
    <label>
      {label}
      <input aria-label={label} value={value} onChange={onChange} disabled={disabled} type={type} />
      {helperText && <small>{helperText}</small>}
    </label>
  ),
}));

const partners = {
  id: "id-1",
  handle: "partners",
  name: "Partners",
  url: "https://p.example.com",
  orgHandle: "default",
  description: "",
  status: "active",
  createdAt: "2026-12-01",
} as APIPortal;

function Where() {
  return <p>At {useLocation().pathname}</p>;
}

const renderAt = (path: string) =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/org/:orgId/api-portals/create" element={<APIPortalEditor />} />
        <Route path="/org/:orgId/api-portals/:portalHandle/edit" element={<APIPortalEditor />} />
        <Route path="*" element={<Where />} />
      </Routes>
    </MemoryRouter>,
  );

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

beforeEach(() => {
  vi.resetAllMocks();
  Object.assign(state, {
    portal: undefined,
    isLoading: false,
    error: null,
    canWrite: true,
    pending: false,
  });
});

describe("adding an API portal", () => {
  it("suggests the handle from the name, and sends the trimmed values", async () => {
    state.create.mockResolvedValue({ handle: "partners-eu" });
    renderAt("/org/acme/api-portals/create");
    type("Name", " Partners EU! ");
    expect(screen.getByLabelText("Handle")).toHaveValue("partners-eu");
    type("Portal URL", " https://p.example.com ");
    type("Portal access key", KEY);
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Add API Portal" })));
    expect(state.create).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        name: "Partners EU!",
        handle: "partners-eu",
        url: "https://p.example.com",
        publicUrl: undefined,
        orgHandle: undefined,
        description: undefined,
        sharedKey: KEY,
      },
    });
    expect(screen.getByText("At /org/acme/api-portals/partners-eu")).toBeInTheDocument();
  });

  it("keeps a handle typed by hand when the name changes", () => {
    renderAt("/org/acme/api-portals/create");
    type("Handle", "mine");
    type("Name", "Something else");
    expect(screen.getByLabelText("Handle")).toHaveValue("mine");
  });

  it("shows every problem on a save attempt, and sends nothing", async () => {
    renderAt("/org/acme/api-portals/create");
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Add API Portal" })));
    expect(screen.getByText("Enter a name")).toBeInTheDocument();
    expect(screen.getByText(/3 to 40 lowercase letters/)).toBeInTheDocument();
    expect(screen.getByText("Enter the portal's URL")).toBeInTheDocument();
    expect(screen.getByText("Enter the key you created in the portal")).toBeInTheDocument();
    expect(state.create).not.toHaveBeenCalled();
  });

  it.each([
    ["not-a-url", "Enter an absolute URL, e.g. https://portal.example.com"],
    ["http://p.example.com", "Use an https URL"],
    ["https://user:pw@p.example.com", "Leave out credentials, a query or a fragment"],
    ["https://p.example.com/api-portal", "Use the portal's root URL, without /api-portal"],
    [`https://${"a".repeat(500)}.com`, "Use at most 500 characters"],
  ])("refuses the portal URL %s", (url, message) => {
    renderAt("/org/acme/api-portals/create");
    type("Portal URL", url);
    expect(screen.getByText(message)).toBeInTheDocument();
  });

  it("takes an http public URL, but checks the other fields", () => {
    renderAt("/org/acme/api-portals/create");
    type("Public URL (optional)", "http://portal.example.com");
    expect(screen.queryByText("Use an http or https URL")).not.toBeInTheDocument();
    type("Public URL (optional)", "ftp://portal.example.com");
    expect(screen.getByText("Use an http or https URL")).toBeInTheDocument();
    type("Portal organization (optional)", "not valid!");
    expect(screen.getByText("Letters, digits, dots, underscores or hyphens")).toBeInTheDocument();
    type("Description (optional)", "x".repeat(1024));
    expect(screen.getByText("Use at most 1023 characters")).toBeInTheDocument();
    type("Name", "x".repeat(256));
    expect(screen.getByText("Use at most 255 characters")).toBeInTheDocument();
    type("Portal access key", "short");
    expect(screen.getByText("A key is 64 hexadecimal characters (0-9, a-f)")).toBeInTheDocument();
  });

  it("shows the server's reason when the add fails, and stays", async () => {
    state.create.mockRejectedValue(
      new Error("This API portal is already registered in the organization"),
    );
    renderAt("/org/acme/api-portals/create");
    type("Name", "Partners");
    type("Portal URL", "https://p.example.com");
    type("Portal access key", KEY);
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Add API Portal" })));
    expect(screen.getByRole("alert")).toHaveTextContent("already registered");
    expect(screen.getByRole("heading", { name: "Add an API Portal" })).toBeInTheDocument();
  });

  it("shows an add in progress", () => {
    state.pending = true;
    renderAt("/org/acme/api-portals/create");
    expect(screen.getByRole("button", { name: "Adding…" })).toBeDisabled();
  });

  it("goes back to the list on Cancel", () => {
    renderAt("/org/acme/api-portals/create");
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByText("At /org/acme/api-portals")).toBeInTheDocument();
  });

  it("sends a user without write access back", () => {
    state.canWrite = false;
    renderAt("/org/acme/api-portals/create");
    expect(screen.getByText("At /org/acme/api-portals")).toBeInTheDocument();
  });
});

describe("editing an API portal", () => {
  beforeEach(() => {
    state.portal = partners;
  });

  it("starts from the saved values, with Save off until something changes", () => {
    renderAt("/org/acme/api-portals/partners/edit");
    expect(screen.getByRole("heading", { name: "Edit Partners" })).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveValue("Partners");
    expect(screen.getByLabelText("Handle")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("sends only what changed, and a new key only when one is entered", async () => {
    state.update.mockResolvedValue(partners);
    renderAt("/org/acme/api-portals/partners/edit");
    type("Name", "Partners EU");
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Save" })));
    expect(state.update).toHaveBeenLastCalledWith({
      params: { orgName: "acme", portalHandle: "partners" },
      body: { name: "Partners EU" },
    });
    expect(screen.getByText("At /org/acme/api-portals/partners")).toBeInTheDocument();
  });

  it("sends a replacement key", async () => {
    state.update.mockResolvedValue(partners);
    renderAt("/org/acme/api-portals/partners/edit");
    type("New portal access key (optional)", KEY);
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Save" })));
    expect(state.update.mock.calls[0][0].body).toEqual({ sharedKey: KEY });
  });

  it("shows a placeholder while loading, and says when the portal is gone or failed to load", () => {
    state.portal = undefined;
    state.isLoading = true;
    const loading = renderAt("/org/acme/api-portals/partners/edit");
    expect(screen.queryByLabelText("Name")).not.toBeInTheDocument();
    loading.unmount();
    state.isLoading = false;
    const gone = renderAt("/org/acme/api-portals/partners/edit");
    expect(screen.getByRole("status")).toHaveTextContent("API Portal not found");
    gone.unmount();
    state.error = new Error("network down");
    renderAt("/org/acme/api-portals/partners/edit");
    expect(screen.getByRole("status")).toHaveTextContent(
      "Couldn't load the API Portal: network down",
    );
  });
});
