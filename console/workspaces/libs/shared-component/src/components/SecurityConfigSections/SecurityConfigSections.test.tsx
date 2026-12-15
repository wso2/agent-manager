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

import { createRef } from "react";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ConfigurationResponse } from "@agent-management-platform/types";

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: vi.fn(),
  useListIdentityProviders: vi.fn(),
}));

import { useGetAgent, useListIdentityProviders } from "@agent-management-platform/api-client";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import { SecurityConfigSections, type SecurityConfigHandle } from "./SecurityConfigSections";

const mockAgent = (type: string, subType?: string) =>
  vi.mocked(useGetAgent).mockReturnValue({
    data: { agentType: { type, subType } },
  } as unknown as ReturnType<typeof useGetAgent>);

/** The organization's identity providers as [display name, issuer] pairs; "" is no issuer. */
const mockIdentityProviders = (idps: Array<[string, string]>) =>
  vi.mocked(useListIdentityProviders).mockReturnValue({
    data: {
      list: idps.map(([displayName, issuer]) => ({ displayName, issuer: issuer || undefined })),
    },
  } as unknown as ReturnType<typeof useListIdentityProviders>);

const baseConfig = (overrides: Partial<ConfigurationResponse> = {}): ConfigurationResponse => ({
  projectName: "proj",
  agentName: "agent",
  environment: "dev",
  configurations: { env: [] },
  ...overrides,
});

function renderSections(
  cfg: ConfigurationResponse | undefined,
  props: { onValidityChange?: (v: boolean) => void; disabled?: boolean } = {},
) {
  const ref = createRef<SecurityConfigHandle>();
  const utils = render(
    <SecurityConfigSections
      ref={ref}
      orgName="org"
      projName="proj"
      agentName="agent"
      environment="dev"
      open
      configurations={cfg}
      {...props}
    />,
  );
  return { ref, ...utils };
}

const openSection = (title: RegExp) => {
  const heading = screen.getByRole("button", { name: title });
  if (heading.getAttribute("aria-expanded") !== "true") fireEvent.click(heading);
};

const addChip = (placeholder: string, value: string) => {
  const input = screen.getByPlaceholderText(placeholder);
  fireEvent.change(input, { target: { value } });
  fireEvent.keyDown(input, { key: "Enter" });
};

beforeEach(() => {
  vi.clearAllMocks();
  mockIdentityProviders([]);
  mockAgent("agent-api", "chat-api");
});

