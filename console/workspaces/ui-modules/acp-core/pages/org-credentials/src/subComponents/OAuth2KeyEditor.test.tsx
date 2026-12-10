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

vi.setConfig({ testTimeout: 30000 });

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/api")).apiClientMock(),
);

import {
  api,
  importedKey,
  provisionIdp,
  registeredKey,
  registeringIdp,
  resetApi,
} from "../__test__/api";
import { renderAt } from "../__test__/render";
import { CredentialsOrganization } from "../Credentials.Organization";

const BASE = "/org/acme/credentials/oauth2-keys";
const ADD = `${BASE}/add`;
const IMPORT = `${BASE}/import`;
const EDIT = `${BASE}/edit/orders`;

const input = (id: string) => document.getElementById(`oauth2-key-${id}`) as HTMLInputElement;
const type = (id: string, value: string) => fireEvent.change(input(id), { target: { value } });
const button = (name: string | RegExp) => screen.getByRole("button", { name });

function choose(id: string, option: string) {
  const el = input(id);
  const combobox =
    el.getAttribute("role") === "combobox"
      ? el
      : (el.closest("[role=combobox]") ?? el.parentElement!.querySelector("[role=combobox]")!);
  fireEvent.mouseDown(combobox);
  fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: option }));
}

beforeEach(() => {
  vi.clearAllMocks();
  resetApi();
});

describe("registering a client", () => {
  it("registers one with the properties chosen, then shows its secret once", async () => {
    api.create.mutateAsync.mockResolvedValue({ ...registeredKey, consumerSecret: "secret-1" });
    renderAt(<CredentialsOrganization />, ADD);
    expect(
      screen.getByText(
        /Production will create the application and show you its client secret once/,
      ),
    ).toBeInTheDocument();
    expect(button("Register client")).toBeDisabled();

    type("client_name", "Orders");
    fireEvent.click(screen.getByLabelText("Client credentials"));
    fireEvent.click(screen.getByLabelText("Authorization code"));
    // The callback URLs are now required, so the form says so.
    expect(screen.getByText("Callback URLs")).toBeInTheDocument();
    type("redirect_uris-0", "https://app.example.com/cb");
    fireEvent.click(button("Add"));
    type("redirect_uris-1", "https://app.example.com/cb2");
    fireEvent.click(button("Remove callback urls 2"));
    choose("token_endpoint_auth_method", "Post");
    choose("token_endpoint_auth_method", "— None —");
    choose("token_endpoint_auth_method", "Basic");
    type("ext_application_token_lifetime", "600");
    fireEvent.click(input("ext_public_client"));

    await act(async () => {
      fireEvent.click(button("Register client"));
    });
    expect(api.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "orders",
        idpId: "prod",
        properties: {
          client_name: "Orders",
          grant_types: ["client_credentials", "authorization_code"],
          redirect_uris: ["https://app.example.com/cb"],
          token_endpoint_auth_method: "client_secret_basic",
          ext_application_token_lifetime: 600,
          ext_public_client: true,
        },
      },
    });
    expect(await screen.findByText("OAuth2 Key Created")).toBeInTheDocument();
    expect(screen.getByDisplayValue("secret-1")).toBeInTheDocument();
    fireEvent.click(button("Done"));
    expect(screen.getByRole("tab", { name: "OAuth2 Clients" })).toBeInTheDocument();
  });

  it("says a public client got no secret", async () => {
    api.create.mutateAsync.mockResolvedValue(registeredKey);
    renderAt(<CredentialsOrganization />, ADD);
    type("client_name", "Orders");
    fireEvent.click(screen.getByLabelText("Client credentials"));
    await act(async () => {
      fireEvent.click(button("Register client"));
    });
    expect(
      await screen.findByText("No secret was issued — this is a public client."),
    ).toBeInTheDocument();
  });

  it("shows why the identity provider refused, and keeps the form", async () => {
    api.create.error = new Error("The identity provider refused the platform's credential.");
    api.create.mutateAsync.mockRejectedValue(api.create.error);
    renderAt(<CredentialsOrganization />, ADD);
    expect(
      screen.getByText("The identity provider refused the platform's credential."),
    ).toBeInTheDocument();
    type("client_name", "Orders");
    fireEvent.click(screen.getByLabelText("Client credentials"));
    await act(async () => {
      fireEvent.click(button("Register client"));
    });
    expect(input("client_name").value).toBe("Orders");
  });

  it("starts the form afresh for another identity provider", () => {
    const other = { ...registeringIdp, id: "eu", displayName: "Europe" };
    api.idps.data = { count: 2, list: [registeringIdp, other] };
    renderAt(<CredentialsOrganization />, ADD);
    type("client_name", "Orders");
    choose("identity-provider", "Europe");
    expect(input("client_name").value).toBe("");
    expect(screen.getByText(/Europe will create the application/)).toBeInTheDocument();
  });

  it("returns to the list on cancel", () => {
    renderAt(<CredentialsOrganization />, ADD);
    fireEvent.click(button("Cancel"));
    expect(screen.getByRole("tab", { name: "OAuth2 Clients" })).toBeInTheDocument();
  });

  it("waits for the identity providers, and offers a retry when they fail", () => {
    api.idps = { ...api.idps, data: undefined, isLoading: true };
    const { unmount } = renderAt(<CredentialsOrganization />, ADD);
    expect(input("client_name")).toBeNull();
    unmount();

    api.idps = { ...api.idps, data: undefined, isLoading: false, error: new Error("down") };
    renderAt(<CredentialsOrganization />, ADD);
    expect(screen.getByText("Couldn't load the identity providers")).toBeInTheDocument();
    fireEvent.click(button("Try again"));
    expect(api.idps.refetch).toHaveBeenCalled();
  });

  it("points to the identity providers when none registers clients", () => {
    api.idps.data = { count: 1, list: [provisionIdp] };
    renderAt(<CredentialsOrganization />, ADD);
    expect(
      screen.getByText("No identity provider is configured for OAuth2 key generation."),
    ).toBeInTheDocument();
    fireEvent.click(button("Go to identity providers"));
    expect(screen.getByText("at /org/acme/identity-providers")).toBeInTheDocument();
  });
});

