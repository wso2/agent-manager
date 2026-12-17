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
import type { LLMProviderTemplateResponse } from "@agent-management-platform/types";
import {
  builtInTemplate,
  customTemplate,
  managedStatus,
  renderRoute,
} from "../__test__/fixtures";

const hoisted = vi.hoisted(() => ({
  list: {
    data: undefined as { templates: LLMProviderTemplateResponse[] } | undefined,
    isLoading: false,
    error: null as unknown,
  },
  canWrite: true,
  deleteTemplate: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListLLMProviderTemplates: () => hoisted.list,
  useDeleteLLMProviderTemplate: () => ({ mutateAsync: hoisted.deleteTemplate }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
}));

import { TemplateList } from "./TemplateList";

const renderPage = () =>
  renderRoute(
    "/org/acme/settings/llm-provider-templates",
    "/org/:orgId/settings/llm-provider-templates",
    <TemplateList />,
  );

const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.canWrite = true;
  hoisted.list = {
    data: {
      templates: [
        builtInTemplate(),
        customTemplate(),
        customTemplate({ id: "imported", name: "Imported", managed: managedStatus }),
      ],
    },
    isLoading: false,
    error: null,
  };
});

describe("TemplateList", () => {
  it("lists the organization's templates before the built-ins, marking each kind", () => {
    renderPage();

    const names = screen.getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell")[0].textContent);
    expect(names[0]).toContain("Acme Inference");
    expect(names[1]).toContain("Imported");
    expect(names[2]).toContain("OpenAI");
    expect(within(row("OpenAI")).getByText("Built-in")).toBeInTheDocument();
    expect(within(row("Acme Inference")).getByText("Custom")).toBeInTheDocument();
    expect(within(row("Imported")).getByText("Gateway import")).toBeInTheDocument();
  });

  it("deletes a custom template after confirmation, but never a built-in or managed one", async () => {
    renderPage();

    expect(within(row("OpenAI")).queryByRole("button", { name: /Delete/ })).not.toBeInTheDocument();
    expect(within(row("Imported")).getByRole("button", { name: "Delete Imported" })).toBeDisabled();

    fireEvent.click(within(row("Acme Inference")).getByRole("button", { name: "Delete Acme Inference" }));
    expect(hoisted.addConfirmation).toHaveBeenCalledTimes(1);
    await hoisted.addConfirmation.mock.calls[0][0].onConfirm();
    expect(hoisted.deleteTemplate).toHaveBeenCalledWith({ orgName: "acme", templateId: "acme-llm" });
  });

  it("opens a template and the create page", () => {
    renderPage();

    fireEvent.click(screen.getByText("Acme Inference"));
    expect(screen.getByText("at /org/acme/settings/llm-provider-templates/acme-llm")).toBeInTheDocument();
  });

  it("offers Add template only to users who may write templates", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Add template" }));
    expect(screen.getByText("at /org/acme/settings/llm-provider-templates/create")).toBeInTheDocument();
  });

  it("hides Add template and Delete from readers", () => {
    hoisted.canWrite = false;
    renderPage();

    expect(screen.queryByRole("button", { name: "Add template" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Delete/ })).not.toBeInTheDocument();
  });

  it("filters by name, handle or description", () => {
    renderPage();

    fireEvent.change(screen.getByPlaceholderText("Search templates"), { target: { value: "openai" } });
    expect(screen.getByText("OpenAI")).toBeInTheDocument();
    expect(screen.queryByText("Acme Inference")).not.toBeInTheDocument();

    fireEvent.change(screen.getByPlaceholderText("Search templates"), { target: { value: "nothing" } });
    expect(screen.getByText("No templates found")).toBeInTheDocument();
  });

  it("shows a failed load as an error, not as an empty list", () => {
    hoisted.list = { data: undefined, isLoading: false, error: new Error("boom") };
    renderPage();

    expect(screen.getByText(/Failed to load LLM provider templates/)).toBeInTheDocument();
    expect(screen.queryByText("No templates yet")).not.toBeInTheDocument();
  });

  it("shows a spinner while loading", () => {
    hoisted.list = { data: undefined, isLoading: true, error: null };
    renderPage();

    expect(screen.getByLabelText("Loading LLM provider templates")).toBeInTheDocument();
  });
});
