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

import { api, registeringIdentityProvider, provisionIdentityProvider, resetApi } from "../__test__/api";
import { renderAt } from "../__test__/render";
import { IdentityProvidersOrganization } from "../IdentityProviders.Organization";

const ADD = "/org/acme/identity-providers/add";
const EDIT = "/org/acme/identity-providers/view/prod/edit";

const field = (name: string) =>
  document.getElementById(`identity-provider-${name}`) as HTMLInputElement;
const type = (name: string, value: string) => fireEvent.change(field(name), { target: { value } });
const submit = () => screen.getByRole("button", { name: /Add identity provider|Save changes/ });

/** Opens the select with the given id and picks an option. */
function choose(id: string, option: string) {
  const el = document.getElementById(`identity-provider-${id}`)!;
  const combobox =
    el.getAttribute("role") === "combobox"
      ? el
      : (el.closest("[role=combobox]") ?? el.parentElement!.querySelector("[role=combobox]")!);
  fireEvent.mouseDown(combobox);
  fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: option }));
}

function fillPlatformManaged() {
  type("displayName", "Production");
  type("tokenEndpoint", "https://idp.example.com/token");
  type("registrationEndpoint", "https://idp.example.com/register");
  type("clientId", "acp-provisioner");
  type("clientSecret", "s3cret");
}

beforeEach(() => {
  vi.clearAllMocks();
  resetApi();
});

