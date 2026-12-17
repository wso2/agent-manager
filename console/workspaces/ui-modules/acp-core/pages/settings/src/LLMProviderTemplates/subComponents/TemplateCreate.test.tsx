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

import { act, fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderRoute } from "../__test__/fixtures";

const hoisted = vi.hoisted(() => ({
  createTemplate: vi.fn(),
  pushSnackBar: vi.fn(),
  error: null as unknown,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useCreateLLMProviderTemplate: () => ({
    mutateAsync: hoisted.createTemplate,
    isPending: false,
    error: hoisted.error,
  }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
}));
vi.mock("@agent-management-platform/views", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useSnackBar: () => ({ pushSnackBar: hoisted.pushSnackBar }),
}));

import { TemplateCreate } from "./TemplateCreate";

const renderPage = () =>
  renderRoute(
    "/org/acme/settings/llm-provider-templates/create",
    "/org/:orgId/settings/llm-provider-templates/create",
    <TemplateCreate />,
  );

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

const SPEC = [
  "openapi: 3.0.0",
  "info: { title: Acme, version: '1' }",
  "servers:",
  "  - url: https://api.acme.example/v1",
  "paths: {}",
].join("\n");

const upload = async (text: string, name = "acme.yaml") => {
  const file = new File([text], name, { type: "application/yaml" });
  // jsdom's File has no text(); browsers do.
  Object.defineProperty(file, "text", { value: async () => text });
  await act(async () => {
    fireEvent.change(screen.getByLabelText("Specification file"), { target: { files: [file] } });
  });
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.error = null;
});

describe("TemplateCreate", () => {
  it("keeps Add template disabled until the name, handle and endpoint are set", () => {
    renderPage();
    const add = screen.getByRole("button", { name: "Add template" });

    expect(add).toBeDisabled();
    type("Name", "Acme Inference");
    type("Handle", "acme-llm");
    expect(add).toBeDisabled();
    type("Endpoint URL", "https://api.acme.example/v1");
    expect(add).toBeEnabled();
  });

  it("says what is wrong with a handle", () => {
    renderPage();

    type("Handle", "acme llm");
    expect(screen.getByText("Use letters, numbers, hyphens and underscores only")).toBeInTheDocument();
  });

  it("adds the template, with OpenAI's authentication by default, and opens it", async () => {
    hoisted.createTemplate.mockResolvedValue({ id: "acme-llm" });
    renderPage();

    type("Name", " Acme Inference ");
    type("Handle", "acme-llm");
    type("Endpoint URL", "https://api.acme.example/v1");
    fireEvent.click(screen.getByRole("button", { name: "Add template" }));

    expect(
      await screen.findByText("at /org/acme/settings/llm-provider-templates/acme-llm"),
    ).toBeInTheDocument();
    expect(hoisted.createTemplate).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "acme-llm",
        name: "Acme Inference",
        description: undefined,
        metadata: {
          endpointUrl: "https://api.acme.example/v1",
          logoUrl: undefined,
          openapiSpecUrl: undefined,
          auth: { type: "api-key", header: "Authorization", valuePrefix: "Bearer " },
        },
      },
    });
  });

  it("saves an uploaded specification with the template, in place of the URL", async () => {
    hoisted.createTemplate.mockResolvedValue({ id: "acme-llm" });
    renderPage();

    type("Name", "Acme Inference");
    type("Handle", "acme-llm");
    type("OpenAPI specification URL (optional)", "https://acme.example/openapi.json");
    await upload(SPEC);

    expect(screen.getByText("Uploaded acme.yaml. It replaces the specification URL.")).toBeInTheDocument();
    expect(screen.getByLabelText("OpenAPI specification URL (optional)")).toHaveValue("");
    expect(screen.getByLabelText("Endpoint URL")).toHaveValue("https://api.acme.example/v1");
    expect(hoisted.pushSnackBar).toHaveBeenCalledWith({
      message: "Specification uploaded and endpoint URL added.",
      type: "success",
    });

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Add template" }));
    });
    const { metadata } = hoisted.createTemplate.mock.calls[0][0].body;
    expect(metadata.openapi).toBe(SPEC);
    expect(metadata.openapiSpecUrl).toBeUndefined();
  });

  it("refuses a file that is not an OpenAPI specification, and drops a removed one", async () => {
    hoisted.createTemplate.mockResolvedValue({ id: "acme-llm" });
    renderPage();

    await upload("just some notes", "notes.txt");
    expect(hoisted.pushSnackBar).toHaveBeenCalledWith({
      message: "That file is not a valid OpenAPI specification (JSON or YAML).",
      type: "error",
    });
    expect(screen.queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();

    await upload(SPEC);
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.getByRole("button", { name: "Upload specification file" })).toBeInTheDocument();

    type("Name", "Acme Inference");
    type("Handle", "acme-llm");
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Add template" }));
    });
    expect(hoisted.createTemplate.mock.calls[0][0].body.metadata.openapi).toBeUndefined();
  });

  it("stays on the page and shows why when the API refuses", async () => {
    hoisted.error = { message: "A template with this handle already exists" };
    renderPage();

    expect(screen.getByText("A template with this handle already exists")).toBeInTheDocument();
  });

  it("goes back to the list on Cancel", () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByText("at /org/acme/settings/llm-provider-templates")).toBeInTheDocument();
  });
});
