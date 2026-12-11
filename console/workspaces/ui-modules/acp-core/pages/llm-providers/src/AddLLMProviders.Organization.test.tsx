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
  templates: { data: undefined as unknown, isLoading: false, error: null as unknown },
  gateways: { error: null as unknown },
  create: { mutateAsync: vi.fn(), isPending: false },
  deploy: { mutateAsync: vi.fn(), isPending: false },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListLLMProviderTemplates: () => hoisted.templates,
  useListGateways: () => hoisted.gateways,
  useCreateLLMProvider: () => hoisted.create,
  useUpdateLLMProviderGatewayConfig: () => hoisted.deploy,
}));

// The real form is covered in shared-component; this stub shows the props the
// page hands it and submits a fixed set of values.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  AddLLMProviderForm: (props: {
    templates: { id: string; name: string }[];
    isLoadingTemplates: boolean;
    errorMessage: string | null;
    missingParamsMessage: string | null;
    isSubmitting: boolean;
    onSubmit: (values: Record<string, unknown>, guardrails: unknown[]) => void;
    onCancel: () => void;
    onDirtyChange: (dirty: boolean) => void;
    showGatewaySettings?: boolean;
  }) => (
    <div>
      {props.showGatewaySettings === false && <div>no gateway settings</div>}
      <div>{`templates: ${props.templates.map((t) => t.name).join(", ")}`}</div>
      {props.isLoadingTemplates && <div>loading templates</div>}
      {props.errorMessage && <div>{`error: ${props.errorMessage}`}</div>}
      {props.isSubmitting && <div>submitting</div>}
      <button onClick={() => props.onDirtyChange(true)}>edit form</button>
      <button
        onClick={() =>
          props.onSubmit(
            {
              displayName: "My OpenAI",
              context: "/my-openai",
              templateId: "openai",
              upstreamUrl: "https://api.openai.com/v1",
              apiKey: "sk-123",
              gatewayIds: ["gw-1"],
            },
            [{ name: "pii-masking", version: "v1", settings: { level: "high" } }],
          )
        }
      >
        submit form
      </button>
      <button
        onClick={() =>
          props.onSubmit(
            {
              displayName: "My OpenAI",
              templateId: "openai",
              upstreamUrl: "https://api.openai.com/v1",
              apiKey: "sk-123",
              gatewayIds: [],
            },
            [],
          )
        }
      >
        submit without gateway
      </button>
      <button onClick={props.onCancel}>cancel form</button>
    </div>
  ),
}));

import { UIModuleStatusProvider } from "@agent-management-platform/views";
import { renderWithProviders } from "./__test__/renderWithProviders";
import { AddLLMProvidersOrganization } from "./AddLLMProviders.Organization";

const renderPage = (
  access: Record<string, boolean> = {},
  gateway: boolean | "checking" = true,
) =>
  renderWithProviders(
    <UIModuleStatusProvider
      value={{
        "ai-gateway": gateway === "checking" ? "checking" : gateway ? "installed" : "not-installed",
      }}
    >
      <AddLLMProvidersOrganization />
    </UIModuleStatusProvider>,
    {
      path: "/org/acme/llm-providers/add",
      route: "/org/:orgId/llm-providers/add",
      access,
    },
  );

const created = { uuid: "new-uuid", id: "my-openai", name: "My OpenAI" };

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.create.mutateAsync.mockReset().mockResolvedValue(created);
  hoisted.deploy.mutateAsync.mockReset().mockResolvedValue({});
  hoisted.templates = {
    data: {
      templates: [
        {
          id: "openai",
          name: "OpenAI",
          metadata: { auth: { type: "api-key", header: "Authorization", valuePrefix: "Bearer " } },
        },
        { id: "anthropic", name: "Anthropic" },
      ],
    },
    isLoading: false,
    error: null,
  };
  hoisted.gateways = { error: null };
  hoisted.create.isPending = false;
  hoisted.deploy.isPending = false;
});

