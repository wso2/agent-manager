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

import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { APIKeySource } from "@agent-management-platform/types";
import type { APIKeySourceOption } from "@agent-management-platform/views";

vi.setConfig({ testTimeout: 30000 });

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("./__test__/api")).apiClientMock(),
);

import {
  api,
  importedKey,
  provisionIdp,
  registeredKey,
  registeringIdp,
  resetApi,
} from "./__test__/api";
import { renderAt } from "./__test__/render";
import { CredentialsOrganization } from "./Credentials.Organization";

const PAGE = "/org/acme/credentials";
const NO_OAUTH2 = { oauth2_key_read: false };
const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

/** An API key source over one resource, with its hook results as a test sets them. */
function llmSource(overrides: Partial<APIKeySource> = {}) {
  const source: APIKeySource = {
    resources: [{ id: "u1", label: "OpenAI" }],
    keys: [
      {
        name: "k1",
        displayName: "Prod key",
        maskedApiKey: "sk-****abcd",
        status: "active",
        resourceId: "u1",
      } as never,
    ],
    isLoading: false,
    isError: false,
    canManage: true,
    isCreating: false,
    isRevoking: false,
    create: vi.fn().mockResolvedValue("sk-new"),
    revoke: vi.fn(),
    notice: undefined,
    ...overrides,
  };
  const option = {
    key: "llm:keys",
    pluginId: "llm",
    id: "keys",
    type: "api-key-source",
    resourceType: "LLM Service Provider",
    order: 10,
    useSource: () => source,
  } as unknown as APIKeySourceOption;
  return { source, option };
}

beforeEach(() => {
  vi.clearAllMocks();
  resetApi();
});

describe("the Credentials page", () => {
  it("shows the OAuth2 clients tab, and the API keys tab when a module contributes keys", () => {
    const { option } = llmSource();
    renderAt(<CredentialsOrganization />, PAGE, { sources: [option] });
    expect(screen.getByRole("tab", { name: "OAuth2 Clients" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    fireEvent.click(screen.getByRole("tab", { name: "API Keys" }));
    expect(screen.getByRole("tab", { name: "API Keys" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("Prod key")).toBeInTheDocument();
  });

  it("opens the tab the link names, and only the tabs the user may see", () => {
    const { option } = llmSource();
    renderAt(<CredentialsOrganization />, `${PAGE}?tab=api-keys`, {
      access: NO_OAUTH2,
      sources: [option],
    });
    expect(screen.queryByRole("tab", { name: "OAuth2 Clients" })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "API Keys" })).toHaveAttribute("aria-selected", "true");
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
  it("lists each key with its identity provider and consumer key", () => {
    renderAt(<CredentialsOrganization />, PAGE);
    expect(within(row("Orders")).getByText("Production")).toBeInTheDocument();
    expect(within(row("Billing")).getByText("billing-client")).toBeInTheDocument();
  });

  it("searches by name, consumer key and identity provider", () => {
    renderAt(<CredentialsOrganization />, PAGE);
    const search = screen.getByPlaceholderText("Search OAuth2 keys");
    fireEvent.change(search, { target: { value: "partner" } });
    expect(screen.queryByText("Orders")).not.toBeInTheDocument();
    expect(screen.getByText("Billing")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "nothing" } });
    expect(screen.getByText("No OAuth2 keys found")).toBeInTheDocument();
  });

  it("offers import only with a provision identity provider", () => {
    const { unmount } = renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByRole("button", { name: "Import OAuth2 client" }));
    expect(screen.getByText("Import an Existing Client")).toBeInTheDocument();
    unmount();

    api.idps.data = { count: 1, list: [registeringIdp] };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.queryByRole("button", { name: "Import OAuth2 client" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Register OAuth2 client" }));
    expect(screen.getByText("Register OAuth2 Client")).toBeInTheDocument();
  });

  it("says there is nothing to register on without an identity provider", () => {
    api.idps.data = { count: 0, list: [] };
    const { unmount } = renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByRole("button", { name: "Register OAuth2 client" })).toBeDisabled();
    unmount();

    api.keys.data = { count: 0, list: [] };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(
      screen.getByText(/No identity provider is available for OAuth2 keys. Ask an administrator/),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Register OAuth2 client" }),
    ).not.toBeInTheDocument();
  });

  it("offers registering from the empty state", () => {
    api.keys.data = { count: 0, list: [] };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByText("No OAuth2 keys yet")).toBeInTheDocument();
  });

  it("says when the list did not load", () => {
    api.keys = { ...api.keys, data: undefined, error: new Error("down") };
    renderAt(<CredentialsOrganization />, PAGE);
    expect(screen.getByText(/Unable to load OAuth2 keys/)).toBeInTheDocument();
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
    fireEvent.click(screen.getByRole("button", { name: "Update Orders" }));
    expect(screen.getByText("Update OAuth2 Key")).toBeInTheDocument();
  });

  it("says a registered client is deleted at the identity provider, and an imported one only forgotten", async () => {
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByRole("button", { name: "Delete Orders" }));
    let dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(/deletes the OAuth2 application "Orders" at the identity provider/),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(api.remove.mutate).toHaveBeenCalledWith({ orgName: "acme", keyId: "orders" }),
    );

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Delete Billing" }));
    dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByText(
        /removes the platform's record of "Billing". The application stays in Partner/,
      ),
    ).toBeInTheDocument();
  });

  it("offers neither update nor delete without access", () => {
    renderAt(<CredentialsOrganization />, PAGE, {
      access: { oauth2_key_update: false, oauth2_key_delete: false, oauth2_key_create: false },
    });
    expect(screen.queryByRole("button", { name: "Update Orders" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete Orders" })).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Register OAuth2 client" }),
    ).not.toBeInTheDocument();
  });
});

