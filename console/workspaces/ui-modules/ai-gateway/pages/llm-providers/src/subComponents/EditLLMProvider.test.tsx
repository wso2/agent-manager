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

import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  provider: {
    data: undefined as unknown,
    isLoading: false,
    error: null as unknown,
    refetch: vi.fn(),
  },
  update: { mutateAsync: vi.fn(), isPending: false },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  modelErrorFromError: (e: unknown) =>
    e && typeof e === "object" && typeof (e as { code?: unknown }).code === "string"
      ? e
      : undefined,
  useListModels: () => ({ data: { list: [] }, isLoading: false, error: null }),
  useGetLLMProvider: () => hoisted.provider,
  useUpdateLLMProvider: () => hoisted.update,
}));

import { makeProvider, renderWithProviders } from "../__test__/renderWithProviders";
import { EditLLMProvider } from "./EditLLMProvider";

const renderPage = () =>
  renderWithProviders(<EditLLMProvider />, {
    path: "/org/acme/llm-providers/view/p-1/edit",
    route: "/org/:orgId/llm-providers/view/:providerId/edit",
  });

const nameInput = () => screen.getByLabelText("Name");
const descriptionInput = () => screen.getByLabelText("Description (optional)");

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.provider = {
    data: makeProvider({ description: "Main provider" }),
    isLoading: false,
    error: null,
    refetch: vi.fn(),
  };
  hoisted.update.isPending = false;
  hoisted.update.mutateAsync.mockResolvedValue(makeProvider());
});

describe("EditLLMProvider", () => {
  it("prefills the provider's name and description", () => {
    renderPage();
    expect(screen.getByText("Edit LLM Provider")).toBeInTheDocument();
    expect(nameInput()).toHaveValue("OpenAI Prod");
    expect(descriptionInput()).toHaveValue("Main provider");
  });

  it("saves trimmed values over the full provider and returns to its page", async () => {
    renderPage();
    fireEvent.change(nameInput(), { target: { value: "  OpenAI Primary " } });
    fireEvent.change(descriptionInput(), { target: { value: "   " } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("at /org/acme/llm-providers/view/p-1")).toBeInTheDocument();
    expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", providerId: "p-1" },
      body: { ...makeProvider({ description: "Main provider" }), name: "OpenAI Primary", description: "" },
    });
  });

  it("validates the name as it is typed and on submit", async () => {
    renderPage();
    fireEvent.change(nameInput(), { target: { value: "A" } });
    expect(screen.getByText("Name must be at least 2 characters")).toBeInTheDocument();

    fireEvent.change(nameInput(), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    // The summary above the form repeats the field's message.
    await waitFor(() =>
      expect(screen.getAllByText("Name must be at least 2 characters")).toHaveLength(2),
    );
    expect(hoisted.update.mutateAsync).not.toHaveBeenCalled();
  });

  it("shows the error when the save fails", async () => {
    hoisted.update.mutateAsync.mockRejectedValue(new Error("name already taken"));
    renderPage();
    fireEvent.change(nameInput(), { target: { value: "Duplicate" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("name already taken")).toBeInTheDocument();
  });

  it("makes a provider models only", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("checkbox", { name: "Use for models only" }));
    expect(screen.getByText(/can't switch/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme", providerId: "p-1" },
        body: expect.objectContaining({ exposure: "none", context: "/openai" }),
      }),
    );
  });

  it("explains a refusal to drop a route that LLM proxies use", async () => {
    hoisted.update.mutateAsync.mockRejectedValue({
      code: "PROVIDER_ROUTE_IN_USE",
      message: "the LLM provider's route is used by LLM proxies",
    });
    renderPage();
    fireEvent.click(screen.getByRole("checkbox", { name: "Use for models only" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(
      await screen.findByText(/LLM proxies use this provider's route, so it can't become/),
    ).toBeInTheDocument();
  });

  it("asks for a context when a models-only provider gets its own route", async () => {
    hoisted.provider = {
      data: makeProvider({ exposure: "none", context: "" }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    };
    renderPage();
    expect(screen.queryByLabelText("Context path")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "Use for models only" }));
    const context = screen.getByLabelText("Context path");
    expect(context).toHaveValue("/openai-prod");

    fireEvent.change(context, { target: { value: "/openai/v1" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(
      await screen.findByText("Can't be /openai/v1: the default model endpoint uses it."),
    ).toBeInTheDocument();
    expect(hoisted.update.mutateAsync).not.toHaveBeenCalled();

    fireEvent.change(context, { target: { value: "/openai-eu" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme", providerId: "p-1" },
        body: expect.objectContaining({ exposure: "route", context: "/openai-eu" }),
      }),
    );
  });

  it("returns to the provider on cancel", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByText("at /org/acme/llm-providers/view/p-1")).toBeInTheDocument();
  });

  it("disables the form while saving", () => {
    hoisted.update.isPending = true;
    renderPage();
    expect(screen.getByRole("button", { name: "Saving..." })).toBeDisabled();
    expect(nameInput()).toBeDisabled();
  });

  it("offers a retry when the provider fails to load", () => {
    hoisted.provider = { data: undefined, isLoading: false, error: new Error("gone"), refetch: vi.fn() };
    renderPage();
    expect(screen.getByText("Couldn't load this LLM provider")).toBeInTheDocument();
    expect(screen.getByText("gone")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(hoisted.provider.refetch).toHaveBeenCalled();
  });

  it("shows a placeholder while loading", () => {
    hoisted.provider = { data: undefined, isLoading: true, error: null, refetch: vi.fn() };
    renderPage();
    expect(screen.queryByLabelText("Name")).not.toBeInTheDocument();
    expect(screen.queryByText("Couldn't load this LLM provider")).not.toBeInTheDocument();
  });

  it("lets only the description of a provider created on a gateway be edited", async () => {
    const stored = makeProvider({ description: "Main provider", readOnly: true });
    hoisted.provider = { ...hoisted.provider, data: stored };
    renderPage();
    expect(
      screen.getByText(
        "This provider is managed by the gateway that created it. You can edit its description and create API keys for it here.",
      ),
    ).toBeInTheDocument();
    expect(nameInput()).toBeDisabled();
    expect(descriptionInput()).toBeEnabled();

    fireEvent.change(descriptionInput(), { target: { value: "Edited" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("at /org/acme/llm-providers/view/p-1")).toBeInTheDocument();
    expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1);
    expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", providerId: "p-1" },
      body: { ...stored, name: stored.name, description: "Edited" },
    });
  });

  it("saves the description even when the gateway's name breaks the form's rules", async () => {
    const stored = makeProvider({ name: "x", readOnly: true });
    hoisted.provider = { ...hoisted.provider, data: stored };
    renderPage();

    fireEvent.change(descriptionInput(), { target: { value: "Edited" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.name).toBe("x");
    expect(screen.queryByText("Name must be at least 2 characters")).not.toBeInTheDocument();
  });

  it("clears the description of a provider created on a gateway", async () => {
    const stored = makeProvider({ description: "Main provider", readOnly: true });
    hoisted.provider = { ...hoisted.provider, data: stored };
    renderPage();

    fireEvent.change(descriptionInput(), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.description).toBe("");
  });

  it("keeps the name editable and shows no notice for a provider that is not from a gateway", () => {
    renderPage();
    expect(screen.queryByText(/created on a gateway/)).not.toBeInTheDocument();
    expect(nameInput()).toBeEnabled();
    expect(descriptionInput()).toBeEnabled();
    expect(screen.getByRole("button", { name: "Save" })).toBeInTheDocument();
  });
});
