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


import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import { SelfHostedSetupSteps } from "./SelfHostedSetupSteps";
import type { ReactNode } from "react";
import {
  forgetNewGatewayToken,
  keepNewGatewayToken,
  useForgetNewGatewayTokenOnLeave,
} from "./newGatewayToken";

const hoisted = vi.hoisted(() => ({
  refetch: vi.fn(),
  createToken: vi.fn(),
  revokeToken: vi.fn(),
  copy: vi.fn(),
  gateway: { status: "INACTIVE", name: "edge", vhost: "https://gw.example.com" } as Record<
    string,
    unknown
  >,
}));

// MUI renders are slow on a busy machine; leave headroom over the 5s default.
vi.setConfig({ testTimeout: 30_000 });

vi.mock("@agent-management-platform/api-client", () => ({
  useSelfHostedGatewayTokens: () => ({ refetch: hoisted.refetch }),
  useCreateSelfHostedGatewayToken: () => ({ mutateAsync: hoisted.createToken }),
  useRevokeSelfHostedGatewayToken: () => ({ mutateAsync: hoisted.revokeToken }),
  useGetGateway: () => ({
    data: hoisted.gateway,
    error: null,
    isFetching: false,
    refetch: vi.fn(),
  }),
  isGatewayActive: (gateway?: { status?: string }) => gateway?.status === "ACTIVE",
}));

// The block itself (copy feedback, failures) is tested in shared-component; here, what
// each step shows and what it copies.
vi.mock("@agent-management-platform/shared-component", () => ({
  getAgentManagerUrl: () => "https://acp.example.com",
  getInstalledChartVersion: () => "2.0.0-m1",
  getAcpChartRegistry: () => "",
  shellQuote: (value: string) => `'${value.replace(/'/g, `'"'"'`)}'`,
  CommandBlock: ({
    display,
    copyValue,
    copyLabel,
  }: {
    display: string;
    copyValue?: string;
    copyLabel: string;
  }) => (
    <div>
      <pre>{display}</pre>
      <button type="button" aria-label={`Copy ${copyLabel}`} onClick={() => hoisted.copy(copyValue ?? display)}>
        Copy
      </button>
    </div>
  ),
}));

// The page around the steps holds the gateway's token, as the setup and view pages do.
function GatewayPage({ children }: { children: ReactNode }) {
  useForgetNewGatewayTokenOnLeave("gw-1");
  return <>{children}</>;
}

// The token the add page left for this gateway, as the steps read it from the store.
const renderSteps = (initialToken: string | null = null, canManageTokens = true) => {
  if (initialToken) keepNewGatewayToken("gw-1", initialToken);
  return render(
    <FeatureManagementProvider featureAccess={{ gateway_token_write: canManageTokens }}>
      <GatewayPage>
        <SelfHostedSetupSteps orgName="acme" gatewayId="gw-1" />
      </GatewayPage>
    </FeatureManagementProvider>,
  );
};

beforeEach(() => {
  vi.clearAllMocks();
  forgetNewGatewayToken("gw-1");
  hoisted.gateway = { status: "INACTIVE", name: "edge", vhost: "https://gw.example.com" };
  hoisted.copy.mockResolvedValue(true);
  hoisted.revokeToken.mockResolvedValue({});
});

