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

import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { PageTabsProvider, type PageTabOption } from "@agent-management-platform/views";
import type {
  LLMProviderTemplateResponse,
  LLMProviderTemplateTabProps,
} from "@agent-management-platform/types";
import { builtInTemplate, customTemplate, managedStatus } from "../__test__/fixtures";

const hoisted = vi.hoisted(() => ({
  template: undefined as LLMProviderTemplateResponse | undefined,
  loadError: null as unknown,
  canWrite: true,
  updateTemplate: vi.fn(),
  deleteTemplate: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetLLMProviderTemplate: () => ({
    data: hoisted.template,
    isLoading: false,
    error: hoisted.loadError,
  }),
  useUpdateLLMProviderTemplate: () => ({
    mutateAsync: hoisted.updateTemplate,
    isPending: false,
    error: null,
  }),
  useDeleteLLMProviderTemplate: () => ({ mutateAsync: hoisted.deleteTemplate }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
  useConfirmIfUnsaved: () => (action: () => void) => action(),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
}));
vi.mock("@agent-management-platform/views", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
}));

import { TemplateDetail } from "./TemplateDetail";

// A module's tab: shows what the page hands it.
const ModuleTab = (props: Record<string, unknown>) => {
  const { orgName, template, lockReason } = props as unknown as LLMProviderTemplateTabProps;
  return <div>{`module tab for ${orgName}/${template.id}, ${lockReason ?? "open"}`}</div>;
};
const tokenTab: PageTabOption = {
  type: "page-tab",
  id: "token-extraction",
  page: "llm-provider-template",
  label: "Token extraction",
  key: "llm-provider-gateway:token-extraction",
  pluginId: "llm-provider-gateway",
  Component: ModuleTab,
};

const Destination = () => <div>{`at ${useLocation().pathname}`}</div>;

const renderPage = () =>
  render(
    <PageTabsProvider value={[tokenTab]}>
      <MemoryRouter
        initialEntries={["/org/acme/settings/llm-provider-templates/acme-llm"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route
            path="/org/:orgId/settings/llm-provider-templates/:templateId"
            element={<TemplateDetail />}
          />
          <Route path="*" element={<Destination />} />
        </Routes>
      </MemoryRouter>
    </PageTabsProvider>,
  );

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.template = customTemplate();
  hoisted.loadError = null;
  hoisted.canWrite = true;
});

describe("TemplateDetail", () => {
  it("shows the template, and saves a change as the whole template", async () => {
    hoisted.updateTemplate.mockResolvedValue(customTemplate({ name: "Acme v2", updatedAt: "later" }));
    renderPage();

    expect(screen.getByRole("heading", { name: "Acme Inference" })).toBeInTheDocument();
    expect(screen.getByLabelText("Handle")).toBeDisabled();
    const save = screen.getByRole("button", { name: "Save changes" });
    expect(save).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Acme v2" } });
    await act(async () => {
      fireEvent.click(save);
    });

    expect(hoisted.updateTemplate).toHaveBeenCalledTimes(1);
    expect(hoisted.updateTemplate).toHaveBeenCalledWith({
      params: { orgName: "acme", templateId: "acme-llm" },
      body: expect.objectContaining({
        id: "acme-llm",
        name: "Acme v2",
        description: "Acme's inference API",
        metadata: expect.objectContaining({ endpointUrl: "https://api.acme.example/v1" }),
      }),
    });
  });

  it("deletes the template after confirmation and goes back to the list", async () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Delete template" }));
    await act(() => hoisted.addConfirmation.mock.calls[0][0].onConfirm());

    expect(hoisted.deleteTemplate).toHaveBeenCalledWith({ orgName: "acme", templateId: "acme-llm" });
    expect(await screen.findByText("at /org/acme/settings/llm-provider-templates")).toBeInTheDocument();
  });

  it("keeps a built-in template read-only, with no save or delete", () => {
    hoisted.template = builtInTemplate();
    renderPage();

    expect(screen.getByText(/Built-in templates ship with every gateway/)).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    expect(screen.getByLabelText("Description (optional)")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save changes" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete template" })).not.toBeInTheDocument();
  });

  it("lets only the description of a managed template change, and keeps it from being deleted", () => {
    hoisted.template = customTemplate({ managed: managedStatus });
    renderPage();

    expect(screen.getByText(/Managed by the gateway "prod-eu"/)).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    expect(screen.getByLabelText("Endpoint URL")).toBeDisabled();
    expect(screen.getByLabelText("Description (optional)")).toBeEnabled();
    expect(screen.getByRole("button", { name: "Delete template" })).toBeDisabled();
  });

  it("keeps everything read-only for users who can't write templates", () => {
    hoisted.canWrite = false;
    renderPage();

    expect(screen.getByLabelText("Description (optional)")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save changes" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete template" })).not.toBeInTheDocument();
  });

  it("opens a module's tab with the template and why it is locked", () => {
    hoisted.template = builtInTemplate();
    renderPage();

    fireEvent.click(screen.getByRole("tab", { name: "Token extraction" }));
    expect(screen.getByText(/module tab for acme\/openai, Built-in templates/)).toBeInTheDocument();
    expect(screen.queryByLabelText("Name")).not.toBeInTheDocument();
  });

  it("says when the template can't be found", () => {
    hoisted.template = undefined;
    hoisted.loadError = { status: 404 };
    renderPage();

    expect(screen.getByText("Template not found")).toBeInTheDocument();
  });
});
