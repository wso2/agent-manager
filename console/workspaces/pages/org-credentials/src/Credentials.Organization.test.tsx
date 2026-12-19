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

import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.setConfig({ testTimeout: 30000 });

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("./__test__/api")).apiClientMock(),
);
// The API Keys tab has its own tests.
vi.mock("./subComponents/CredentialsAPIKeysTab", () => ({
  CredentialsAPIKeysTab: ({ orgName }: { orgName: string }) => <div>{`API keys of ${orgName}`}</div>,
}));

import {
  api,
  importedKey,
  provisionKeyManager,
  registeredKey,
  registeringKeyManager,
  resetApi,
} from "./__test__/api";
import { renderAt } from "./__test__/render";
import { CredentialsOrganization } from "./Credentials.Organization";
import { lifetimeText } from "./subComponents/OAuth2KeyTokenDialog";

const PAGE = "/organizations/acme/credentials";
const NO_OAUTH2 = { oauth2_key_read: false };
const NO_API_KEYS = { llm_provider_api_key_manage: false };
const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;
/** A row's action button, which the row shows while it is hovered. */
const rowAction = (rowName: string, label: string) => {
  fireEvent.mouseEnter(row(rowName));
  return screen.getByRole("button", { name: label });
};

beforeEach(() => {
  vi.clearAllMocks();
  resetApi();
});

