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

import { useEffect } from "react";
import { fireEvent, render, screen, waitFor, within, cleanup } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  AgentExternalIdentity,
  AgentResponse,
} from "@agent-management-platform/types";
const h = vi.hoisted(() => ({
  agent: undefined as AgentResponse | undefined,
  loading: false,
  error: null as unknown,
  canWrite: true,
  canReadProviders: true,
  legacy: false as boolean | undefined,
  save: vi.fn(),
  refetch: vi.fn(),
  guard: vi.fn(),
  providers: [] as { displayName: string; issuer: string }[],
}));
vi.mock("@agent-management-platform/api-client", () => ({
  useRouteAgent: () => ({
    data: h.agent,
    isLoading: h.loading,
    error: h.error,
    refetch: h.refetch,
  }),
  useUpdateAgent: () => ({ mutate: h.save, isPending: false, error: null }),
  useListIdentityProviders: () => ({ data: { list: h.providers } }),
  extractServerErrorMessage: () => "Could not save",
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useIdentityProviderFeatures: () => ({ canView: h.canReadProviders }),
  useResourceAccess: () => ({ canWrite: h.canWrite }),
}));
vi.mock("@agent-management-platform/views", async (original) => ({
  ...(await original<object>()),
  useIsUIModuleInstalled: () => h.legacy,
}));
vi.mock("@agent-management-platform/shared-component", async (original) => ({
  ...(await original<object>()),
  OverviewPanels: () => null,
  useUnsavedChangesGuard: (dirty: boolean) => {
    h.guard(dirty);
    return { allowNavigation: (fn: () => void) => fn() };
  },
}));
vi.mock("./AgentIdentitySection", () => ({
  AgentIdentitySection: ({
    value,
    onChange,
    onValidityChange,
  }: {
    value: AgentExternalIdentity;
    onChange: (v: AgentExternalIdentity) => void;
    onValidityChange: (v: boolean) => void;
  }) => {
    useEffect(() => onValidityChange(true), [onValidityChange]);
    return (
      <>
        <span>{value.issuer ? `issuer ${value.issuer}` : "no issuer yet"}</span>
        <button
          onClick={() =>
            onChange({
              ...value,
              issuer: value.issuer || "https://configured.example.com",
              claims: [{ claim: "sub", value: " updated " }],
            })
          }
        >
          Change identity
        </button>
      </>
    );
  },
}));
import { ExternalIdentityPage } from "./ExternalIdentityPage";
import { useCoreAgentIdentity, useCoreAgentIdentityEdit } from "./identityActivation";
const identity: AgentExternalIdentity = {
  source: "trusted_idp",
  issuer: "https://issuer.example.com",
  claims: [{ claim: "sub", value: "agent-one" }],
};
const Location = () => {
  const l = useLocation();
  return <div>at {l.pathname}</div>;
};
function pageElement(edit = false) {
  return (
    <MemoryRouter
      initialEntries={[
        "/org/acme/project/shop/agents/bot/agent-id" + (edit ? "/edit" : ""),
      ]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route
          path="/org/:orgId/project/:projectId/agents/:agentId/agent-id"
          element={<ExternalIdentityPage />}
        />
        <Route
          path="/org/:orgId/project/:projectId/agents/:agentId/agent-id/edit"
          element={<ExternalIdentityPage edit />}
        />
        <Route path="*" element={<Location />} />
      </Routes>
    </MemoryRouter>
  );
}
const page = (edit = false) => render(pageElement(edit));
beforeEach(() => {
  vi.clearAllMocks();
  h.agent = {
    name: "bot",
    displayName: "Bot",
    description: "description",
    labels: { team: "support" },
    provisioning: { type: "external" },
    identity,
  } as unknown as AgentResponse;
  h.loading = false;
  h.error = null;
  h.canWrite = true;
  h.canReadProviders = true;
  h.legacy = false;
  h.providers = [{ displayName: "Example IdP", issuer: identity.issuer }];
});
describe("External identity view and edit", () => {
  it("shows issuer and claims without requiring the Thunder module", () => {
    page();
    expect(screen.getByText(identity.issuer)).toBeInTheDocument();
    expect(screen.getByText("agent-one")).toBeInTheDocument();
    expect(screen.queryByText("Roles")).not.toBeInTheDocument();
    const card = screen.getByRole("region", { name: "Agent identity" });
    expect(within(card).getByText("Example IdP")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Edit identity" }),
    ).toHaveAttribute(
      "href",
      "/org/acme/project/shop/agents/bot/agent-id/edit",
    );
    // The edit action sits in the page header, not inside the card.
    expect(
      within(card).queryByRole("link", { name: "Edit identity" }),
    ).not.toBeInTheDocument();
  });
  it("keeps Edit identity the primary header action and Configure identity secondary", () => {
    page();
    expect(screen.getByRole("link", { name: "Edit identity" })).toHaveClass("MuiButton-contained");
    cleanup();
    h.agent!.identity = undefined;
    page();
    expect(screen.getByRole("link", { name: "Configure identity" })).toHaveClass("MuiButton-outlined");
  });
  it("allows read-only viewing and denies the edit route", () => {
    h.canWrite = false;
    page(true);
    expect(screen.getByText(identity.issuer)).toBeInTheDocument();
    expect(
      screen.queryByRole("link", { name: "Edit identity" }),
    ).not.toBeInTheDocument();
  });
  it("shows loading and retryable errors", () => {
    h.agent = undefined;
    h.loading = true;
    const view = page();
    expect(screen.getByLabelText("Loading agent identity")).toBeInTheDocument();
    view.unmount();
    h.loading = false;
    h.error = new Error("offline");
    page();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(h.refetch).toHaveBeenCalledOnce();
  });
  it("keeps an unsaved identity draft after a background refresh error", () => {
    const view = page(true);
    fireEvent.click(screen.getByRole("button", { name: "Change identity" }));
    expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
    h.error = new Error("offline");
    view.rerender(pageElement(true));
    expect(screen.getByText("Could not refresh agent identity")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(h.refetch).toHaveBeenCalledOnce();
    h.error = null;
    view.rerender(pageElement(true));
    expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
  });
  it("offers configuration when identity is absent", () => {
    h.agent!.identity = undefined;
    page();
    expect(
      screen.getByText("No external identity configured"),
    ).toBeInTheDocument();
    expect(
      within(screen.getByRole("region", { name: "Agent identity" })).getByRole(
        "link",
        { name: "Configure identity" },
      ),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole("link", { name: "Configure identity" }),
    ).toHaveLength(1);
  });
  it("keeps saved identity readable when the provider list is unavailable", () => {
    h.providers = [];
    page();
    expect(screen.getByText("Trusted identity provider")).toBeInTheDocument();
    expect(screen.getByText(identity.issuer)).toBeInTheDocument();
    expect(screen.getByText("agent-one")).toBeInTheDocument();
  });
  it("does not offer setup to a read-only user", () => {
    h.agent!.identity = undefined;
    h.canWrite = false;
    page();
    expect(
      screen.queryByRole("link", { name: "Configure identity" }),
    ).not.toBeInTheDocument();
  });
  it("does not require identity provider access to display a saved identity", () => {
    h.canReadProviders = false;
    page();
    expect(screen.getByText("Trusted identity provider")).toBeInTheDocument();
    expect(screen.getByText(identity.issuer)).toBeInTheDocument();
  });
  it("preserves metadata and normalizes claim values on save", async () => {
    page(true);
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Change identity" }));
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(h.save).toHaveBeenCalledOnce());
    expect(h.save.mock.calls[0][0]).toEqual({
      params: { orgName: "acme", projName: "shop", agentName: "bot" },
      body: {
        displayName: "Bot",
        description: "description",
        labels: { team: "support" },
        identity: { ...identity, claims: [{ claim: "sub", value: "updated" }] },
      },
    });
    expect(h.guard).toHaveBeenLastCalledWith(true);
  });
  it("sets an agent without an identity up from an empty one, and saves it", async () => {
    h.agent!.identity = undefined;
    page(true);
    expect(screen.getByText("Configure agent identity")).toBeInTheDocument();
    expect(screen.getByText("no issuer yet")).toBeInTheDocument();
    // Nothing typed yet: nothing to save, and nothing lost by leaving.
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
    expect(h.guard).toHaveBeenLastCalledWith(false);
    fireEvent.click(screen.getByRole("button", { name: "Change identity" }));
    expect(h.guard).toHaveBeenLastCalledWith(true);
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(h.save).toHaveBeenCalledOnce());
    expect(h.save.mock.calls[0][0].body.identity).toEqual({
      source: "trusted_idp",
      issuer: "https://configured.example.com",
      claims: [{ claim: "sub", value: "updated" }],
    });
  });
  it("does not count an untouched setup as a change when the agent is read again", () => {
    h.agent!.identity = undefined;
    const { rerender } = page(true);
    expect(h.guard).toHaveBeenLastCalledWith(false);
    // Another session saved an identity: the read has one, the draft is still the untouched setup.
    h.agent = { ...h.agent!, identity } as AgentResponse;
    rerender(pageElement(true));
    expect(h.guard).toHaveBeenLastCalledWith(false);
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  });
  it("cancels without a write", () => {
    page(true);
    fireEvent.click(screen.getByRole("button", { name: "Change identity" }));
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(h.save).not.toHaveBeenCalled();
    expect(screen.getByText(identity.issuer)).toBeInTheDocument();
  });
  it("leaves module-owned identities to the module", () => {
    h.agent!.identity = { ...identity, source: "acp_managed" };
    page();
    expect(
      screen.getByText("at /org/acme/project/shop/agents/bot"),
    ).toBeInTheDocument();
  });
});
describe("Core Agent ID tab activation", () => {
  const Probe = () => {
    const active = useCoreAgentIdentity();
    return <div>{String(active)}</div>;
  };
  it.each([
    [true, "trusted_idp", true],
    [false, "trusted_idp", true],
    [true, undefined, false],
    [false, undefined, true],
    [undefined, undefined, undefined],
    [false, "acp_managed", false],
    [false, "identity_only", false],
  ] as const)("legacy=%s source=%s -> %s", (legacy, source, expected) => {
    h.legacy = legacy;
    h.agent!.identity = source ? { ...identity, source } : undefined;
    render(<Probe />);
    expect(screen.getByText(String(expected))).toBeInTheDocument();
  });
  it("waits while the agent loads", () => {
    h.loading = true;
    render(<Probe />);
    expect(screen.getByText("undefined")).toBeInTheDocument();
  });
});
describe("Core Agent ID edit route activation", () => {
  const Probe = () => <div>{String(useCoreAgentIdentityEdit())}</div>;
  it("keeps external setup reachable alongside the legacy module", () => {
    h.legacy = true;
    h.agent!.identity = undefined;
    render(<Probe />);
    expect(screen.getByText("true")).toBeInTheDocument();
  });
});
