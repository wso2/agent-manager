/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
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

import { api, registeringKeyManager, provisionKeyManager, resetApi } from "./__test__/api";
import { renderAt } from "./__test__/render";
import { KeyManagersOrganization } from "./KeyManagers.Organization";
import { metaData } from "./index";

const LIST = "/organizations/acme/key-managers";
const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

beforeEach(() => {
  vi.clearAllMocks();
  resetApi();
});

describe("the key managers list", () => {
  it("lists each key manager with its type", () => {
    renderAt(<KeyManagersOrganization />, LIST);
    expect(screen.getByText("Key Managers")).toBeInTheDocument();
    expect(within(row("Production")).getByText("ThunderID")).toBeInTheDocument();
    expect(within(row("Partner")).getByText("Identity server managed")).toBeInTheDocument();
  });

  it("searches by name, endpoint and type", () => {
    renderAt(<KeyManagersOrganization />, LIST);
    const search = screen.getByPlaceholderText("Search key managers");
    fireEvent.change(search, { target: { value: "identity server" } });
    expect(screen.queryByText("Production")).not.toBeInTheDocument();
    expect(screen.getByText("Partner")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "idp.example.com" } });
    expect(screen.getByText("Production")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "nothing" } });
    expect(screen.getByText("No key managers match your search")).toBeInTheDocument();
  });

  it("offers to add one from the header, or from the empty state", () => {
    const { unmount } = renderAt(<KeyManagersOrganization />, LIST);
    fireEvent.click(screen.getByRole("button", { name: "Add key manager" }));
    expect(screen.getByText("Add Key Manager")).toBeInTheDocument();
    unmount();

    api.list = { data: { count: 0, list: [] }, isLoading: false, error: null };
    renderAt(<KeyManagersOrganization />, LIST);
    expect(screen.getByText("No key managers yet")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Add key manager" })).toHaveLength(1);
  });

  it("offers no add without create access", () => {
    renderAt(<KeyManagersOrganization />, LIST, { key_manager_create: false });
    expect(screen.queryByRole("button", { name: "Add key manager" })).not.toBeInTheDocument();
  });

  it("says why the list did not load", () => {
    api.list = { data: undefined, isLoading: false, error: new Error("The server is down.") };
    renderAt(<KeyManagersOrganization />, LIST);
    expect(
      screen.getByText(/Failed to load key managers. The server is down./),
    ).toBeInTheDocument();
  });

  it("opens a key manager's page from its row", () => {
    renderAt(<KeyManagersOrganization />, LIST);
    fireEvent.click(screen.getByText("Production"));
    expect(screen.getByText("Back to key managers")).toBeInTheDocument();
  });

  it("deletes one after confirmation", async () => {
    renderAt(<KeyManagersOrganization />, LIST);
    // A row shows its actions while hovered, in place of its time.
    fireEvent.mouseEnter(screen.getByText("Partner").closest("tr")!);
    fireEvent.click(screen.getByRole("button", { name: "Delete Partner" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(/This removes "Partner" from the platform/),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(api.remove.mutate).toHaveBeenCalledWith(
        { orgName: "acme", keyManagerName: "partner" },
        expect.anything(),
      ),
    );
    expect(screen.getByText("Production")).toBeInTheDocument();
  });

  it("offers no delete without delete access", () => {
    renderAt(<KeyManagersOrganization />, LIST, { key_manager_delete: false });
    expect(screen.queryByRole("button", { name: "Delete Partner" })).not.toBeInTheDocument();
  });
});

describe("a key manager's page", () => {
  const VIEW = `${LIST}/view/prod`;

  it("shows how the platform registers applications there, without the secret", () => {
    renderAt(<KeyManagersOrganization />, VIEW);
    expect(screen.getByText("Production")).toBeInTheDocument();
    expect(screen.getByText("Managed in the platform")).toBeInTheDocument();
    expect(screen.getByText("https://idp.example.com/register")).toBeInTheDocument();
    expect(screen.getByText("https://idp.example.com/authorize")).toBeInTheDocument();
    expect(screen.getByText("Client Credentials")).toBeInTheDocument();
    expect(screen.getByText("Client credentials · amp-provisioner")).toBeInTheDocument();
    expect(screen.getByText("dcr")).toBeInTheDocument();
    expect(screen.getByText("https://idp.example.com/api")).toBeInTheDocument();
  });

  it("shows the description when there is one", () => {
    api.get.data = { ...registeringKeyManager, description: "The production tenant" };
    renderAt(<KeyManagersOrganization />, VIEW);
    expect(screen.getByText("Description")).toBeInTheDocument();
    expect(screen.getByText("The production tenant")).toBeInTheDocument();
  });

  it("says every grant is allowed when none is narrowed, and names the method alone", () => {
    api.get.data = {
      ...registeringKeyManager,
      authorizationEndpoint: undefined,
      provisioning: {
        ...registeringKeyManager.provisioning!,
        supportedGrantTypes: [],
        auth: { method: "api_key", scopes: [] },
      },
    };
    renderAt(<KeyManagersOrganization />, VIEW);
    expect(
      screen.getByText("Every grant type this key manager supports"),
    ).toBeInTheDocument();
    expect(screen.getByText("API key")).toBeInTheDocument();
    expect(screen.queryByText("Authorization Endpoint")).not.toBeInTheDocument();
  });

  it("shows a provision key manager's applications as the identity server's", () => {
    api.get.data = provisionKeyManager;
    renderAt(<KeyManagersOrganization />, VIEW);
    expect(screen.getByText("Managed in the identity server")).toBeInTheDocument();
    expect(screen.queryByText("Registration Endpoint")).not.toBeInTheDocument();
  });

  it("copies an endpoint", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    renderAt(<KeyManagersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Copy token endpoint" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("https://idp.example.com/token"));
    expect(await screen.findByText("Token Endpoint copied to clipboard")).toBeInTheDocument();
  });

  it("says when an endpoint could not be copied", async () => {
    Object.assign(navigator, {
      clipboard: { writeText: vi.fn().mockRejectedValue(new Error("denied")) },
    });
    renderAt(<KeyManagersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Copy token endpoint" }));
    expect(await screen.findByText("Failed to copy token endpoint")).toBeInTheDocument();
  });

  it("opens the edit page", () => {
    renderAt(<KeyManagersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Edit key manager" }));
    expect(screen.getByText("Edit Key Manager")).toBeInTheDocument();
  });

  it("deletes it after confirmation, then returns to the list", async () => {
    api.remove.mutate.mockImplementation((_vars, options) => options?.onSuccess?.());
    renderAt(<KeyManagersOrganization />, VIEW);
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.getByText("Key Managers")).toBeInTheDocument());
  });

  it("offers neither edit nor delete without access", () => {
    renderAt(<KeyManagersOrganization />, VIEW, {
      key_manager_update: false,
      key_manager_delete: false,
    });
    expect(
      screen.queryByRole("button", { name: "Edit key manager" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("Delete This Key Manager")).not.toBeInTheDocument();
  });

  it("offers a retry when it did not load", () => {
    api.get = { data: undefined, isLoading: false, error: new Error("gone"), refetch: vi.fn() };
    renderAt(<KeyManagersOrganization />, VIEW);
    expect(screen.getByText("Couldn't load this key manager")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(api.get.refetch).toHaveBeenCalled();
  });
});

describe("routes", () => {
  it("sends an unknown path, or a page the user may not open, to the list", () => {
    const { unmount } = renderAt(<KeyManagersOrganization />, `${LIST}/nowhere`);
    expect(screen.getByText("Key Managers")).toBeInTheDocument();
    unmount();
    renderAt(<KeyManagersOrganization />, `${LIST}/add`, { key_manager_create: false });
    expect(screen.getByText("Key Managers")).toBeInTheDocument();
  });

  it("are the page's, at the organization level", () => {
    expect(metaData).toMatchObject({ path: "/key-managers", title: "Key Managers" });
    expect(metaData.levels?.organization).toBe(KeyManagersOrganization);
  });
});
