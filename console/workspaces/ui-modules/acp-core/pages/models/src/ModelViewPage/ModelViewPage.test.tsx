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

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);
// The policy picker has its own tests; adding one policy is enough here.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  PolicyListSection: ({
    title,
    onAdd,
  }: {
    title: string;
    onAdd: (p: { name: string; version: string; settings: Record<string, unknown> }) => void;
  }) => (
    <button
      type="button"
      onClick={() => onAdd({ name: "pii-masking", version: "v1", settings: {} })}
    >
      {`Add to ${title}`}
    </button>
  ),
}));

import { api, query, resetApi } from "../__test__/apiClientMock";
import {
  makeEndpoint,
  makeGateway,
  makeModel,
  makeProvider,
  renderWithProviders,
} from "../__test__/renderWithProviders";
import { PageTabsProvider, type PageTabOption } from "@agent-management-platform/views";
import { ModelViewPage } from "./ModelViewPage";

const deployed = () => makeModel();

const binding = {
  agentName: "support-agent",
  projectName: "care",
  configurationName: "support-llm",
  model: "support-router",
  endpoint: "openai",
};

// The AI Gateway's tabs, as the shell hands them to the page: open while the gateway is on,
// locked (no component, what to turn on) while it is off.
const GATEWAY = { type: "config-module" as const, module: "AI Gateway" };
const gatewayTab = (id: string, label: string, order: number, on: boolean): PageTabOption => ({
  key: `model-gateway:${id}`,
  pluginId: "model-gateway",
  type: "page-tab",
  id,
  page: "model",
  label,
  order,
  ...(on
    ? {
        Component: (p: Record<string, unknown>) => (
          <div>{`${label.toLowerCase()} tab for ${String(p.orgName)}/${String(p.modelId)}`}</div>
        ),
      }
    : { requires: GATEWAY }),
});
const gatewayTabs = (on: boolean) => [
  gatewayTab("policies", "Policies", 10, on),
  gatewayTab("deployments", "Deployments", 20, on),
  gatewayTab("api-keys", "API keys", 30, on),
];

const renderOverview = (access: Record<string, boolean> = {}, gatewayOn = true) =>
  renderWithProviders(
    <PageTabsProvider value={gatewayTabs(gatewayOn)}>
      <ModelViewPage />
    </PageTabsProvider>,
    {
      path: "/org/acme/models/view/support-router",
      route: "/org/:orgId/models/view/:modelId",
      access,
    },
  );

const renderTab = (tab: "Routing" | "Model endpoints", access: Record<string, boolean> = {}) => {
  const result = renderOverview(access);
  fireEvent.click(screen.getByRole("tab", { name: tab }));
  return result;
};

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
  api.providers = query({ providers: [makeProvider("openai-prod")] }) as never;
  api.endpoints = query({
    list: [makeEndpoint("openai", { context: "/openai/v1" })],
  }) as never;
});

