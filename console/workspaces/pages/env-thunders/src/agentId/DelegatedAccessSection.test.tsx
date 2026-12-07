/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import {
  DelegatedAccessSection,
  chooseDelegatedAccessTarget,
} from "./DelegatedAccessSection";

const agent = {
  orgName: "agent-manager-team",
  projectName: "yashed",
  identityId: "identity-1",
};

describe("DelegatedAccessSection", () => {
  describe("Identity Platform (CP_MANAGED)", () => {
    it.each([
      "https://console.dev.example.com/iam/",
      "https://console.stage.example.com/iam/",
      "https://console.example.com/iam/",
      "https://console.eu.example.com/iam/",
    ])(
      "opens the agent in the configured Identity Platform console at %s",
      (consoleUrl) => {
        render(
          <DelegatedAccessSection
            {...agent}
            target="identityPlatform"
            consoleUrl={consoleUrl}
            isExternal={false}
          />,
        );
        const link = screen.getByRole("link", {
          name: "Configure in Identity Platform",
        });
        expect(link).toHaveAttribute(
          "href",
          `${consoleUrl}organizations/agent-manager-team/projects/yashed/agents/identity-1`,
        );
        expect(link).toHaveAttribute("rel", "noopener noreferrer");
        expect(
          screen.getByText(/credentials available to your hosted agent/),
        ).toBeInTheDocument();
      },
    );

    it("guides external agents and uses the selected identity", () => {
      render(
        <DelegatedAccessSection
          {...agent}
          target="identityPlatform"
          consoleUrl="/iam"
          identityId="identity-2"
          isExternal
        />,
      );
      expect(screen.getByText(/in your external runtime/)).toBeInTheDocument();
      expect(screen.getByRole("link")).toHaveAttribute(
        "href",
        `${window.location.origin}/iam/organizations/agent-manager-team/projects/yashed/agents/identity-2`,
      );
    });
  });

  describe("ThunderID (LEGACY_DIRECT)", () => {
    it.each([
      ["https://default-dev.thunder.amp.example.com", "https://default-dev.thunder.amp.example.com"],
      ["https://default-dev.thunder.amp.example.com/", "https://default-dev.thunder.amp.example.com"],
      ["http://default-default.thunder.amp.localhost:8080", "http://default-default.thunder.amp.localhost:8080"],
      ["https://thunder.example.com/oauth2/token", "https://thunder.example.com"],
    ])(
      "opens the agent in the environment's ThunderID console for issuer %s",
      (issuerUrl, expectedBase) => {
        render(
          <DelegatedAccessSection
            {...agent}
            target="thunder"
            consoleUrl={issuerUrl}
            isExternal={false}
          />,
        );
        const link = screen.getByRole("link", { name: "Open in ThunderID console" });
        expect(link).toHaveAttribute("href", `${expectedBase}/console/agents/identity-1`);
        expect(link).toHaveAttribute("rel", "noopener noreferrer");
        expect(screen.getByText(/Delegated mode/)).toBeInTheDocument();
        expect(screen.queryByText(/Identity Platform/)).not.toBeInTheDocument();
      },
    );

    it("guides external agents to use their own runtime", () => {
      render(
        <DelegatedAccessSection
          {...agent}
          target="thunder"
          consoleUrl="https://default-dev.thunder.amp.example.com"
          isExternal
        />,
      );
      expect(screen.getByText(/in your external runtime/)).toBeInTheDocument();
    });

    it("waits for an active agent identity before showing the link", () => {
      render(
        <DelegatedAccessSection
          {...agent}
          target="thunder"
          consoleUrl="https://default-dev.thunder.amp.example.com"
          identityId={undefined}
          isExternal={false}
        />,
      );
      expect(screen.getByText(/once the agent has an active Agent ID/)).toBeInTheDocument();
      expect(screen.queryByRole("link")).not.toBeInTheDocument();
    });
  });

  it("waits for an active agent identity before showing the link", () => {
    render(
      <DelegatedAccessSection
        {...agent}
        target="identityPlatform"
        consoleUrl="/iam"
        identityId={undefined}
        isExternal
      />,
    );
    expect(
      screen.getByText(/once the agent has an active Agent ID/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it.each(["identityPlatform", "thunder"] as const)(
    "hides the %s section when the console URL is unavailable or invalid",
    (target) => {
      for (const consoleUrl of [
        undefined,
        "$IDENTITY_PLATFORM_URL",
        "javascript:alert(1)",
        "//example.com/iam",
        "https://user:pass@example.com",
      ]) {
        const { unmount } = render(
          <DelegatedAccessSection
            {...agent}
            target={target}
            consoleUrl={consoleUrl}
            isExternal={false}
          />,
        );
        expect(
          screen.queryByRole("heading", { name: "Delegated Access (OBO)" }),
        ).not.toBeInTheDocument();
        unmount();
      }
    },
  );

  describe("chooseDelegatedAccessTarget", () => {
    const ipConsole = "https://console.example.com/iam/";

    it("waits for the runtime config", () => {
      expect(chooseDelegatedAccessTarget(undefined, ipConsole)).toBeUndefined();
      expect(chooseDelegatedAccessTarget(undefined, undefined)).toBeUndefined();
    });

    it("uses Identity Platform in CP_MANAGED mode", () => {
      expect(
        chooseDelegatedAccessTarget({ identityControlPlaneEnabled: true }, ipConsole),
      ).toBe("identityPlatform");
    });

    it.each([{ identityControlPlaneEnabled: false }, {}])(
      "uses ThunderID on-prem in legacy mode (%o)",
      (runtimeConfig) => {
        for (const consoleUrl of [undefined, "$IDENTITY_PLATFORM_URL"]) {
          expect(chooseDelegatedAccessTarget(runtimeConfig, consoleUrl)).toBe("thunder");
        }
      },
    );

    it("hides the section in legacy mode when an Identity Platform console is configured", () => {
      expect(
        chooseDelegatedAccessTarget({ identityControlPlaneEnabled: false }, ipConsole),
      ).toBeUndefined();
    });
  });
});