describe("importing a client", () => {
  it("records a client made in the identity server", async () => {
    api.create.mutateAsync.mockResolvedValue(importedKey);
    renderAt(<CredentialsOrganization />, IMPORT);
    expect(screen.getByText(/Create the application in Partner first/)).toBeInTheDocument();
    type("client_name", "Billing");
    type("consumerKey", "billing-client");
    await act(async () => {
      fireEvent.click(button("Import client"));
    });
    expect(api.create.mutateAsync.mock.calls[0][0].body).toEqual({
      id: "billing",
      idpId: "partner",
      properties: { client_name: "Billing", consumerKey: "billing-client" },
    });
    expect(await screen.findByText("OAuth2 Client Imported")).toBeInTheDocument();
    expect(
      screen.getByText(/The platform never receives this client's secret/),
    ).toBeInTheDocument();
  });

  it("says when no identity provider takes existing clients", () => {
    api.idps.data = { count: 1, list: [registeringIdp] };
    renderAt(<CredentialsOrganization />, IMPORT);
    expect(
      screen.getByText("No identity provider accepts an application you created yourself."),
    ).toBeInTheDocument();
  });
});

describe("updating a key", () => {
  it("changes the client at the identity provider and returns", async () => {
    api.update.mutateAsync.mockResolvedValue(registeredKey);
    renderAt(<CredentialsOrganization />, EDIT);
    expect(
      screen.getByText(/The changes are made to the application at Production/),
    ).toBeInTheDocument();
    expect(button("Save changes")).toBeDisabled();
    type("client_name", "Orders v2");
    await act(async () => {
      fireEvent.click(button("Save changes"));
    });
    expect(api.update.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", keyId: "orders" },
      body: { idpId: "prod", properties: expect.objectContaining({ client_name: "Orders v2" }) },
    });
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: "OAuth2 Clients" })).toBeInTheDocument(),
    );
  });

  it("shows a secret the identity provider issued with the update", async () => {
    api.update.mutateAsync.mockResolvedValue({ ...registeredKey, consumerSecret: "rotated" });
    renderAt(<CredentialsOrganization />, EDIT);
    type("client_name", "Orders v2");
    await act(async () => {
      fireEvent.click(button("Save changes"));
    });
    expect(await screen.findByText("New Consumer Secret Issued")).toBeInTheDocument();
  });

  it("renames an imported key only, keeping its client id", () => {
    api.key.data = importedKey;
    renderAt(<CredentialsOrganization />, `${BASE}/edit/billing`);
    expect(
      screen.getByText(/Only the name changes here. The application itself is managed in Partner./),
    ).toBeInTheDocument();
    expect(input("consumerKey")).toBeDisabled();
  });

  it("says why an update failed", () => {
    api.update.error = {};
    renderAt(<CredentialsOrganization />, EDIT);
    expect(screen.getByText("Could not update the key.")).toBeInTheDocument();
  });

  it("offers a retry when the key did not load", () => {
    api.key = { ...api.key, data: undefined, error: new Error("gone") };
    renderAt(<CredentialsOrganization />, EDIT);
    expect(screen.getByText("Couldn't load this OAuth2 key")).toBeInTheDocument();
    fireEvent.click(button("Try again"));
    expect(api.key.refetch).toHaveBeenCalled();
  });
});