describe("ModelViewPage · overview", () => {
  it("lists the target providers as chips, folding past five into +N", () => {
    const targets = ["p1", "p2", "p3", "p4", "p5", "p6", "p7"].map((provider) => ({
      provider,
      name: "gpt-4o",
    }));
    // p1 twice: a provider is listed once however many targets it has.
    api.model = query(
      makeModel({ targets: [{ provider: "p1", name: "gpt-4o-mini" }, ...targets] }),
    ) as never;
    renderOverview();
    expect(screen.getByText("Target providers")).toBeInTheDocument();
    for (const p of ["p1", "p2", "p3", "p4", "p5"]) {
      expect(screen.getAllByText(p)).toHaveLength(1);
    }
    expect(screen.queryByText("p6")).not.toBeInTheDocument();
    expect(screen.getByText("+2")).toBeInTheDocument();
  });

  it("has its own Overview and Routing tabs, then the tabs modules add", () => {
    api.model = query(deployed()) as never;
    renderOverview();
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs).toEqual(["Overview", "Routing", "Policies", "Deployments", "API keys"]);
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("Model name")).toBeInTheDocument();
    // Routing lives on its own tab.
    expect(screen.queryByText("Targets and routing")).not.toBeInTheDocument();
  });

  it("labels the panel with the selected tab", () => {
    api.model = query(deployed()) as never;
    renderOverview();
    const panel = screen.getByRole("tabpanel");
    expect(panel).toHaveAccessibleName("Overview");
    for (const tab of screen.getAllByRole("tab")) {
      expect(tab).toHaveAttribute("aria-controls", panel.id);
    }
    fireEvent.click(screen.getByRole("tab", { name: "Deployments" }));
    expect(screen.getByRole("tabpanel")).toHaveAccessibleName("Deployments");
  });

  it("shows a module's tab with the Model it is on, or what to turn on while it is off", () => {
    api.model = query(deployed()) as never;
    const { unmount } = renderOverview();
    fireEvent.click(screen.getByRole("tab", { name: "Deployments" }));
    expect(screen.getByText("deployments tab for acme/support-router")).toBeInTheDocument();
    unmount();
    renderOverview({}, false);
    fireEvent.click(screen.getByRole("tab", { name: /Policies/ }));
    expect(screen.queryByText(/policies tab for/)).not.toBeInTheDocument();
    expect(screen.getAllByText(/AI Gateway/).length).toBeGreaterThan(0);
  });

  it("shows the targets and routing on the Routing tab to users who can't change it", () => {
    api.model = query(deployed()) as never;
    renderTab("Routing", { model_write: false });
    expect(screen.getByRole("tab", { name: "Routing" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("Targets and routing")).toBeInTheDocument();
  });

  it("lists each target model with its connection, and a routing name only when set", () => {
    api.providers = query({
      providers: [makeProvider("openai-prod"), makeProvider("azure-prod", "route")],
    }) as never;
    api.model = query(
      makeModel({
        targets: [
          { provider: "openai-prod", name: "gpt-4o" },
          { provider: "azure-prod", name: "gpt-4o", alias: "azure-prod" },
        ],
        routing: { policy: { name: "model-weighted-round-robin", version: "v1" } },
      }),
    ) as never;
    renderTab("Routing", { model_write: false });
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers).toContain("Target model");
    expect(headers).toContain("Connection");
    expect(headers).not.toContain("Alias");
    const rows = screen.getAllByRole("row").slice(1);
    expect(within(rows[0]).getByText("gpt-4o")).toBeInTheDocument();
    expect(within(rows[0]).getByText("Default")).toBeInTheDocument();
    expect(within(rows[0]).getByText("Direct")).toBeInTheDocument();
    expect(within(rows[0]).queryByText(/Routing name/)).not.toBeInTheDocument();
    expect(within(rows[1]).getByText("Routing name: azure-prod")).toBeInTheDocument();
    expect(within(rows[1]).getByText("Via provider's route")).toBeInTheDocument();
  });
});

describe("ModelViewPage · Edit model", () => {
  it("offers Edit model, also on a model a gateway created (description only)", () => {
    api.model = query(makeModel()) as never;
    const first = renderOverview({ model_write: true });
    expect(screen.getByRole("link", { name: "Edit model" })).toBeInTheDocument();
    first.unmount();
    const managed = {
      manager: "ai-gateway",
      managerDisplayName: "AI Gateway",
      managerActive: true,
      sourceLabel: "default",
      editableFields: ["description"],
    };
    api.model = query(makeModel({}, { managed })) as never;
    renderOverview({ model_write: true });
    expect(screen.getByRole("link", { name: "Edit model" })).toHaveAttribute(
      "href",
      "/org/acme/models/view/support-router/edit",
    );
  });
});

