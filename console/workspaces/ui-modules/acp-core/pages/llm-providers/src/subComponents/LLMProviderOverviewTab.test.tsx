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
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({ panels: [] as unknown[] }));


vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
}));


// The real viewer lazy-loads swagger-ui; show what it was asked to render instead.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  SwaggerSpecViewer: (props: { url?: string; spec?: unknown }) => (
    <div>{props.url ? `swagger url ${props.url}` : `swagger spec ${JSON.stringify(props.spec)}`}</div>
  ),
}));

import type { LLMProviderResponse } from "@agent-management-platform/types";
import { ExternalModuleProvider, type ExternalModule } from "@agent-management-platform/views";
import { makeProvider, renderWithProviders } from "../__test__/renderWithProviders";
import { LLMProviderOverviewTab, type LLMProviderOverviewTabProps } from "./LLMProviderOverviewTab";

const onUpdate = vi.fn();
const onSelectTab = vi.fn();

const renderTab = (
  providerData: LLMProviderResponse | null | undefined,
  props: Partial<LLMProviderOverviewTabProps> = {},
  access: Record<string, boolean> = {},
) =>
  renderWithProviders(
    <ExternalModuleProvider externalPageModules={hoisted.panels as ExternalModule[]}>
    <LLMProviderOverviewTab
      providerData={providerData}
      openapiSpecUrl={undefined}
      orgName="acme"
      providerId="p-1"
      onUpdate={onUpdate}
      isUpdating={false}
      onSelectTab={onSelectTab}
      {...props}
    />
    </ExternalModuleProvider>,
    { access },
  );

beforeEach(() => {
  vi.clearAllMocks();
  onUpdate.mockResolvedValue(makeProvider());
  hoisted.panels = [];
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("LLMProviderOverviewTab", () => {
  it("summarises the provider's connection details", () => {
    renderTab(makeProvider());
    expect(screen.getByText("https://api.openai.com/v1")).toBeInTheDocument();
    expect(screen.getByText("api-key")).toBeInTheDocument();
  });

  it("shows what modules add to the Overview, with the provider and a way to switch tabs", () => {
    hoisted.panels = [
      {
        kind: "component",
        mountPoint: "llm-provider-overview",
        moduleName: "gw:summary",
        component: ((p: {
          orgName: string;
          providerId: string;
          onSelectTab?: (id: string) => void;
        }) => (
          <button onClick={() => p.onSelectTab?.("deployment")}>
            {`gateway summary for ${p.orgName}/${p.providerId}`}
          </button>
        )) as never,
      },
    ];
    renderTab(makeProvider());
    fireEvent.click(screen.getByRole("button", { name: "gateway summary for acme/p-1" }));
    expect(onSelectTab).toHaveBeenCalledWith("deployment");
  });

  describe("OpenAPI resources", () => {
    it("previews the template's spec URL and saves an edited one", async () => {
      renderTab(makeProvider(), { openapiSpecUrl: "https://specs.example.com/openai.yaml" });
      const input = screen.getByPlaceholderText("https://example.com/openapi.json");
      expect(input).toHaveValue("https://specs.example.com/openai.yaml");
      expect(screen.getByText("swagger url https://specs.example.com/openai.yaml")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

      fireEvent.change(input, { target: { value: "https://specs.example.com/v2.json" } });
      fireEvent.click(screen.getByRole("button", { name: "Save" }));
      await waitFor(() =>
        expect(onUpdate).toHaveBeenCalledWith({ openapi: "https://specs.example.com/v2.json" }),
      );
    });

    it("keeps a managed provider's spec URL read-only and says why", () => {
      renderTab(makeProvider({ managed: {
          manager: "ai-gateway",
          managerDisplayName: "AI Gateway",
          managerActive: true,
          sourceLabel: "prod-eu",
          editableFields: ["description"],
      } }), {
        openapiSpecUrl: "https://specs.example.com/openai.yaml",
      });
      expect(screen.getByText(/Managed by AI Gateway from prod-eu/)).toBeInTheDocument();
      expect(screen.getByPlaceholderText("https://example.com/openapi.json")).toBeDisabled();
      expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    });

    it("previews an inline spec and asks for one when empty", () => {
      renderTab(makeProvider({ openapi: '{"openapi":"3.0.0","paths":{}}' }));
      expect(screen.getByText(/swagger spec .*"openapi":"3.0.0"/)).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Download" })).toBeDisabled();

      fireEvent.change(screen.getByPlaceholderText("https://example.com/openapi.json"), {
        target: { value: "" },
      });
      expect(
        screen.getByText("Enter a URL or paste an OpenAPI spec above to preview it here."),
      ).toBeInTheDocument();
    });

    it("shows a save error", async () => {
      onUpdate.mockRejectedValue(new Error("save failed"));
      renderTab(makeProvider());
      fireEvent.change(screen.getByPlaceholderText("https://example.com/openapi.json"), {
        target: { value: "https://x.example.com/spec.json" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("save failed")).toBeInTheDocument();
    });

    it("downloads the spec from its URL", async () => {
      const fetchMock = vi.fn().mockResolvedValue({ ok: true, text: () => Promise.resolve("{}") });
      vi.stubGlobal("fetch", fetchMock);
      const createObjectURL = vi.fn(() => "blob:spec");
      const revokeObjectURL = vi.fn();
      Object.assign(URL, { createObjectURL, revokeObjectURL });
      const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});

      renderTab(makeProvider(), { openapiSpecUrl: "https://specs.example.com/openai.json" });
      fireEvent.click(screen.getByRole("button", { name: "Download" }));

      await waitFor(() => expect(revokeObjectURL).toHaveBeenCalledWith("blob:spec"));
      expect(fetchMock).toHaveBeenCalledWith("https://specs.example.com/openai.json");
      expect(click).toHaveBeenCalled();
      click.mockRestore();
    });

    it("reports a failed download", async () => {
      vi.stubGlobal(
        "fetch",
        vi.fn().mockResolvedValue({ ok: false, status: 404, statusText: "Not Found" }),
      );
      renderTab(makeProvider(), { openapiSpecUrl: "https://specs.example.com/openai.yaml" });
      fireEvent.click(screen.getByRole("button", { name: "Download" }));
      expect(
        await screen.findByText("Failed to download spec: 404 Not Found"),
      ).toBeInTheDocument();
    });
  });

  it("shows the load error, and nothing at all without a provider", () => {
    const { container, rerenderWith } = renderTab(undefined, { error: new Error("not found") });
    expect(screen.getByText("not found")).toBeInTheDocument();
    rerenderWith(
      <LLMProviderOverviewTab
        providerData={undefined}
        openapiSpecUrl={undefined}
        orgName="acme"
        providerId="p-1"
        onUpdate={onUpdate}
        isUpdating={false}
      />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("shows placeholders while loading", () => {
    renderTab(makeProvider(), { isLoading: true });
    expect(screen.queryByText("/openai")).not.toBeInTheDocument();
    expect(screen.queryByText("OpenAPI Resources")).not.toBeInTheDocument();
  });
});