describe("the Credentials page", () => {
  it("shows the OAuth2 clients tab first, then the API Keys tab", () => {
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByRole("tab", { name: "OAuth2 Clients" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    fireEvent.click(screen.getByRole("tab", { name: "API Keys" }));
    expect(screen.getByRole("tab", { name: "API Keys" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("API keys of acme")).toBeInTheDocument();
  });

  it("opens the tab the link names, and only the tabs the user may see", () => {
    renderAt(<CredentialsOrganization />, `${PAGE}?tab=api-keys`, { access: NO_OAUTH2 });
    expect(screen.queryByRole("tab", { name: "OAuth2 Clients" })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "API Keys" })).toHaveAttribute("aria-selected", "true");
  });

  it("falls back to the first tab when the link names one that isn't there", () => {
    renderAt(<CredentialsOrganization />, `${PAGE}?tab=api-keys`, { access: NO_API_KEYS });
    expect(screen.queryByRole("tab", { name: "API Keys" })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "OAuth2 Clients" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("sends an unknown path, or a page the user may not open, to the page", () => {
    const { unmount } = renderAt(<CredentialsOrganization />, `${PAGE}/nowhere`);
    expect(screen.getByText("Credentials")).toBeInTheDocument();
    unmount();
    renderAt(<CredentialsOrganization />, `${PAGE}/oauth2-keys/add`, {
      access: { oauth2_key_create: false },
    });
    expect(screen.getByRole("tab", { name: "OAuth2 Clients" })).toBeInTheDocument();
  });
});

describe("the OAuth2 clients list", () => {
  it("lists each key with its key manager and consumer key", () => {
    renderAt(<CredentialsOrganization />, PAGE);
    expect(within(row("Orders")).getByText("Production")).toBeInTheDocument();
    expect(within(row("Billing")).getByText("billing-client")).toBeInTheDocument();
  });

  it("searches by name, consumer key and key manager", () => {
    renderAt(<CredentialsOrganization />, PAGE);
    const search = screen.getByPlaceholderText("Search OAuth2 clients");
    fireEvent.change(search, { target: { value: "partner" } });
    expect(screen.queryByText("Orders")).not.toBeInTheDocument();
    expect(screen.getByText("Billing")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "nothing" } });
    expect(screen.getByText("No OAuth2 clients found")).toBeInTheDocument();
  });

  it("offers import only with a provision key manager", () => {
    const { unmount } = renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByRole("button", { name: "Import OAuth2 client" }));
    expect(screen.getByText("Import OAuth2 Client")).toBeInTheDocument();
    unmount();

    api.keyManagers.data = { count: 1, list: [registeringKeyManager] };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.queryByRole("button", { name: "Import OAuth2 client" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Register OAuth2 client" }));
    expect(screen.getByText("Register OAuth2 Client")).toBeInTheDocument();
  });

  it("says there is nothing to register on without a key manager", () => {
    api.keyManagers.data = { count: 0, list: [] };
    const { unmount } = renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByRole("button", { name: "Register OAuth2 client" })).toBeDisabled();
    unmount();

    // Someone who can add a key manager is taken there.
    api.keys.data = { count: 0, list: [] };
    const second = renderAt(<CredentialsOrganization />, PAGE);
    expect(
      screen.getByText(/registered on a key manager. Add one first./),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Register OAuth2 client" }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Go to key managers" }));
    expect(screen.getByText("at /organizations/acme/key-managers/add")).toBeInTheDocument();
    second.unmount();

    // Anyone else is told who can.
    renderAt(<CredentialsOrganization />, PAGE, { access: { key_manager_create: false } });
    expect(screen.getByText(/Ask an administrator to add one/)).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Go to key managers" }),
    ).not.toBeInTheDocument();
  });

  it("offers only import when every key manager creates its clients itself", () => {
    api.keyManagers.data = { count: 1, list: [provisionKeyManager] };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByRole("button", { name: "Register OAuth2 client" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Import OAuth2 client" })).toBeEnabled();
  });

  it("lists keys without reading key managers when the user may not", () => {
    renderAt(<CredentialsOrganization />, PAGE, { access: { key_manager_read: false } });
    expect(screen.getByText("Orders")).toBeInTheDocument();
    // Whether the client is the platform's to delete is unknown, so the warning assumes neither.
    fireEvent.click(rowAction("Orders", "Delete Orders"));
    expect(
      screen.getByText(/A client the platform registered is deleted at the key manager too/),
    ).toBeInTheDocument();
  });

  it("offers registering from the empty state", () => {
    api.keys.data = { count: 0, list: [] };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByText("No OAuth2 clients yet")).toBeInTheDocument();
  });

  it("says when the list did not load", () => {
    api.keys = { ...api.keys, data: undefined, error: new Error("down") };
    renderAt(<CredentialsOrganization />, PAGE);
    // The server's own explanation, as the key manager list shows it.
    expect(screen.getByText("down")).toBeInTheDocument();
  });

  it("falls back to a general message when the server gives none", () => {
    api.keys = { ...api.keys, data: undefined, error: {} };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByText(/Unable to load OAuth2 clients/)).toBeInTheDocument();
  });

  it("copies a consumer key, or says it could not", async () => {
    const writeText = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error("denied"));
    Object.assign(navigator, { clipboard: { writeText } });
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(within(row("Orders")).getByRole("button", { name: "Copy consumer key" }));
    expect(await screen.findByText("Consumer key copied to clipboard")).toBeInTheDocument();
    expect(writeText).toHaveBeenCalledWith("client-1");
    fireEvent.click(within(row("Orders")).getByRole("button", { name: "Copy consumer key" }));
    expect(await screen.findByText("Could not copy to the clipboard.")).toBeInTheDocument();
  });

  it("opens the update page for a key", () => {
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(rowAction("Orders", "Edit Orders"));
    expect(screen.getByText("Edit OAuth2 Client")).toBeInTheDocument();
  });

  it("says a registered client is deleted at the key manager, and an imported one only forgotten", async () => {
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(rowAction("Orders", "Delete Orders"));
    let dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(/deletes the OAuth2 client "Orders" at the key manager/),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(api.remove.mutate).toHaveBeenCalledWith(
        { orgName: "acme", keyName: "orders" },
        expect.objectContaining({ onError: expect.any(Function) }),
      ),
    );

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    fireEvent.click(rowAction("Billing", "Delete Billing"));
    dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(
        /removes the platform's record of "Billing". The client stays in Partner/,
      ),
    ).toBeInTheDocument();
  });

  it("offers to delete only the record when the key manager did not delete the client", async () => {
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(rowAction("Orders", "Delete Orders"));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(api.remove.mutate).toHaveBeenCalled());
    // The key manager cannot confirm the delete.
    const { onError } = api.remove.mutate.mock.calls[0][1];
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    act(() =>
      onError({ status: 409, message: "The key manager could not confirm whether the client still exists." }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/may still exist at Production/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete record only" }));
    await waitFor(() =>
      expect(api.remove.mutate).toHaveBeenLastCalledWith(
        { orgName: "acme", keyName: "orders", keepClient: true },
        expect.anything(),
      ),
    );
  });

  it("only reports the failure to a member who does not administer key managers", async () => {
    // Deleting only the record leaves a client nothing here can revoke: the API refuses it to them.
    renderAt(<CredentialsOrganization />, PAGE, { access: { key_manager_update: false } });
    fireEvent.click(rowAction("Orders", "Delete Orders"));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(api.remove.mutate).toHaveBeenCalled());
    const { onError } = api.remove.mutate.mock.calls[0][1];
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    act(() =>
      onError(
        Object.assign(new Error("a key manager administrator can delete only the platform's record"), {
          status: 409,
        }),
      ),
    );
    expect(
      await screen.findByText(/a key manager administrator can delete only the platform's record/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(api.remove.mutate).toHaveBeenCalledTimes(1);
  });

  it.each([
    [404, /was already deleted/],
    [500, /Something went wrong/],
  ])("reports a %i once, with no offer to delete only the record", async (status, message) => {
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(rowAction("Orders", "Delete Orders"));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(api.remove.mutate).toHaveBeenCalled());
    const { onError } = api.remove.mutate.mock.calls[0][1];
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    act(() => onError(Object.assign(new Error("Something went wrong"), { status })));
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("offers neither update nor delete without access", () => {
    renderAt(<CredentialsOrganization />, PAGE, {
      access: { oauth2_key_update: false, oauth2_key_delete: false, oauth2_key_create: false },
    });
    fireEvent.mouseEnter(row("Orders"));
    expect(screen.queryByRole("button", { name: "Edit Orders" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete Orders" })).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Register OAuth2 client" }),
    ).not.toBeInTheDocument();
  });

  it("offers Get token only with access to get tokens", () => {
    renderAt(<CredentialsOrganization />, PAGE, { access: { oauth2_key_token_manage: false } });
    fireEvent.mouseEnter(row("Orders"));
    expect(screen.queryByRole("button", { name: "Get a token with Orders" })).toBeNull();
    fireEvent.click(screen.getByText("Orders"));
    const drawer = screen.getByText("OAuth2 Client").closest(".MuiDrawer-root") as HTMLElement;
    expect(within(drawer).queryByRole("button", { name: "Get token" })).toBeNull();
    expect(within(drawer).getByRole("button", { name: "Edit" })).toBeInTheDocument();
  });
});

describe("a key's drawer", () => {
  it("offers the row's actions, so a tap on a touch screen reaches them", async () => {
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByText("Orders"));
    const drawer = screen.getByText("OAuth2 Client").closest(".MuiDrawer-root") as HTMLElement;
    fireEvent.click(within(drawer).getByRole("button", { name: "Edit" }));
    expect(screen.getByText("Edit OAuth2 Client")).toBeInTheDocument();
  });

  it("offers only what the user may do", () => {
    renderAt(<CredentialsOrganization />, PAGE, {
      access: { oauth2_key_update: false, oauth2_key_delete: false },
    });
    fireEvent.click(screen.getByText("Orders"));
    const drawer = screen.getByText("OAuth2 Client").closest(".MuiDrawer-root") as HTMLElement;
    expect(within(drawer).getByRole("button", { name: "Get token" })).toBeInTheDocument();
    expect(within(drawer).queryByRole("button", { name: "Edit" })).toBeNull();
    expect(within(drawer).queryByRole("button", { name: "Delete" })).toBeNull();
    fireEvent.click(within(drawer).getByRole("button", { name: "Get token" }));
    expect(screen.getByLabelText("Consumer Secret")).toBeInTheDocument();
  });

  it("shows the key's properties, labelled as its key manager declares them", () => {
    // The key's own read carries its token endpoint; the list's rows don't.
    api.key = { ...api.key, data: { ...registeredKey, tokenEndpoint: "https://idp.example.com/token" } };
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByText("Orders"));
    const drawer = screen.getByText("OAuth2 Client").closest(".MuiDrawer-root") as HTMLElement;
    expect(within(drawer).getByText("Application name")).toBeInTheDocument();
    expect(within(drawer).getByText("Client credentials")).toBeInTheDocument();
    expect(within(drawer).getByText("Basic")).toBeInTheDocument();
    // Where to get tokens with it, also for a user who can't read key managers.
    expect(within(drawer).getByLabelText("Token Endpoint")).toHaveValue("https://idp.example.com/token");
  });

  it("names an undeclared property by its wire name, and says when the client could not be read", () => {
    api.key = {
      ...api.key,
      data: { ...registeredKey, properties: { software_id: "x" } },
      error: new Error("The key manager is unreachable."),
    };
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByText("Orders"));
    expect(screen.getByText("software_id")).toBeInTheDocument();
    expect(screen.getByText("The key manager is unreachable.")).toBeInTheDocument();
  });

  it("waits while the client is read", () => {
    api.key = { ...api.key, data: undefined, isLoading: true };
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByText("Billing"));
    const drawer = screen.getByText("OAuth2 Client").closest(".MuiDrawer-root") as HTMLElement;
    expect(within(drawer).getByText("Partner")).toBeInTheDocument();
    expect(within(drawer).getByRole("progressbar", { name: "Loading OAuth2 client details" })).toBeInTheDocument();
  });
});