describe("ModelViewPage · edit in place", () => {
  const save = () => fireEvent.click(screen.getByRole("button", { name: "Save" }));

  it("saves a target change from the Routing tab, and discards one", async () => {
    api.model = query(deployed()) as never;
    api.updateModel.mutateAsync.mockResolvedValue(deployed());
    renderTab("Routing");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    const model = screen.getByLabelText("Model");
    const before = (model as HTMLInputElement).value;
    fireEvent.change(model, { target: { value: "gpt-4.1-mini" } });
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(screen.getByLabelText("Model")).toHaveValue(before);

    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "gpt-4.1-mini" } });
    save();
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalled());
    const call = api.updateModel.mutateAsync.mock.calls[0][0];
    expect(call).toMatchObject({ params: { orgName: "acme", modelId: "support-router" } });
    // [agent-model-binding] No ?force=true until the server honours it.
    expect(call.force).toBeUndefined();
    expect(call.body.spec.targets[0]).toMatchObject({
      provider: "openai-prod",
      name: "gpt-4.1-mini",
    });
    // The rest of the Model goes back as it was.
    expect(call.body.spec.displayName).toBe(deployed().spec.displayName);
  });

  it("keeps a Model with several targets and no routing without routing until it is set", async () => {
    const unrouted = makeModel({
      targets: [
        { provider: "openai-prod", name: "gpt-4o-mini" },
        { provider: "openai-prod", name: "gpt-4.1" },
      ],
    });
    api.model = query(unrouted) as never;
    api.updateModel.mutateAsync.mockResolvedValue(unrouted);
    renderTab("Routing");
    expect(screen.getByText(/None set: every request goes to the first/)).toBeInTheDocument();
    const [first] = screen.getAllByLabelText("Model");
    fireEvent.change(first, { target: { value: "gpt-4o" } });
    save();
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.routing).toBeUndefined();

    fireEvent.change(screen.getByLabelText(/Skip a failing target/), { target: { value: "30" } });
    save();
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(2));
    expect(api.updateModel.mutateAsync.mock.calls[1][0].body.spec.routing).toMatchObject({
      policy: { name: "model-round-robin" },
      params: { suspendDuration: 30 },
    });
  });

  describe("routing policy drawer", () => {
    const twoTargets = (routing?: unknown) =>
      makeModel({
        targets: [
          { provider: "openai-prod", name: "gpt-4o-mini" },
          { provider: "openai-prod", name: "gpt-4.1" },
        ],
        ...(routing ? { routing } : {}),
      });
    const row = (name: string, displayName: string, extra: Record<string, unknown> = {}) => ({
      name,
      displayName,
      version: "1.0.0",
      description: "",
      provider: "hub",
      source: "hub",
      status: "installed",
      categories: ["Routing"],
      isLatest: true,
      parameters: {},
      ...extra,
    });
    const routingCatalog = () =>
      query({
        count: 4,
        data: [
          row("model-round-robin", "Round robin"),
          row("model-weighted-round-robin", "Weighted round robin"),
          row("model-failover", "Failover", {
            version: "2.0.0",
            parameters: {
              type: "object",
              required: ["defaultModel"],
              properties: { defaultModel: { type: "string" } },
            },
          }),
          // Not filed under Routing: the drawer leaves it out.
          row("word-count-guardrail", "Word count", { categories: ["Guardrails"] }),
        ],
      }) as never;
    const openDrawer = (name: RegExp) => fireEvent.click(screen.getByRole("button", { name }));

    it("replaces the dropdown with a drawer that lists only Routing policies", () => {
      api.model = query(twoTargets({ policy: { name: "model-round-robin", version: "v1" } })) as never;
      api.routingPolicies = routingCatalog();
      renderTab("Routing");
      expect(screen.queryByLabelText("Routing policy")).not.toBeInTheDocument();
      expect(screen.getByText("Round robin")).toBeInTheDocument();

      openDrawer(/Change routing policy/);
      expect(screen.getByPlaceholderText("Search routing policies")).toBeInTheDocument();
      expect(screen.getByText("Weighted round robin")).toBeInTheDocument();
      expect(screen.getByText("Failover")).toBeInTheDocument();
      expect(screen.queryByText("Word count")).not.toBeInTheDocument();
    });

    it("switches to a built-in router at once and builds its params from the targets", async () => {
      const model = twoTargets({ policy: { name: "model-round-robin", version: "v1" } });
      api.model = query(model) as never;
      api.routingPolicies = routingCatalog();
      api.updateModel.mutateAsync.mockResolvedValue(model);
      renderTab("Routing");

      openDrawer(/Change routing policy/);
      fireEvent.click(screen.getByText("Weighted round robin"));
      await waitFor(() =>
        expect(screen.queryByPlaceholderText("Search routing policies")).not.toBeInTheDocument(),
      );
      // The weights table belongs to the weighted router.
      expect(screen.getByLabelText("Weight for gpt-4o-mini")).toHaveValue(1);
      save();
      await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
      expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.routing).toEqual({
        policy: { name: "model-weighted-round-robin", version: "v1" },
        params: {
          models: [
            { model: "gpt-4o-mini", weight: 1 },
            { model: "gpt-4.1", weight: 1 },
          ],
        },
      });
    });

    it("configures any other routing policy in the drawer and saves its settings at its major", async () => {
      const model = twoTargets({ policy: { name: "model-round-robin", version: "v1" } });
      api.model = query(model) as never;
      api.routingPolicies = routingCatalog();
      api.updateModel.mutateAsync.mockResolvedValue(model);
      renderTab("Routing");

      openDrawer(/Change routing policy/);
      fireEvent.click(screen.getByText("Failover"));
      const input = (screen.getByText("* Default Model").parentElement as HTMLElement).querySelector(
        "input",
      ) as HTMLInputElement;
      fireEvent.change(input, { target: { value: "gpt-4.1" } });
      fireEvent.click(screen.getByRole("button", { name: "Add" }));

      expect(screen.queryByLabelText(/Skip a failing target/)).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Edit settings" })).toBeInTheDocument();
      save();
      await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
      expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.routing).toEqual({
        policy: { name: "model-failover", version: "v2" },
        params: { defaultModel: "gpt-4.1" },
      });
    });

    it("keeps a saved policy's settings and edits them in the drawer", async () => {
      const model = twoTargets({
        policy: { name: "model-failover", version: "v2" },
        params: { defaultModel: "gpt-4o-mini" },
      });
      api.model = query(model) as never;
      api.routingPolicies = routingCatalog();
      api.updateModel.mutateAsync.mockResolvedValue(model);
      renderTab("Routing");
      expect(screen.getByText("Failover")).toBeInTheDocument();

      openDrawer(/Edit settings/);
      const input = (screen.getByText("* Default Model").parentElement as HTMLElement).querySelector(
        "input",
      ) as HTMLInputElement;
      expect(input).toHaveValue("gpt-4o-mini");
      fireEvent.change(input, { target: { value: "gpt-4.1" } });
      fireEvent.click(screen.getByRole("button", { name: "Save" }));
      // The drawer's Save closes it; the tab's Save sends the Model.
      await waitFor(() =>
        expect(screen.queryByText("* Default Model")).not.toBeInTheDocument(),
      );
      save();
      await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
      expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.routing).toEqual({
        policy: { name: "model-failover", version: "v2" },
        params: { defaultModel: "gpt-4.1" },
      });
    });
  });

  // [agent-model-binding] Restore "asks before a change that affects agents, and forces it on
  // confirm" (a dialog with "Change anyway", then a second save with force: true) with the retry.
  it("shows the agents a refused change affects, with no save-anyway retry", async () => {
    api.model = query(deployed()) as never;
    api.updateModel.mutateAsync.mockRejectedValueOnce({
      code: "MODEL_IN_USE",
      message: "in use",
      additionalData: { affectedBindings: [binding] },
    });
    renderTab("Routing");
    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "gpt-4.1-mini" } });
    save();
    expect(await screen.findByText("Couldn't save the model")).toBeInTheDocument();
    expect(screen.getByText(/support-agent/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Change anyway" })).not.toBeInTheDocument();
    expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1);
  });
});