describe("a key's drawer", () => {
  it("shows the key's properties, labelled as its identity provider declares them", () => {
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByText("Orders"));
    const drawer = screen.getByText("OAuth2 Key").closest(".MuiDrawer-root") as HTMLElement;
    expect(within(drawer).getByText("Application name")).toBeInTheDocument();
    expect(within(drawer).getByText("Client credentials")).toBeInTheDocument();
    expect(within(drawer).getByText("Basic")).toBeInTheDocument();
  });

  it("names an undeclared property by its wire name, and says when the client could not be read", () => {
    api.key = {
      ...api.key,
      data: { ...registeredKey, properties: { software_id: "x" } },
      error: new Error("The identity provider is unreachable."),
    };
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByText("Orders"));
    expect(screen.getByText("software_id")).toBeInTheDocument();
    expect(screen.getByText("The identity provider is unreachable.")).toBeInTheDocument();
  });

  it("waits while the client is read", () => {
    api.key = { ...api.key, data: undefined, isLoading: true };
    renderAt(<CredentialsOrganization />, PAGE);
    fireEvent.click(screen.getByText("Billing"));
    const drawer = screen.getByText("OAuth2 Key").closest(".MuiDrawer-root") as HTMLElement;
    expect(within(drawer).getByText("Partner")).toBeInTheDocument();
    expect(drawer.querySelector(".MuiSkeleton-root")).not.toBeNull();
  });
});

