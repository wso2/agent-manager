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

import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import { GatewayIdentityProvidersCard } from "./GatewayIdentityProvidersCard";

const listIdentityProviders = vi.hoisted(() => vi.fn());

// Only the list is mocked: the card saves nothing, so any other hook it called would be undefined.
vi.mock("@agent-management-platform/api-client", () => ({
  useListIdentityProviders: listIdentityProviders,
}));

vi.mock("@agent-management-platform/views", async (importOriginal) => {
  const React = await import("react");
  const { TextInput } = await importOriginal<typeof import("@agent-management-platform/views")>();
  return {
    TextInput,
    DrawerWrapper: ({ open, children }: { open: boolean; children: React.ReactNode }) =>
      open ? React.createElement("div", { role: "dialog" }, children) : null,
    DrawerHeader: ({ title }: { title: string }) => React.createElement("h2", null, title),
    DrawerContent: ({ children }: { children: React.ReactNode }) =>
      React.createElement("div", null, children),
    StateNotice: ({
      title,
      description,
      actions,
    }: {
      title: string;
      description: string;
      actions?: React.ReactNode;
    }) => React.createElement("div", null, title, " ", description, actions),
  };
});

vi.mock("@agent-management-platform/shared-component", () => ({
  CommandBlock: ({ display, copyLabel }: { display: string; copyLabel: string }) => (
    <div>
      <pre data-testid={copyLabel}>{display}</pre>
      <button type="button">Copy {copyLabel}</button>
    </div>
  ),
  getAcpChartRegistry: () => "",
  getAgentManagerUrl: () => "https://acp.example.com",
  getInstalledChartVersion: () => "2.1.0",
  shellQuote: (s: string) => s,
}));

const tomlEntry = [
  "[[policy_configurations.jwtauth_v1.keymanagers]]",
  'name = "internal"',
  'issuer = "https://internal.example.com"',
  "[policy_configurations.jwtauth_v1.keymanagers.jwks.remote]",
  'uri = "https://internal.example.com/jwks"',
  "skipTlsVerify = true",
].join("\n");

const corp = {
  id: "corp",
  displayName: "Corp IdP",
  issuer: "https://idp.example.com/oauth2/token",
  jwksUri: "https://idp.example.com/oauth2/jwks",
  jwksSkipTlsVerify: false,
};
const internal = {
  id: "internal",
  displayName: "Internal",
  issuer: "https://internal.example.com",
  jwksUri: "https://internal.example.com/jwks",
  jwksSkipTlsVerify: true,
};
const noJwks = { id: "partial", displayName: "No JWKS", issuer: "https://partial.example.com" };

const listing = (list: unknown[], extra: Record<string, unknown> = {}) => {
  listIdentityProviders.mockReturnValue({
    data: { count: list.length, list },
    isLoading: false,
    error: null,
    ...extra,
  });
};

const renderCard = (access: Record<string, boolean> = {}) =>
  render(
    <FeatureManagementProvider
      featureFlags={{}}
      featureAccess={{ gateway_write: true, identity_provider_read: true, ...access }}
    >
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <GatewayIdentityProvidersCard orgId="acme" gatewayName="edge" />
      </MemoryRouter>
    </FeatureManagementProvider>,
  );

const openDrawer = () => {
  fireEvent.click(screen.getByRole("button", { name: "Add identity provider" }));
  return screen.getByRole("dialog");
};

const pick = (drawer: HTMLElement, name: string) => {
  fireEvent.mouseDown(within(drawer).getByRole("combobox"));
  fireEvent.click(screen.getByRole("option", { name }));
};

afterEach(() => {
  cleanup();
  listIdentityProviders.mockReset();
});