describe("AddLLMProvidersOrganization", () => {
  it("offers the organization's provider templates", () => {
    renderPage();
    expect(screen.getByText("Add LLM Service Provider")).toBeInTheDocument();
    expect(screen.getByText("templates: OpenAI, Anthropic")).toBeInTheDocument();
  });

  it("creates the provider, then deploys it with the chosen gateway settings, and opens it", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "edit form" }));
    fireEvent.click(screen.getByRole("button", { name: "submit form" }));

    await screen.findByText("at /org/acme/llm-providers/view/my-openai");
    const [args] = hoisted.create.mutateAsync.mock.calls[0];
    expect(args.params).toEqual({ orgName: "acme" });
    expect(args.body).toEqual({
      id: "my-openai",
      name: "My OpenAI",
      template: "openai",
      upstream: {
        main: {
          url: "https://api.openai.com/v1",
          auth: { type: "api-key", header: "Authorization", value: "Bearer sk-123" },
        },
      },
      description: undefined,
    });
    const [deploy] = hoisted.deploy.mutateAsync.mock.calls[0];
    expect(deploy.params).toEqual({ orgName: "acme", providerId: "my-openai" });
    expect(deploy.body).toMatchObject({
      context: "/my-openai",
      policies: [
        { name: "pii-masking", version: "v1", paths: [{ path: "/*", methods: ["*"], params: { level: "high" } }] },
      ],
      accessControl: { exceptions: [], mode: "allow_all" },
      gateways: ["gw-1"],
    });
  });

  it("keeps the provider when the deploy fails, says so, and retries with the same settings", async () => {
    hoisted.deploy.mutateAsync
      .mockReset()
      .mockRejectedValueOnce(new Error("gateway 'gw-1' not reachable"))
      .mockResolvedValueOnce({});
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "submit form" }));

    expect(
      await screen.findByText(/The provider My OpenAI was created but not deployed/),
    ).toBeInTheDocument();
    expect(screen.getByText(/gateway 'gw-1' not reachable/)).toBeInTheDocument();
    // Still on the add page, and the provider was not deleted or created again.
    expect(screen.queryByText(/^at /)).not.toBeInTheDocument();
    expect(hoisted.create.mutateAsync).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await screen.findByText("at /org/acme/llm-providers/view/my-openai");
    expect(hoisted.create.mutateAsync).toHaveBeenCalledTimes(1);
    const [first, retry] = hoisted.deploy.mutateAsync.mock.calls.map(([call]) => call);
    expect(retry).toEqual(first);
    expect(retry.body.accessControl).toEqual({ exceptions: [], mode: "allow_all" });
  });

  it("opens an undeployed provider when the user leaves the retry", async () => {
    hoisted.deploy.mutateAsync.mockReset().mockRejectedValue(new Error("boom"));
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "submit form" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open the provider" }));
    expect(screen.getByText("at /org/acme/llm-providers/view/my-openai")).toBeInTheDocument();
  });

  it("holds the form until it is known whether the AI Gateway is on", () => {
    renderPage({}, "checking");
    // A submit now would skip the deploy without saying so.
    expect(screen.queryByRole("button", { name: "submit form" })).not.toBeInTheDocument();
    expect(hoisted.create.mutateAsync).not.toHaveBeenCalled();
  });

  it("creates the core provider alone when no gateway is chosen", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "submit without gateway" }));
    await screen.findByText("at /org/acme/llm-providers/view/my-openai");
    expect(hoisted.create.mutateAsync).toHaveBeenCalledTimes(1);
    expect(hoisted.deploy.mutateAsync).not.toHaveBeenCalled();
  });

  it("creates the core provider alone while the AI Gateway is off", async () => {
    renderPage({}, false);
    expect(screen.getByText("no gateway settings")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "submit form" }));
    await screen.findByText("at /org/acme/llm-providers/view/my-openai");
    expect(hoisted.deploy.mutateAsync).not.toHaveBeenCalled();
  });

  it("stays on the page when the create fails", async () => {
    hoisted.create.mutateAsync.mockReset().mockRejectedValue(new Error("conflict"));
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "submit form" }));
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(hoisted.deploy.mutateAsync).not.toHaveBeenCalled();
    expect(screen.getByText("templates: OpenAI, Anthropic")).toBeInTheDocument();
  });

  it("shows the submitting and loading states", () => {
    hoisted.create.isPending = true;
    hoisted.templates = { data: undefined, isLoading: true, error: null };
    renderPage();
    expect(screen.getByText("submitting")).toBeInTheDocument();
    expect(screen.getByText("loading templates")).toBeInTheDocument();
  });

  it("surfaces template or gateway load errors", () => {
    hoisted.gateways = { error: new Error("gateways unavailable") };
    const { unmount } = renderPage();
    expect(screen.getByText("error: gateways unavailable")).toBeInTheDocument();
    unmount();

    hoisted.templates = { data: undefined, isLoading: false, error: new Error("templates unavailable") };
    renderPage();
    expect(screen.getByText("error: templates unavailable")).toBeInTheDocument();
  });

  it("goes back to the list on cancel", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "cancel form" }));
    expect(screen.getByText("at /org/acme/llm-providers")).toBeInTheDocument();
  });

  it("sends users without write access back to the list", () => {
    renderPage({ llm_provider_write: false });
    expect(screen.getByText("at /org/acme/llm-providers")).toBeInTheDocument();
    expect(screen.queryByText("Add LLM Service Provider")).not.toBeInTheDocument();
  });
});