describe("adding an identity provider", () => {
  it("waits for the settings, and offers a retry when they fail", () => {
    api.settings = { data: undefined, isLoading: true, error: null, refetch: vi.fn() };
    const { unmount } = renderAt(<IdentityProvidersOrganization />, ADD);
    expect(field("displayName")).toBeNull();
    unmount();

    api.settings = {
      data: undefined,
      isLoading: false,
      error: new Error("settings are down"),
      refetch: vi.fn(),
    };
    renderAt(<IdentityProvidersOrganization />, ADD);
    expect(screen.getByText("Couldn't load the identity provider types")).toBeInTheDocument();
    expect(screen.getByText("settings are down")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(api.settings.refetch).toHaveBeenCalled();
  });

  it("registers one the platform manages, then returns to where it was opened", async () => {
    api.create.mutateAsync.mockResolvedValue({ ...registeringIdentityProvider, id: "production" });
    renderAt(<IdentityProvidersOrganization />, { pathname: ADD, state: { from: "/org/acme/overview" } });
    // Saving an incomplete form says what is missing instead of doing nothing.
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync).not.toHaveBeenCalled();
    expect(screen.getByText("Name is required")).toBeInTheDocument();
    fillPlatformManaged();
    fireEvent.click(screen.getByLabelText("Only these"));
    fireEvent.click(screen.getByLabelText("Authorization Code"));
    fireEvent.click(screen.getByLabelText("Client Credentials"));
    const scopes = document.getElementById("identity-provider-scopes") as HTMLInputElement;
    fireEvent.change(scopes, { target: { value: "dcr " } });
    fireEvent.change(scopes, { target: { value: "dcr " } });
    type("resource", "https://idp.example.com/api");
    expect(submit()).toBeEnabled();

    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: expect.objectContaining({
        id: "production",
        displayName: "Production",
        type: "thunderid",
        tokenEndpoint: "https://idp.example.com/token",
        provisioning: expect.objectContaining({
          registrationEndpoint: "https://idp.example.com/register",
          supportedGrantTypes: ["client_credentials", "authorization_code"],
          auth: expect.objectContaining({
            method: "client_credentials",
            clientId: "acp-provisioner",
            clientSecret: "s3cret",
            scopes: ["dcr"],
            resource: "https://idp.example.com/api",
          }),
        }),
      }),
    });
    await waitFor(() => expect(screen.getByText("at /org/acme/overview")).toBeInTheDocument());
  });

  it("opens the new one when its opener asks for it", async () => {
    api.create.mutateAsync.mockResolvedValue({ ...registeringIdentityProvider, id: "production" });
    renderAt(<IdentityProvidersOrganization />, {
      pathname: ADD,
      state: { from: "/org/acme/overview", openCreated: true },
    });
    fillPlatformManaged();
    await act(async () => {
      fireEvent.click(submit());
    });
    await waitFor(() => expect(screen.getByText("Back to identity providers")).toBeInTheDocument());
  });

  it("does not cut a name short in UTF-16 units: the limit is in characters", () => {
    renderAt(<IdentityProvidersOrganization />, ADD);
    expect(field("displayName")).not.toHaveAttribute("maxlength");
  });

  it("records one whose applications the identity server manages", async () => {
    api.create.mutateAsync.mockResolvedValue(provisionIdentityProvider);
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByText("In the identity server"));
    // The platform's sections close, then leave the page.
    await waitFor(() => expect(field("registrationEndpoint")).toBeNull());
    expect(field("type")).toBeNull();
    type("displayName", "Partner");
    type("tokenEndpoint", "https://partner.example.com/token");
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync.mock.calls[0][0].body).toMatchObject({
      type: "provision",
      displayName: "Partner",
    });
    expect(api.create.mutateAsync.mock.calls[0][0].body.provisioning).toBeUndefined();
  });

  it("keeps only the grants a newly chosen type offers", () => {
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByLabelText("Only these"));
    fireEvent.click(screen.getByLabelText("Authorization Code"));
    choose("type", "Custom");
    expect(screen.queryByLabelText("Authorization Code")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Client Credentials")).not.toBeChecked();
  });

  it("clears the missing grant type message once all grant types are allowed again", () => {
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByLabelText("Only these"));
    fireEvent.click(screen.getByLabelText("Client Credentials"));
    fireEvent.click(screen.getByLabelText("Client Credentials"));
    expect(screen.getByText(/Choose at least one grant type/)).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText("All grant types"));
    expect(screen.queryByText(/Choose at least one grant type/)).not.toBeInTheDocument();
  });

  it("does not flag the grant types when only the identity provider type changes", () => {
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByLabelText("Only these"));
    choose("type", "Custom");
    expect(screen.queryByText(/Choose at least one grant type/)).not.toBeInTheDocument();
  });

  it("asks for the credential each authentication method takes", async () => {
    api.create.mutateAsync.mockResolvedValue(registeringIdentityProvider);
    renderAt(<IdentityProvidersOrganization />, ADD);
    choose("auth-method", "Basic authentication");
    await waitFor(() => expect(field("clientId")).toBeNull());
    expect(field("username")).not.toBeNull();
    expect(field("password")).not.toBeNull();

    choose("auth-method", "API key");
    expect(field("headerName")).not.toBeNull();
    expect(field("scheme")).not.toBeNull();
    type("displayName", "Production");
    type("tokenEndpoint", "https://idp.example.com/token");
    type("registrationEndpoint", "https://idp.example.com/register");
    type("apiKey", "key-1");
    type("headerName", "X-API-Key");
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync.mock.calls[0][0].body.provisioning.auth).toMatchObject({
      method: "api_key",
      apiKey: "key-1",
      headerName: "X-API-Key",
    });
  });

  it("fills the endpoints from a discovery document", async () => {
    api.discover.mutateAsync.mockResolvedValue({
      tokenEndpoint: "https://idp.example.com/token",
      authorizationEndpoint: "https://idp.example.com/authorize",
      registrationEndpoint: "https://idp.example.com/register",
      issuer: "https://idp.example.com",
      jwksUri: "https://idp.example.com/jwks",
    });
    renderAt(<IdentityProvidersOrganization />, ADD);
    type("discovery-url", "https://idp.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(field("tokenEndpoint").value).toBe("https://idp.example.com/token"));
    expect(field("issuer").value).toBe("https://idp.example.com");
    expect(field("jwksUri").value).toBe("https://idp.example.com/jwks");
    expect(api.discover.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: { url: "https://idp.example.com" },
    });
    expect(field("registrationEndpoint").value).toBe("https://idp.example.com/register");
    expect(
      screen.getByText(
        "Filled in the token endpoint, authorization endpoint, registration endpoint, issuer, " +
          "JWKS URI. Check them before adding the identity provider.",
      ),
    ).toBeInTheDocument();
  });

  it("keeps an endpoint typed while the discovery document was being read", async () => {
    let answer: (value: unknown) => void = () => undefined;
    api.discover.mutateAsync.mockReturnValue(new Promise((resolve) => (answer = resolve)));
    renderAt(<IdentityProvidersOrganization />, ADD);
    type("discovery-url", "https://idp.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(api.discover.mutateAsync).toHaveBeenCalledTimes(1));
    type("tokenEndpoint", "https://mine.example.com/token");
    await act(async () => {
      answer({
        tokenEndpoint: "https://idp.example.com/token",
        registrationEndpoint: "https://idp.example.com/register",
      });
    });
    expect(field("tokenEndpoint").value).toBe("https://mine.example.com/token");
    expect(field("registrationEndpoint").value).toBe("https://idp.example.com/register");

    // Every endpoint it found was typed meanwhile: nothing is filled, and it says so.
    api.discover.mutateAsync.mockReturnValue(new Promise((resolve) => (answer = resolve)));
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(api.discover.mutateAsync).toHaveBeenCalledTimes(2));
    type("tokenEndpoint", "https://mine.example.com/token2");
    await act(async () => {
      answer({ tokenEndpoint: "https://idp.example.com/token" });
    });
    expect(field("tokenEndpoint").value).toBe("https://mine.example.com/token2");
    // The registration endpoint the first read filled in is not in this document: it is cleared.
    expect(field("registrationEndpoint").value).toBe("");
    expect(
      screen.getByText(
        "Kept the endpoints you entered. Cleared the registration endpoint the previous URL filled in.",
      ),
    ).toBeInTheDocument();
  });

  it("reads a URL once when Enter is pressed again while it is being read", async () => {
    let answer: (value: unknown) => void = () => undefined;
    api.discover.mutateAsync.mockReturnValue(new Promise((resolve) => (answer = resolve)));
    renderAt(<IdentityProvidersOrganization />, ADD);
    type("discovery-url", "https://idp.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(api.discover.mutateAsync).toHaveBeenCalledTimes(1));
    type("tokenEndpoint", "https://mine.example.com/token");
    await act(async () => {
      fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
    expect(api.discover.mutateAsync).toHaveBeenCalledTimes(1);
    await act(async () => {
      answer({
        tokenEndpoint: "https://idp.example.com/token",
        registrationEndpoint: "https://idp.example.com/register",
      });
    });
    expect(field("tokenEndpoint").value).toBe("https://mine.example.com/token");
    expect(field("registrationEndpoint").value).toBe("https://idp.example.com/register");
  });

  it("uses only the latest read when replies for one URL arrive out of order", async () => {
    const answers: Array<(value: unknown) => void> = [];
    api.discover.mutateAsync.mockImplementation(
      () => new Promise((resolve) => answers.push(resolve)),
    );
    renderAt(<IdentityProvidersOrganization />, ADD);
    // The URL is changed and changed back, so two reads of it overlap.
    const urls = ["https://idp.example.com", "https://idp.example.org", "https://idp.example.com"];
    for (const [read, url] of urls.entries()) {
      type("discovery-url", url);
      fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
      await waitFor(() => expect(api.discover.mutateAsync).toHaveBeenCalledTimes(read + 1));
    }
    await act(async () => {
      answers[2]({ registrationEndpoint: "https://idp.example.com/register" });
    });
    await act(async () => {
      answers[0]({ registrationEndpoint: "https://stale.example.com/register" });
      answers[1]({ registrationEndpoint: "https://idp.example.org/register" });
    });
    expect(field("registrationEndpoint").value).toBe("https://idp.example.com/register");
  });

  it("clears an endpoint a previous URL filled in when the next URL's document leaves it out", async () => {
    api.discover.mutateAsync.mockResolvedValueOnce({
      tokenEndpoint: "https://a.example.com/token",
      authorizationEndpoint: "https://a.example.com/authorize",
      registrationEndpoint: "https://a.example.com/register",
    });
    renderAt(<IdentityProvidersOrganization />, ADD);
    type("discovery-url", "https://a.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(field("registrationEndpoint").value).toBe("https://a.example.com/register"));
    // The user's own authorization endpoint is theirs, whatever the next document says.
    type("authorizationEndpoint", "https://mine.example.com/authorize");

    api.discover.mutateAsync.mockResolvedValueOnce({ tokenEndpoint: "https://b.example.com/token" });
    type("discovery-url", "https://b.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(field("tokenEndpoint").value).toBe("https://b.example.com/token"));
    expect(field("registrationEndpoint").value).toBe("");
    expect(field("authorizationEndpoint").value).toBe("https://mine.example.com/authorize");
    expect(
      screen.getByText(/Cleared the registration endpoint the previous URL filled in\./),
    ).toBeInTheDocument();
  });

  it("clears a hidden endpoint a previous URL filled in, so it does not come back", async () => {
    api.discover.mutateAsync.mockResolvedValueOnce({
      tokenEndpoint: "https://a.example.com/token",
      registrationEndpoint: "https://a.example.com/register",
    });
    renderAt(<IdentityProvidersOrganization />, ADD);
    type("discovery-url", "https://a.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(field("registrationEndpoint").value).toBe("https://a.example.com/register"));

    // In the identity server: the registration endpoint is hidden. The next document lacks it, and
    // the token endpoint is typed while that document is read, so nothing visible is filled in.
    fireEvent.click(screen.getByText("In the identity server"));
    let answer: (value: unknown) => void = () => undefined;
    api.discover.mutateAsync.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
    type("discovery-url", "https://b.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(api.discover.mutateAsync).toHaveBeenCalledTimes(2));
    type("tokenEndpoint", "https://mine.example.com/token");
    await act(async () => {
      answer({ tokenEndpoint: "https://b.example.com/token" });
    });

    fireEvent.click(screen.getByText("In the platform"));
    expect(field("registrationEndpoint").value).toBe("");
    expect(field("tokenEndpoint").value).toBe("https://mine.example.com/token");
  });

  it("clears an endpoint a previous URL filled in even when the new document fills in nothing shown", async () => {
    api.discover.mutateAsync.mockResolvedValueOnce({ tokenEndpoint: "https://a.example.com/token" });
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByText("In the identity server"));
    type("discovery-url", "https://a.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() => expect(field("tokenEndpoint").value).toBe("https://a.example.com/token"));

    // B lists only an authorization endpoint, which is hidden here: nothing shown is filled in.
    api.discover.mutateAsync.mockResolvedValueOnce({ authorizationEndpoint: "https://b.example.com/authorize" });
    type("discovery-url", "https://b.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    await waitFor(() =>
      expect(
        screen.getByText(
          "The discovery document could not be read from that URL. Cleared the token endpoint the previous URL filled in.",
        ),
      ).toBeInTheDocument(),
    );
    expect(field("tokenEndpoint").value).toBe("");
  });

  it("reads the discovery document once the URL stops changing", async () => {
    api.discover.mutateAsync.mockResolvedValue({ tokenEndpoint: "https://idp.example.com/token" });
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByText("In the identity server"));
    type("discovery-url", "https://idp.example.co");
    type("discovery-url", "https://idp.example.com");
    await waitFor(() => expect(api.discover.mutateAsync).toHaveBeenCalledTimes(1), {
      timeout: 3000,
    });
    await waitFor(() => expect(screen.getByText(/endpoint. Check it before/)).toBeInTheDocument());
  });

  it("says why a discovery document could not be used", async () => {
    api.discover.mutateAsync.mockRejectedValueOnce(
      new Error("The discovery document could not be read from that URL: status 404."),
    );
    renderAt(<IdentityProvidersOrganization />, ADD);
    type("discovery-url", "https://idp.example.com");
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    expect(await screen.findByText(/status 404/)).toBeInTheDocument();

    api.discover.mutateAsync.mockResolvedValueOnce({});
    fireEvent.keyDown(field("discovery-url"), { key: "Enter" });
    expect(
      await screen.findByText("The discovery document could not be read from that URL."),
    ).toBeInTheDocument();
  });

  it("shows why it could not be saved, and keeps the form", async () => {
    api.create.error = new Error(
      "An identity provider with that name already exists in this organization.",
    );
    api.create.mutateAsync.mockRejectedValue(api.create.error);
    renderAt(<IdentityProvidersOrganization />, ADD);
    expect(
      screen.getByText("An identity provider with that name already exists in this organization."),
    ).toBeInTheDocument();
    fillPlatformManaged();
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(field("displayName").value).toBe("Production");
  });

  it("registers under a free name when another identity provider already has this one", async () => {
    api.create.mutateAsync
      .mockRejectedValueOnce({
        message: "An identity provider with that name already exists in this organization.",
      })
      .mockResolvedValueOnce({ ...registeringIdentityProvider, id: "production-2" });
    renderAt(<IdentityProvidersOrganization />, ADD);
    fillPlatformManaged();
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync.mock.calls.map(([v]) => v.body.id)).toEqual([
      "production",
      "production-2",
    ]);
  });

  it("sends the description, and a scope still being typed", async () => {
    api.create.mutateAsync.mockResolvedValue(registeringIdentityProvider);
    renderAt(<IdentityProvidersOrganization />, ADD);
    fillPlatformManaged();
    type("description", "The production tenant");
    // Typed, but neither space nor Enter pressed before saving.
    fireEvent.change(field("scopes"), { target: { value: "internal_dcr_create" } });
    await act(async () => {
      fireEvent.click(submit());
    });
    const body = api.create.mutateAsync.mock.calls[0][0].body;
    expect(body.description).toBe("The production tenant");
    expect(body.provisioning.auth.scopes).toEqual(["internal_dcr_create"]);
  });

  it("asks which claims identify an agent once it is used for agent identity", async () => {
    api.create.mutateAsync.mockResolvedValue(provisionIdentityProvider);
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByText("In the identity server"));
    await waitFor(() => expect(field("registrationEndpoint")).toBeNull());
    type("displayName", "Entra");
    type("tokenEndpoint", "https://login.example.com/token");
    expect(field("agent-id-claims")).toBeNull();

    fireEvent.click(screen.getByLabelText("Use this identity provider for agent identity"));
    expect(field("agent-id-claims")).not.toBeNull();
    // Enabled without an issuer or claims: refused, and nothing is sent.
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync).not.toHaveBeenCalled();
    expect(
      screen.getByText(/Issuer is required to use this identity provider/),
    ).toBeInTheDocument();

    type("issuer", "https://login.example.com/t/v2.0");
    fireEvent.change(field("agent-id-claims"), { target: { value: "oid " } });
    // A claim still being typed is sent too.
    fireEvent.change(field("agent-id-claims"), { target: { value: "tid" } });
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync.mock.calls[0][0].body.agentId).toEqual({
      enabled: true,
      claims: ["oid", "tid"],
    });
  });

  it("sends no agentId while the identity provider is not used for agent identity", async () => {
    api.create.mutateAsync.mockResolvedValue(registeringIdentityProvider);
    renderAt(<IdentityProvidersOrganization />, ADD);
    fillPlatformManaged();
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.create.mutateAsync.mock.calls[0][0].body.agentId).toBeUndefined();
  });

  it("returns to the list on cancel", () => {
    renderAt(<IdentityProvidersOrganization />, ADD);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByText("Identity Providers")).toBeInTheDocument();
  });
});

