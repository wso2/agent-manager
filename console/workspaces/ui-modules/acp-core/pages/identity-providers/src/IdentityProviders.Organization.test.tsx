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

vi.setConfig({ testTimeout: 30000 });

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("./__test__/api")).apiClientMock(),
);

import { api, registeringIdentityProvider, provisionIdentityProvider, resetApi } from "./__test__/api";
import { renderAt } from "./__test__/render";
import { IdentityProvidersOrganization } from "./IdentityProviders.Organization";
import { identityProvidersPlugin } from "./plugin";

const LIST = "/org/acme/identity-providers";
const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

beforeEach(() => {
  vi.clearAllMocks();
  resetApi();
});

describe("the identity providers list", () => {
  it("lists each identity provider with its type", () => {
    renderAt(<IdentityProvidersOrganization />, LIST);
    expect(screen.getByText("Identity Providers")).toBeInTheDocument();
    expect(within(row("Production")).getByText("ThunderID")).toBeInTheDocument();
    expect(within(row("Partner")).getByText("Identity server managed")).toBeInTheDocument();
  });

  it("marks the identity providers agents take their identity from", () => {
    api.list.data = {
      count: 2,
      list: [
        { ...registeringIdentityProvider, agentId: { enabled: true, claims: ["oid", "tid"] } },
        provisionIdentityProvider,
      ],
    };
    renderAt(<IdentityProvidersOrganization />, LIST);
    expect(within(row("Production")).getByText("AgentID")).toBeInTheDocument();
    expect(within(row("Partner")).queryByText("AgentID")).not.toBeInTheDocument();
  });

  it("searches by name, endpoint and type", () => {
    renderAt(<IdentityProvidersOrganization />, LIST);
    const search = screen.getByPlaceholderText("Search identity providers");
    fireEvent.change(search, { target: { value: "identity server" } });
    expect(screen.queryByText("Production")).not.toBeInTheDocument();
    expect(screen.getByText("Partner")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "idp.example.com" } });
    expect(screen.getByText("Production")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "nothing" } });
    expect(screen.getByText("No identity providers match your search")).toBeInTheDocument();
  });

  it("offers to add one from the header, or from the empty state", () => {
    const { unmount } = renderAt(<IdentityProvidersOrganization />, LIST);
    fireEvent.click(screen.getByRole("button", { name: "Add identity provider" }));
    expect(screen.getByText("Add Identity Provider")).toBeInTheDocument();
    unmount();

    api.list = { data: { count: 0, list: [] }, isLoading: false, error: null };
    renderAt(<IdentityProvidersOrganization />, LIST);
    expect(screen.getByText("No identity providers yet")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Add identity provider" })).toHaveLength(1);
  });

  it("offers no add without create access", () => {
    renderAt(<IdentityProvidersOrganization />, LIST, { identity_provider_create: false });
    expect(screen.queryByRole("button", { name: "Add identity provider" })).not.toBeInTheDocument();
  });

  it("says why the list did not load", () => {
    api.list = { data: undefined, isLoading: false, error: new Error("The server is down.") };
    renderAt(<IdentityProvidersOrganization />, LIST);
    expect(
      screen.getByText(/Failed to load identity providers. The server is down./),
    ).toBeInTheDocument();
  });

  it("opens an identity provider's page from its row", () => {
    renderAt(<IdentityProvidersOrganization />, LIST);
    fireEvent.click(screen.getByText("Production"));
    expect(screen.getByText("Back to identity providers")).toBeInTheDocument();
  });

  it("deletes one after confirmation", async () => {
    renderAt(<IdentityProvidersOrganization />, LIST);
    fireEvent.click(screen.getByRole("button", { name: "Delete Partner" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(/This removes "Partner" from the platform/),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(api.remove.mutate).toHaveBeenCalledWith(
        { orgName: "acme", identityProviderId: "partner" },
        expect.anything(),
      ),
    );
    expect(screen.getByText("Production")).toBeInTheDocument();
  });

  it("warns, before deleting, that an identity provider configured for AgentID is locked while agents use it", async () => {
    api.list.data = {
      count: 1,
      list: [{ ...registeringIdentityProvider, agentId: { enabled: true, claims: ["oid"] } }],
    };
    renderAt(<IdentityProvidersOrganization />, LIST);
    fireEvent.click(screen.getByRole("button", { name: "Delete Production" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(/configured for AgentID, so it cannot be deleted while agents/),
    ).toBeInTheDocument();
  });

  it("offers no delete without delete access", () => {
    renderAt(<IdentityProvidersOrganization />, LIST, { identity_provider_delete: false });
    expect(screen.queryByRole("button", { name: "Delete Partner" })).not.toBeInTheDocument();
  });
});

describe("an identity provider's page", () => {
  const VIEW = `${LIST}/view/prod`;

  it("shows how the platform registers applications there, without the secret", () => {
    renderAt(<IdentityProvidersOrganization />, VIEW);
    expect(screen.getByText("Production")).toBeInTheDocument();
    expect(screen.getByText("Managed in the platform")).toBeInTheDocument();
    expect(screen.getByText("https://idp.example.com/register")).toBeInTheDocument();
    expect(screen.getByText("https://idp.example.com/authorize")).toBeInTheDocument();
    expect(screen.getByText("Client Credentials")).toBeInTheDocument();
    expect(screen.getByText("Client credentials · amp-provisioner")).toBeInTheDocument();
    expect(screen.getByText("dcr")).toBeInTheDocument();
    expect(screen.getByText("https://idp.example.com/api")).toBeInTheDocument();
  });

  it("shows the claims that identify an agent when used for agent identity", () => {
    renderAt(<IdentityProvidersOrganization />, VIEW);
    expect(screen.queryByText("Claims That Identify an Agent")).not.toBeInTheDocument();
    api.get.data = { ...registeringIdentityProvider, agentId: { enabled: true, claims: ["oid", "tid"] } };
    renderAt(<IdentityProvidersOrganization />, VIEW);
    expect(screen.getByText("Claims That Identify an Agent")).toBeInTheDocument();
    expect(screen.getByText("oid, tid")).toBeInTheDocument();
  });

  it("shows the description when there is one", () => {
    api.get.data = { ...registeringIdentityProvider, description: "The production tenant" };
    renderAt(<IdentityProvidersOrganization />, VIEW);
    expect(screen.getByText("Description")).toBeInTheDocument();
    expect(screen.getByText("The production tenant")).toBeInTheDocument();
  });

  it("says every grant is allowed when none is narrowed, and names the method alone", () => {
    api.get.data = {
      ...registeringIdentityProvider,
      authorizationEndpoint: undefined,
      provisioning: {
        ...registeringIdentityProvider.provisioning!,
        supportedGrantTypes: [],
        authMethod: "api_key",
        clientId: undefined,
        scopes: [],
        resource: undefined,
      },
    };
    renderAt(<IdentityProvidersOrganization />, VIEW);
    expect(
      screen.getByText("Every grant type this identity provider supports"),
    ).toBeInTheDocument();
    expect(screen.getByText("API key")).toBeInTheDocument();
    expect(screen.queryByText("Authorization Endpoint")).not.toBeInTheDocument();
  });

  it("shows a provision identity provider's applications as the identity server's", () => {
    api.get.data = provisionIdentityProvider;
    renderAt(<IdentityProvidersOrganization />, VIEW);
    expect(screen.getByText("Managed in the identity server")).toBeInTheDocument();
    expect(screen.queryByText("Registration Endpoint")).not.toBeInTheDocument();
  });

  it("copies an endpoint", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    renderAt(<IdentityProvidersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Copy token endpoint" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("https://idp.example.com/token"));
    expect(await screen.findByText("Token Endpoint copied to clipboard")).toBeInTheDocument();
  });

  it("says when an endpoint could not be copied", async () => {
    Object.assign(navigator, {
      clipboard: { writeText: vi.fn().mockRejectedValue(new Error("denied")) },
    });
    renderAt(<IdentityProvidersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Copy token endpoint" }));
    expect(await screen.findByText("Failed to copy token endpoint")).toBeInTheDocument();
  });

  it("opens the edit page", () => {
    renderAt(<IdentityProvidersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Edit identity provider" }));
    expect(screen.getByText("Edit Identity Provider")).toBeInTheDocument();
  });

  it("deletes it after confirmation, then returns to the list", async () => {
    api.remove.mutate.mockImplementation((_vars, options) => options?.onSuccess?.());
    renderAt(<IdentityProvidersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.getByText("Identity Providers")).toBeInTheDocument());
  });

  it("offers neither edit nor delete without access", () => {
    renderAt(<IdentityProvidersOrganization />, VIEW, {
      identity_provider_update: false,
      identity_provider_delete: false,
    });
    expect(
      screen.queryByRole("button", { name: "Edit identity provider" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("Delete This Identity Provider")).not.toBeInTheDocument();
  });

  it("offers a retry when it did not load", () => {
    api.get = { data: undefined, isLoading: false, error: new Error("gone"), refetch: vi.fn() };
    renderAt(<IdentityProvidersOrganization />, VIEW);
    expect(screen.getByText("Couldn't load this identity provider")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(api.get.refetch).toHaveBeenCalled();
  });
});

describe("routes", () => {
  it("sends an unknown path, or a page the user may not open, to the list", () => {
    const { unmount } = renderAt(<IdentityProvidersOrganization />, `${LIST}/nowhere`);
    expect(screen.getByText("Identity Providers")).toBeInTheDocument();
    unmount();
    renderAt(<IdentityProvidersOrganization />, `${LIST}/add`, { identity_provider_create: false });
    expect(screen.getByText("Identity Providers")).toBeInTheDocument();
  });

  it("are the plugin's, shown to those who may read identity providers", async () => {
    const page = identityProvidersPlugin.contributions.find((c) => c.type === "route");
    expect(page).toMatchObject({ level: "org", path: "/org/:orgId/identity-providers/*" });
    const loaded = await (page as { load: () => Promise<{ default: unknown }> }).load();
    expect(loaded.default).toBe(IdentityProvidersOrganization);
    expect(identityProvidersPlugin.contributions.find((c) => c.type === "nav-item")).toMatchObject({
      section: "infrastructure",
      label: "Identity providers",
    });
  });
});