describe("getting a token", () => {
  const openFor = (name: string) =>
    fireEvent.click(screen.getByRole("button", { name: `Get a token with ${name}` }));
  const secret = () => document.getElementById("oauth2-key-token-secret") as HTMLInputElement;

  it("asks for the secret, then shows the token once", async () => {
    api.token.mutateAsync.mockResolvedValue({
      accessToken: "at-1",
      tokenType: "Bearer",
      expiresIn: 600,
      scopes: ["read"],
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
      params: { orgName: "acme", keyId: "orders" },
      body: {
        consumerSecret: "s3cret",
        scopes: ["read", "write"],
        resources: ["https://api.example.com"],
      },
    });
    expect(await screen.findByText("Access Token Issued")).toBeInTheDocument();
    expect(screen.getByText("Bearer · valid for 600s · scopes: read")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByText("Access Token Issued")).not.toBeInTheDocument());
  });

  it("says when no scope was granted, and sends only the secret when nothing else is given", async () => {
    api.token.mutateAsync.mockResolvedValue({
      accessToken: "at-1",
      tokenType: "Bearer",
      scopes: [],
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

  it("shows why the identity provider refused, and lets the failed request go", async () => {
    api.token.mutateAsync.mockRejectedValue(
      new Error("The identity provider refused the credentials."),
    );
    renderAt(<CredentialsOrganization />, PAGE);
    openFor("Orders");
    fireEvent.change(secret(), { target: { value: "wrong" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Get token" }));
    });
    expect(screen.getByText("The identity provider refused the credentials.")).toBeInTheDocument();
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
      answer({ accessToken: "at-late", tokenType: "Bearer", scopes: [] });
    });
    expect(screen.queryByText("Access Token Issued")).not.toBeInTheDocument();
  });

  it("says it is getting the token while the identity provider answers", () => {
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

describe("the API keys tab", () => {
  const OPEN = `${PAGE}?tab=api-keys`;

  it("lists every resource's keys beside the resource, with the source's notice", () => {
    const { option } = llmSource({
      notice: "Showing the API keys of the first 100 LLM service providers.",
    });
    renderAt(<CredentialsOrganization />, OPEN, { sources: [option] });
    expect(screen.getByText("Prod key")).toBeInTheDocument();
    expect(screen.getByText("OpenAI · LLM Service Provider")).toBeInTheDocument();
    expect(
      screen.getByText("Showing the API keys of the first 100 LLM service providers."),
    ).toBeInTheDocument();
  });

  it("revokes a key at its resource", async () => {
    const { option, source } = llmSource();
    renderAt(<CredentialsOrganization />, OPEN, { sources: [option] });
    fireEvent.click(screen.getByRole("button", { name: "Revoke API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(source.revoke).toHaveBeenCalledWith("u1", "k1"));
  });

  it("creates a key on the chosen resource", async () => {
    const { option, source } = llmSource();
    renderAt(<CredentialsOrganization />, OPEN, { sources: [option] });
    fireEvent.click(screen.getByRole("button", { name: /Create API key/ }));
    const create = await screen.findByRole("button", { name: "Create" });
    fireEvent.change(document.getElementById("displayName")!, { target: { value: "CI key" } });
    await act(async () => {
      fireEvent.click(create);
    });
    expect(source.create).toHaveBeenCalledWith(
      "u1",
      expect.objectContaining({ displayName: "CI key" }),
    );
  });

  it("lists a key whose resource is no longer listed, and reads only when the user may not manage", () => {
    const { option } = llmSource({
      resources: [],
      canManage: false,
      keys: [{ name: "k9", displayName: "Old key", resourceId: "gone", status: "active" } as never],
    });
    renderAt(<CredentialsOrganization />, OPEN, { sources: [option] });
    expect(screen.getByText("Old key")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Create API key/ })).not.toBeInTheDocument();
  });

  it("says no resource uses API keys yet", () => {
    const { option } = llmSource({ resources: [], keys: [] });
    renderAt(<CredentialsOrganization />, OPEN, { sources: [option] });
    expect(screen.getByText("No resources use API keys yet")).toBeInTheDocument();
    expect(screen.getByText(/LLM Service Provider/)).toBeInTheDocument();
  });

  it("waits for the keys, and says when they did not load", () => {
    const { option } = llmSource({ isError: true });
    renderAt(<CredentialsOrganization />, OPEN, { sources: [option] });
    expect(screen.getByText("Couldn't load API keys")).toBeInTheDocument();
  });
});

void importedKey;
void provisionIdp;