describe("GatewayIdentityProvidersCard", () => {
  it("is offered to members who can change gateways and read identity providers", () => {
    listing([corp]);
    renderCard();
    expect(screen.getByText("Identity providers")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add identity provider" })).toBeInTheDocument();
  });

  it.each([
    ["gateway_write", "without gateway write access"],
    ["identity_provider_read", "without identity provider read access"],
  ])("is hidden %s", (key) => {
    listing([corp]);
    renderCard({ [key]: false });
    expect(screen.queryByText("Identity providers")).not.toBeInTheDocument();
  });

  it("reads the identity providers only once the drawer opens", () => {
    listing([corp]);
    renderCard();
    expect(listIdentityProviders).toHaveBeenLastCalledWith(
      { orgName: "acme" },
      expect.objectContaining({ enabled: false }),
    );
    openDrawer();
    expect(listIdentityProviders).toHaveBeenLastCalledWith(
      { orgName: "acme" },
      expect.objectContaining({ enabled: true }),
    );
  });

  it("gives the picked identity provider's Helm values and upgrade first, and nothing else", () => {
    listing([corp, internal]);
    renderCard();
    const drawer = openDrawer();
    expect(within(drawer).queryByRole("tab")).not.toBeInTheDocument();

    pick(drawer, "Internal");

    expect(within(drawer).getByRole("tab", { name: "Kubernetes (Helm)" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(within(drawer).getByText(/Add this to/)).toHaveTextContent(
      "Add this to identity-providers.yaml:",
    );
    expect(within(drawer).getByTestId("Helm values").textContent).toBe(
      [
        "aigw:",
        "  gateway:",
        "    config:",
        "      policy_configurations:",
        "        jwtauth_v1:",
        "          keymanagers:",
        "            - issuer: acp",
        "              name: acp",
        "              jwks:",
        "                remote:",
        '                  uri: "https://acp.example.com/auth/external/jwks.json"',
        "                  skipTlsVerify: false",
        '            - name: "internal"',
        '              issuer: "https://internal.example.com"',
        "              jwks:",
        "                remote:",
        '                  uri: "https://internal.example.com/jwks"',
        "                  skipTlsVerify: true",
      ].join("\n"),
    );
    // The release, chart and namespace the setup steps installed it with.
    expect(within(drawer).getByTestId("upgrade command").textContent).toBe(
      [
        "helm upgrade edge oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway " +
          "--version 2.1.0 -n gateways \\",
        "  --reuse-values -f identity-providers.yaml",
      ].join("\n"),
    );
    // --reuse-values keeps a list the file leaves out, so removing the last one needs [].
    expect(within(drawer).getByText(/To stop accepting its tokens/)).toHaveTextContent(
      "To stop accepting its tokens, delete its entry and upgrade again. If no entries are " +
        "left, keep keymanagers: [] in the file.",
    );
    // There is nothing to submit: the drawer only closes.
    expect(within(drawer).queryByRole("button", { name: /^(Add|Save)$/ })).not.toBeInTheDocument();
    expect(within(drawer).getByRole("button", { name: "Close" })).toBeInTheDocument();
  });

  it("gives a Docker gateway the template its config is rendered from, and the recreate", () => {
    listing([internal]);
    renderCard();
    const drawer = openDrawer();
    pick(drawer, "Internal");

    fireEvent.click(within(drawer).getByRole("tab", { name: "Docker" }));

    expect(within(drawer).getByText(/Add this entry to/)).toHaveTextContent(
      "Add this entry to choreo-ai-gateway-<version>/gateway/config.toml.tmpl:",
    );
    expect(within(drawer).getByText(/Then recreate the gateway in/)).toHaveTextContent(
      "Then recreate the gateway in choreo-ai-gateway-<version>/gateway-standalone, which " +
        "renders its config from that file:",
    );
    expect(within(drawer).getByTestId("identity provider entry").textContent).toBe(tomlEntry);
    expect(within(drawer).getByTestId("recreate command").textContent).toBe(
      "docker compose up -d --force-recreate --wait",
    );
    expect(within(drawer).queryByTestId("Helm values")).not.toBeInTheDocument();
  });

  it("gives any other gateway the config.toml entry and a restart", () => {
    listing([internal]);
    renderCard();
    const drawer = openDrawer();
    pick(drawer, "Internal");

    fireEvent.click(within(drawer).getByRole("tab", { name: "config.toml" }));

    expect(within(drawer).getByText(/then restart the/)).toHaveTextContent(
      "Add this entry to the gateway's config.toml, then restart the gateway:",
    );
    expect(within(drawer).getByTestId("identity provider entry").textContent).toBe(tomlEntry);
    expect(
      within(drawer).getByRole("button", { name: "Copy identity provider entry" }),
    ).toBeInTheDocument();
  });

  it("leaves out identity providers without an issuer and a JWKS URI, and says so", () => {
    listing([corp, noJwks]);
    renderCard();
    const drawer = openDrawer();
    fireEvent.mouseDown(within(drawer).getByRole("combobox"));

    expect(screen.getByRole("option", { name: "Corp IdP" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "No JWKS" })).not.toBeInTheDocument();
    expect(
      within(drawer).getByText("Identity providers without an issuer and a JWKS URI are not listed."),
    ).toBeInTheDocument();
  });

  it("sends the member to the identity providers page when there is none to add", () => {
    listing([noJwks]);
    renderCard();
    const drawer = openDrawer();

    expect(within(drawer).getByText(/No identity providers to add/)).toBeInTheDocument();
    expect(within(drawer).getByRole("link", { name: "Go to identity providers" })).toHaveAttribute(
      "href",
      "/org/acme/identity-providers",
    );
    expect(within(drawer).queryByRole("combobox")).not.toBeInTheDocument();
  });

  it("shows a spinner while the identity providers load", () => {
    listing([], { data: undefined, isLoading: true });
    renderCard();
    const drawer = openDrawer();

    expect(
      within(drawer).getByRole("progressbar", { name: "Loading identity providers" }),
    ).toBeInTheDocument();
    expect(within(drawer).queryByRole("combobox")).not.toBeInTheDocument();
  });

  it("says when the identity providers can't be loaded", () => {
    listing([], { data: undefined, error: new Error("boom") });
    renderCard();
    const drawer = openDrawer();

    expect(within(drawer).getByText(/Couldn't load the identity providers/)).toBeInTheDocument();
  });

  it("starts afresh after closing", () => {
    listing([corp]);
    renderCard();
    let drawer = openDrawer();
    pick(drawer, "Corp IdP");
    fireEvent.click(within(drawer).getByRole("tab", { name: "Docker" }));
    fireEvent.click(within(drawer).getByRole("button", { name: "Close" }));

    drawer = openDrawer();
    expect(within(drawer).queryByRole("tab")).not.toBeInTheDocument();
    pick(drawer, "Corp IdP");
    expect(within(drawer).getByRole("tab", { name: "Kubernetes (Helm)" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });
});