describe("ModelViewPage · Model endpoints", () => {
  const renderEndpoints = (access: Record<string, boolean> = {}) =>
    renderTab("Model endpoints", access);
  const withPartners = () => {
    api.endpoints = query({
      list: [
        makeEndpoint("openai", { context: "/openai/v1" }),
        makeEndpoint("partners", { displayName: "Partners", context: "/partners/v1" }),
      ],
    }) as never;
  };

  it("has no tab while the default endpoint is the only one", () => {
    api.model = query(makeModel()) as never;
    renderOverview();
    expect(screen.queryByRole("tab", { name: "Model endpoints" })).not.toBeInTheDocument();
  });

  it("is the last of its own tabs once a gateway reports another endpoint", () => {
    withPartners();
    api.model = query(makeModel()) as never;
    renderOverview();
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs.slice(0, 4)).toEqual(["Overview", "Routing", "Model endpoints", "Policies"]);
  });

  it("adds an endpoint in place and saves the model", async () => {
    withPartners();
    api.model = query(makeModel({ endpoints: ["openai"] })) as never;
    renderEndpoints();
    const group = screen.getByRole("group", { name: "Serve on endpoints" });
    expect(within(group).getByRole("checkbox", { name: /openai/ })).toBeChecked();
    fireEvent.click(within(group).getByRole("checkbox", { name: /Partners/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalled());
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.endpoints).toEqual([
      "openai",
      "partners",
    ]);
  });

  it("needs at least one endpoint", () => {
    withPartners();
    api.model = query(makeModel({ endpoints: ["openai"] })) as never;
    renderEndpoints();
    fireEvent.click(screen.getByRole("checkbox", { name: /openai/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("Serve the model on at least one endpoint.")).toBeInTheDocument();
    expect(api.updateModel.mutateAsync).not.toHaveBeenCalled();
  });

  it("is read-only for a model a gateway created, and for readers", () => {
    withPartners();
    const managed = {
      manager: "ai-gateway",
      managerDisplayName: "AI Gateway",
      managerActive: true,
      sourceLabel: "default",
      editableFields: ["description"],
    };
    api.model = query(makeModel({}, { managed })) as never;
    const first = renderEndpoints();
    expect(screen.getByText(/Managed by the gateway "default"/)).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: /Partners/ })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    first.unmount();
    api.model = query(makeModel()) as never;
    renderEndpoints({ model_write: false });
    expect(screen.getByRole("checkbox", { name: /openai/ })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });
});