describe("getting a token", () => {
  const openFor = (name: string) => fireEvent.click(rowAction(name, `Get a token with ${name}`));
  const secret = () => document.getElementById("oauth2-key-token-secret") as HTMLInputElement;

  it("asks for the secret, then shows the token once", async () => {
    api.token.mutateAsync.mockResolvedValue({
      accessToken: "at-1",
      tokenType: "Bearer",
      expiresIn: 600,
      scopes: ["read"],
      scopesReported: true,
    });
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    fireEvent.click(screen.getByRole("button", { name: "Get token" }));
    expect(screen.getByText("Enter the consumer secret for this key.")).toBeInTheDocument();

    fireEvent.change(secret(), { target: { value: "s3cret" } });
    fireEvent.change(document.getElementById("oauth2-key-token-scopes")!, {
      target: { value: " read  write " },
    });
    fireEvent.change(document.getElementById("oauth2-key-token-resources")!, {
      target: { value: "https://api.example.com" },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Get token" }));
    });
    expect(api.token.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", keyName: "orders" },
      body: {
        consumerSecret: "s3cret",
        scopes: ["read", "write"],
        resources: ["https://api.example.com"],
      },
    });
    expect(await screen.findByText("Access Token Issued")).toBeInTheDocument();
    expect(screen.getByText("Bearer · valid for 10 minutes · scopes: read")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByText("Access Token Issued")).not.toBeInTheDocument());
  });

  it("says when no scope was granted, and sends only the secret when nothing else is given", async () => {
    api.token.mutateAsync.mockResolvedValue({
      accessToken: "at-1",
      tokenType: "Bearer",
      scopes: [],
      scopesReported: true,
    });
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    fireEvent.change(secret(), { target: { value: "s3cret" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Get token" }));
    });
    expect(api.token.mutateAsync.mock.calls[0][0].body).toEqual({ consumerSecret: "s3cret" });
    expect(await screen.findByText("Bearer · no scopes granted")).toBeInTheDocument();
  });

  it.each([
    [["read"], "Bearer · scopes: read (as requested; not reported by the key manager)"],
    [[], "Bearer · scopes not reported by the key manager (its defaults)"],
  ])("says when the key manager did not report the scopes it granted (%j)", async (scopes, text) => {
    api.token.mutateAsync.mockResolvedValue({ accessToken: "at-1", tokenType: "Bearer", scopes, scopesReported: false });
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    fireEvent.change(secret(), { target: { value: "s3cret" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Get token" }));
    });
    expect(await screen.findByText(text)).toBeInTheDocument();
  });

  it("shows why the key manager refused, and lets the failed request go", async () => {
    api.token.mutateAsync.mockRejectedValue(
      new Error("The key manager refused the credentials."),
    );
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    fireEvent.change(secret(), { target: { value: "wrong" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Get token" }));
    });
    expect(screen.getByText("The key manager refused the credentials.")).toBeInTheDocument();
    expect(api.token.reset).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(api.token.reset).toHaveBeenCalledTimes(2);
  });

  it("does not show a token that arrives after the dialog was cancelled", async () => {
    let answer: (value: unknown) => void = () => undefined;
    api.token.mutateAsync.mockReturnValue(new Promise((resolve) => (answer = resolve)));
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    fireEvent.change(secret(), { target: { value: "s3cret" } });
    fireEvent.click(screen.getByRole("button", { name: "Get token" }));
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await act(async () => {
      answer({ accessToken: "at-late", tokenType: "Bearer", scopes: [], scopesReported: true });
    });
    expect(screen.queryByText("Access Token Issued")).not.toBeInTheDocument();
  });

  it("says it is getting the token while the key manager answers", () => {
    api.token = { ...api.token, isPending: true };
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    expect(screen.getByRole("button", { name: "Getting token…" })).toBeDisabled();
  });

  it("says up front when the client cannot get a token here", () => {
    api.key = {
      ...api.key,
      data: { ...registeredKey, properties: { token_endpoint_auth_method: "none" } },
    };
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    expect(screen.getByText(/This is a public client/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Get token" })).not.toBeInTheDocument();
  });
});

void importedKey;
void provisionKeyManager;

describe("a token's lifetime", () => {
  it("reads in the largest whole unit", () => {
    expect(lifetimeText(3600)).toBe("1 hour");
    expect(lifetimeText(7200)).toBe("2 hours");
    expect(lifetimeText(86400)).toBe("1 day");
    expect(lifetimeText(5400)).toBe("90 minutes");
    expect(lifetimeText(90)).toBe("90 seconds");
    expect(lifetimeText(1)).toBe("1 second");
  });
});