describe("SelfHostedSetupSteps", () => {
  it("shows the Helm steps first: the token Secret, the values file and the chart in gateway mode", () => {
    renderSteps("tok-secret");
    expect(
      screen.getByRole("tab", { name: "Kubernetes (Helm)", selected: true }),
    ).toBeInTheDocument();
    expect(screen.getByText("1. Store the registration token")).toBeInTheDocument();
    expect(screen.getByText("2. Write the gateway's settings")).toBeInTheDocument();
    expect(screen.getByText("3. Install the chart in gateway mode")).toBeInTheDocument();
    expect(screen.getByText("4. Wait for the gateway to connect")).toBeInTheDocument();
    expect(screen.queryByText("3. Wait for the gateway to connect")).not.toBeInTheDocument();
    expect(
      screen.getByText(/cat > edge-values\.yaml << 'VALUES'/, { selector: "pre" }),
    ).toBeInTheDocument();
    expect(screen.getByText(/host: "localhost:9243"/, { selector: "pre" })).toBeInTheDocument();
    expect(
      screen.getByText(/uri: "https:\/\/acp\.example\.com\/auth\/external\/jwks\.json"/, {
        selector: "pre",
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/gatewayhost: "gw\.example\.com"/, { selector: "pre" }),
    ).toBeInTheDocument();
    const install = screen.getByText(/^helm install edge oci:\/\/ghcr\.io\//, { selector: "pre" });
    expect(install).toHaveTextContent(
      "/agent-manager/helm-charts/choreo-ai-gateway --version ",
    );
    expect(install).toHaveTextContent(/-n 'gateways' -f edge-values\.yaml$/);
    expect(
      screen.getByText(/kubectl rollout restart deployment .*component=controller/, {
        selector: "pre",
      }),
    ).toBeInTheDocument();
  });

  it("keeps the token off screen but copies it in the Secret command", async () => {
    renderSteps("tok-secret");
    expect(screen.getByText(/Copy the command now/)).toBeInTheDocument();
    expect(screen.getByText(/--from-literal=token='<your-gateway-token>'/)).toBeInTheDocument();
    expect(screen.queryByText(/tok-secret/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Copy token Secret command" }));
    expect(hoisted.copy).toHaveBeenCalledWith(expect.stringContaining("--from-literal=token='tok-secret'"));
  });

  it("shows the Docker steps from the release's Compose bundle", async () => {
    renderSteps("tok-secret");
    fireEvent.click(screen.getByRole("tab", { name: "Docker" }));
    expect(screen.getByText("1. Download the gateway")).toBeInTheDocument();
    expect(screen.getByText("4. Wait for the gateway to connect")).toBeInTheDocument();
    expect(screen.getByText(/gateway-standalone/, { selector: "pre" })).toBeInTheDocument();
    expect(screen.getByText(/GATEWAY_TOKEN=<your-gateway-token>/)).toBeInTheDocument();
    // After the command that writes .env, which would otherwise erase it.
    const caNote = screen.getByText(/GATEWAY_CONTROLPLANE_CA_DIR=\.\/ca/);
    expect(caNote).toHaveTextContent(/the host in GATEWAY_CONTROLPLANE_URL/);
    const configure = screen.getByText(/cat > \.env/, { selector: "pre" });
    const order = configure.compareDocumentPosition(caNote);
    expect(order & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText("docker compose up -d --force-recreate --wait")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Copy configure command" }));
    expect(hoisted.copy).toHaveBeenCalledWith(expect.stringContaining("GATEWAY_TOKEN=tok-secret"));
  });

  it("copies a command without a token as shown", () => {
    renderSteps("tok-secret");
    fireEvent.click(screen.getByRole("tab", { name: "Docker" }));
    fireEvent.click(screen.getByRole("button", { name: "Copy start command" }));
    expect(hoisted.copy).toHaveBeenCalledWith("docker compose up -d --force-recreate --wait");
  });

  it("revokes the active tokens and mints a new one on Reconfigure", async () => {
    hoisted.refetch.mockResolvedValue({
      data: {
        list: [
          { id: "old-1", status: "active" },
          { id: "old-2", status: "revoked" },
        ],
      },
    });
    hoisted.createToken.mockResolvedValue({ token: "fresh", tokenId: "new-1" });
    renderSteps();

    expect(screen.queryByRole("button", { name: "Copy token Secret command" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Reconfigure" }));

    expect(await screen.findByText(/New configuration generated/)).toBeInTheDocument();
    expect(hoisted.refetch).toHaveBeenCalledWith({ throwOnError: true });
    expect(hoisted.revokeToken).toHaveBeenCalledTimes(1);
    expect(hoisted.revokeToken).toHaveBeenCalledWith({
      orgName: "acme",
      gatewayId: "gw-1",
      tokenId: "old-1",
    });
    expect(hoisted.createToken).toHaveBeenCalledWith({ orgName: "acme", gatewayId: "gw-1" });

    fireEvent.click(screen.getByRole("button", { name: "Copy token Secret command" }));
    expect(hoisted.copy).toHaveBeenCalledWith(expect.stringContaining("--from-literal=token='fresh'"));
  });

  it("revokes and mints nothing when the token list fails to load", async () => {
    hoisted.refetch.mockRejectedValue(new Error("list failed"));
    renderSteps();
    fireEvent.click(screen.getByRole("button", { name: "Reconfigure" }));

    expect(await screen.findByText("list failed")).toBeInTheDocument();
    expect(hoisted.revokeToken).not.toHaveBeenCalled();
    expect(hoisted.createToken).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Reconfigure" })).toBeEnabled();
  });

  it("explains that the token is shown once to users who cannot manage tokens", () => {
    renderSteps(null, false);
    expect(screen.queryByRole("button", { name: "Reconfigure" })).not.toBeInTheDocument();
    expect(screen.getByText(/shown only once, when it is generated/)).toBeInTheDocument();
  });
});