describe("SecurityConfigSections", () => {
  it("renders nothing and sends nothing for an agent without gateway policies", () => {
    mockAgent("internal-agent");
    const { ref, container } = renderSections(baseConfig());
    expect(container).toBeEmptyDOMElement();
    expect(ref.current?.buildBody()).toEqual({});
  });

  it("defaults to API key auth and closed CORS when nothing is configured", () => {
    const { ref } = renderSections(undefined);
    expect(ref.current?.buildBody()).toEqual({
      enableApiKeySecurity: true,
      enableOAuthSecurity: false,
      corsConfig: {
        enabled: false,
        allowOrigin: ["*"],
        allowMethods: ["GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"],
        allowHeaders: ["authorization", "Content-Type", "Origin", "X-API-Key"],
        allowCredentials: false,
      },
      resilienceTimeoutSeconds: 30,
    });
  });

  it("seeds 'none' when API key security is explicitly off", () => {
    const { ref } = renderSections(baseConfig({ enableApiKeySecurity: false }));
    expect(ref.current?.buildBody()).toMatchObject({
      enableApiKeySecurity: false,
      enableOAuthSecurity: false,
    });
  });

  describe("endpoint authentication", () => {
    it("disables OAuth until an identity provider has an issuer", () => {
      mockIdentityProviders([["No issuer", ""]]);
      renderSections(baseConfig());
      openSection(/Endpoint Authentication/);
      expect(
        screen.getByRole("radio", { name: "OAuth — add an identity provider with an issuer first" }),
      ).toBeDisabled();
      expect(useListIdentityProviders).toHaveBeenLastCalledWith(
        { orgName: "org" },
        { enabled: true, silent: true },
      );
    });

    it("reads no identity providers for an agent without gateway policies or a user who can't", () => {
      mockAgent("internal-agent");
      renderSections(baseConfig());
      expect(useListIdentityProviders).toHaveBeenLastCalledWith(
        { orgName: "org" },
        { enabled: false, silent: true },
      );

      mockAgent("agent-api", "chat-api");
      vi.mocked(useListIdentityProviders).mockClear();
      render(
        <FeatureManagementProvider featureAccess={{ identity_provider_read: false }}>
          <SecurityConfigSections
            orgName="org"
            projName="proj"
            agentName="agent"
            environment="dev"
            open
            configurations={baseConfig()}
          />
        </FeatureManagementProvider>,
      );
      expect(useListIdentityProviders).toHaveBeenLastCalledWith(
        { orgName: "org" },
        { enabled: false, silent: true },
      );
    });

    it("offers the identity providers with an issuer, pre-fills them and sends their issuers", () => {
      mockIdentityProviders([
        ["Corporate", "https://corp.example.com"],
        ["No issuer", ""],
        ["Partner", "https://partner.example.com"],
      ]);
      const onValidityChange = vi.fn();
      const { ref } = renderSections(baseConfig({ enableApiKeySecurity: true }), {
        onValidityChange,
      });
      openSection(/Endpoint Authentication/);
      fireEvent.click(screen.getByRole("radio", { name: "OAuth" }));

      // Shown by name; sent by issuer.
      expect(screen.getByRole("button", { name: "Corporate" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Partner" })).toBeInTheDocument();
      addChip("Add accepted audience (aud) values", "api://amp");
      fireEvent.change(screen.getByPlaceholderText("Bearer"), { target: { value: "Token" } });

      expect(ref.current?.validate()).toBe(true);
      expect(ref.current?.buildBody()).toMatchObject({
        enableApiKeySecurity: false,
        enableOAuthSecurity: true,
        oauthConfig: {
          issuers: ["https://corp.example.com", "https://partner.example.com"],
          audiences: ["api://amp"],
          headerName: "Authorization",
          authHeaderPrefix: "Token",
          forwardToken: true,
        },
      });
      expect(onValidityChange).toHaveBeenLastCalledWith(true);
    });

    it("offers only the identity providers, not typed text", () => {
      mockIdentityProviders([["Corporate", "https://corp.example.com"]]);
      renderSections(baseConfig({ enableOAuthSecurity: true, oauthConfig: { issuers: [] } }));
      openSection(/Endpoint Authentication/);
      const input = () =>
        within(
          screen.getByText("Identity Providers").closest(".MuiFormControl-root") as HTMLElement,
        ).getByRole("combobox");
      // Focused, as a user's typing is: MUI clears the text of an unfocused picker.
      input().focus();
      fireEvent.change(input(), { target: { value: "Corp" } });
      expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
        "Corporatehttps://corp.example.com",
      ]);
      fireEvent.change(input(), { target: { value: "https://typed.example.com" } });
      expect(screen.queryAllByRole("option")).toHaveLength(0);
      expect(screen.getByText("No options")).toBeInTheDocument();
    });

    it("shows an issuer no identity provider has any more as itself", () => {
      mockIdentityProviders([["Corporate", "https://corp.example.com"]]);
      renderSections(
        baseConfig({ enableOAuthSecurity: true, oauthConfig: { issuers: ["https://gone.example.com"] } }),
      );
      openSection(/Endpoint Authentication/);
      expect(screen.getByRole("button", { name: "https://gone.example.com" })).toBeInTheDocument();
    });

    it("is invalid in OAuth mode without an identity provider", async () => {
      mockIdentityProviders([["Corporate", "https://corp.example.com"]]);
      const onValidityChange = vi.fn();
      const { ref } = renderSections(
        baseConfig({ enableOAuthSecurity: true, oauthConfig: { issuers: ["https://corp.example.com"] } }),
        { onValidityChange },
      );
      openSection(/Endpoint Authentication/);

      // Remove the only issuer chip.
      const chip = screen.getByRole("button", { name: "Corporate" });
      fireEvent.click(within(chip).getByTestId("CancelIcon"));

      expect(screen.getByText("Select at least one identity provider.")).toBeInTheDocument();
      expect(ref.current?.validate()).toBe(false);
      await waitFor(() => expect(onValidityChange).toHaveBeenLastCalledWith(false));
    });

    it("switches back to no authentication", () => {
      const { ref } = renderSections(baseConfig({ enableApiKeySecurity: true }));
      openSection(/Endpoint Authentication/);
      fireEvent.click(screen.getByRole("radio", { name: "No authentication" }));
      expect(ref.current?.buildBody()).toMatchObject({ enableApiKeySecurity: false });
    });
  });

  describe("CORS", () => {
    const openCorsAdvanced = () => {
      openSection(/CORS Configuration/);
      fireEvent.click(screen.getByRole("switch", { name: "Enable CORS" }));
      fireEvent.click(screen.getByText("Advanced"));
    };

    it("restricts origins and allows credentials once all-origins is off", () => {
      const { ref } = renderSections(baseConfig());
      openCorsAdvanced();

      fireEvent.click(screen.getByRole("checkbox", { name: "Allow all origins" }));
      addChip("Add origin and press Enter", "https://app.example.com");
      fireEvent.click(screen.getByRole("checkbox", { name: "Allow credentials" }));

      expect(ref.current?.buildBody().corsConfig).toMatchObject({
        enabled: true,
        allowOrigin: ["https://app.example.com"],
        allowCredentials: true,
      });
      expect(screen.getByRole("button", { name: /CORS Configuration/ })).toHaveTextContent(
        "On · 1 origin",
      );

      // Back to all origins drops credentials.
      fireEvent.click(screen.getByRole("checkbox", { name: "Allow all origins" }));
      expect(ref.current?.buildBody().corsConfig).toMatchObject({
        allowOrigin: ["*"],
        allowCredentials: false,
      });
    });

    it("adds allowed methods and headers", () => {
      const { ref } = renderSections(baseConfig());
      openCorsAdvanced();
      addChip("Add method and press Enter", "HEAD");
      addChip("Add header and press Enter", "X-Trace");
      expect(ref.current?.buildBody().corsConfig).toMatchObject({
        allowMethods: ["GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "HEAD"],
        allowHeaders: ["authorization", "Content-Type", "Origin", "X-API-Key", "X-Trace"],
      });
    });

    it("seeds a stored origin list", () => {
      const { ref } = renderSections(
        baseConfig({
          corsConfig: {
            enabled: true,
            allowOrigin: ["https://a.example", "https://b.example"],
            allowCredentials: true,
          },
        }),
      );
      expect(screen.getByRole("button", { name: /CORS Configuration/ })).toHaveTextContent(
        "On · 2 origins",
      );
      expect(ref.current?.buildBody().corsConfig).toMatchObject({
        allowOrigin: ["https://a.example", "https://b.example"],
        allowCredentials: true,
      });
    });
  });

  describe("request timeout", () => {
    it("shows a whole-minute timeout in minutes and sends seconds", () => {
      const { ref } = renderSections(baseConfig({ resilienceTimeoutSeconds: 600 }));
      expect(screen.getByRole("button", { name: /Request Timeout/ })).toHaveTextContent("10 minutes");
      expect(ref.current?.buildBody().resilienceTimeoutSeconds).toBe(600);

      openSection(/Request Timeout/);
      fireEvent.mouseDown(screen.getByRole("combobox"));
      fireEvent.click(screen.getByRole("option", { name: "Seconds" }));
      expect(ref.current?.buildBody().resilienceTimeoutSeconds).toBe(10);
    });

    it.each([
      ["zero", "0"],
      ["blank", ""],
      ["fractional", "1.5"],
      ["over the cap", "3601"],
    ])("rejects a %s duration and restores the default on blur", (_label, value) => {
      const onValidityChange = vi.fn();
      const { ref } = renderSections(baseConfig({ resilienceTimeoutSeconds: 45 }), {
        onValidityChange,
      });
      openSection(/Request Timeout/);
      const input = screen.getByPlaceholderText("e.g. 30");
      fireEvent.change(input, { target: { value } });

      expect(screen.getByText("Enter a duration between 1s and 60m")).toBeInTheDocument();
      expect(ref.current?.validate()).toBe(false);
      expect(onValidityChange).toHaveBeenLastCalledWith(false);
      // An invalid value is never sent; the default goes instead.
      expect(ref.current?.buildBody().resilienceTimeoutSeconds).toBe(30);

      fireEvent.blur(input);
      expect(input).toHaveValue(30);
      expect(ref.current?.validate()).toBe(true);
    });
  });

  describe("Agent Card CORS (A2A)", () => {
    it("requires an origin for a custom card policy without all-origins", () => {
      mockAgent("agent-api", "a2a-agent");
      const onValidityChange = vi.fn();
      const { ref } = renderSections(baseConfig(), { onValidityChange });
      openSection(/Agent Card CORS/);
      fireEvent.click(screen.getByRole("radio", { name: "Custom" }));

      const card = () => screen.getByRole("button", { name: /Agent Card CORS/ });
      expect(card()).toHaveTextContent("On · all origins");

      // Unchecking all-origins clears the wildcard and leaves no origins.
      const cardSection = screen.getByText("Enable Agent Card CORS").closest(".MuiStack-root") as HTMLElement;
      fireEvent.click(within(cardSection).getByRole("checkbox", { name: "Allow all origins" }));
      expect(screen.getByText("Add at least one origin.")).toBeInTheDocument();
      expect(ref.current?.validate()).toBe(false);
      expect(onValidityChange).toHaveBeenLastCalledWith(false);

      const originInputs = screen.getAllByPlaceholderText("Add origin and press Enter");
      const cardOrigin = originInputs[originInputs.length - 1];
      fireEvent.change(cardOrigin, { target: { value: "https://card.example" } });
      fireEvent.keyDown(cardOrigin, { key: "Enter" });
      fireEvent.click(within(cardSection).getByRole("checkbox", { name: "Allow credentials" }));

      expect(ref.current?.validate()).toBe(true);
      expect(card()).toHaveTextContent("On · 1 origin");
      expect(ref.current?.buildBody().agentCardCorsConfig).toEqual({
        inherit: false,
        enabled: true,
        allowOrigin: ["https://card.example"],
        allowHeaders: ["Content-Type"],
        allowCredentials: true,
      });

      fireEvent.click(within(cardSection).getByRole("checkbox", { name: "Allow all origins" }));
      expect(ref.current?.buildBody().agentCardCorsConfig).toMatchObject({
        allowOrigin: ["*"],
        allowCredentials: false,
      });

      fireEvent.click(screen.getByRole("switch", { name: "Enable Agent Card CORS" }));
      expect(card()).toHaveTextContent("Off");
    });
  });
});