describe("editing an identity provider", () => {
  it("keeps what is fixed at creation and the stored secret", async () => {
    api.update.mutateAsync.mockResolvedValue(registeringIdentityProvider);
    renderAt(<IdentityProvidersOrganization />, EDIT);
    expect(field("managedBy").value).toBe("Managed in the platform");
    expect(field("clientSecret").placeholder).toBe("Leave blank to keep the stored secret");
    expect(field("discovery-url")).toBeNull();
    type("displayName", "Production EU");
    await act(async () => {
      fireEvent.click(submit());
    });
    expect(api.update.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", identityProviderId: "prod" },
      body: expect.objectContaining({ displayName: "Production EU", type: "thunderid" }),
    });
    expect(
      api.update.mutateAsync.mock.calls[0][0].body.provisioning.auth.clientSecret,
    ).toBeUndefined();
    await waitFor(() => expect(screen.getByText("Back to identity providers")).toBeInTheDocument());
  });

  it("asks for the secret again when an endpoint it reaches moves to another server", () => {
    renderAt(<IdentityProvidersOrganization />, EDIT);
    type("tokenEndpoint", "https://elsewhere.example.com/token");
    expect(field("clientSecret").placeholder).toBe("Enter the client secret");
    expect(
      screen.getByText(
        "An endpoint is on another server now: enter the secret again to send it there.",
      ),
    ).toBeInTheDocument();
    type("clientSecret", "new-secret");
    expect(
      screen.queryByText(
        "An endpoint is on another server now: enter the secret again to send it there.",
      ),
    ).toBeInTheDocument();
    expect(field("clientSecret").value).toBe("new-secret");
  });

  it("states that a provision identity provider's applications are the identity server's", () => {
    api.get.data = provisionIdentityProvider;
    renderAt(<IdentityProvidersOrganization />, EDIT);
    expect(field("managedBy").value).toBe("Managed in the identity server");
    expect(field("registrationEndpoint")).toBeNull();
  });

  it("still shows a type this build no longer offers", () => {
    api.get.data = { ...registeringIdentityProvider, type: "okta" };
    renderAt(<IdentityProvidersOrganization />, EDIT);
    expect(screen.getByText("okta")).toBeInTheDocument();
  });

  it("offers a retry when the identity provider did not load", () => {
    api.get = { data: undefined, isLoading: false, error: new Error("gone"), refetch: vi.fn() };
    renderAt(<IdentityProvidersOrganization />, EDIT);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(api.get.refetch).toHaveBeenCalled();
  });
});
