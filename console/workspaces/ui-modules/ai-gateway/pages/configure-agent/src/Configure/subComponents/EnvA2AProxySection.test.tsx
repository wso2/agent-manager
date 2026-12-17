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

import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const setProxy = vi.fn();
const removeProxy = vi.fn();
const republish = vi.fn();
const addConfirmation = vi.fn();
const copyToClipboard = vi.fn().mockResolvedValue(true);

vi.mock("@agent-management-platform/api-client", () => ({
  useSetA2AProxy: () => ({ mutate: setProxy, isPending: false }),
  useDeleteA2AProxy: () => ({ mutate: removeProxy, isPending: false }),
  useRefreshA2AProxy: () => ({ mutate: republish, isPending: false }),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  useConfirmationDialog: () => ({ addConfirmation }),
  copyToClipboard: (text: string) => copyToClipboard(text),
}));

vi.mock("./ProxySecurityDrawer", () => ({
  ProxySecurityDrawer: ({ open }: { open: boolean }) => (open ? <div>security drawer</div> : null),
}));

import {
  FeatureManagementProvider, type FeatureAccessConfig,
} from "@agent-management-platform/feature-management";
import { EnvA2AProxySection } from "./EnvA2AProxySection";
import type { A2AProxy, A2AProxyStatus } from "@agent-management-platform/types";

// A stored A2aProxy document in the shape the API returns.
const a2aProxy = (
  { state, reason = "", gatewayUrl = "", header = "" }:
  { state: A2AProxyStatus; reason?: string; gatewayUrl?: string; header?: string },
): A2AProxy => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "A2aProxy",
  metadata: { name: "agent" },
  spec: { agent: "agent", ...(header ? { upstream: { auth: { header } } } : {}) },
  status: { state, reason, gatewayUrl },
});

const params = { orgName: "org", projName: "proj", agentName: "agent", envId: "dev" };
const cardUrl = "https://agent.example.com/.well-known/agent-card.json";
const gatewayUrl = "https://gw.example/org/proj/agent";
const storedFields = { state: "DEPLOYED" as const, reason: "", gatewayUrl, header: "X-Key" };
const stored = a2aProxy(storedFields);
const save = () => fireEvent.click(screen.getByRole("button", { name: "Save" }));

beforeEach(() => vi.clearAllMocks());

describe("EnvA2AProxySection", () => {
  describe("permissions", () => {
    const withAccess = (access: Partial<FeatureAccessConfig>, proxy?: A2AProxy) => render(
      <FeatureManagementProvider featureAccess={{ agent_write: true, ...access }}>
        <EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={proxy} />
      </FeatureManagementProvider>,
    );

    it("offers routing only with the proxy create scope", () => {
      withAccess({ a2a_proxy_create: false });
      expect(screen.queryByLabelText("Route through gateway")).toBeNull();
    });

    it("offers routing to a proxy writer without agent write", () => {
      withAccess({ agent_write: false, a2a_proxy_create: true });
      expect(screen.getByLabelText("Route through gateway")).toBeInTheDocument();
    });

    it("lets an update-only role change the header but not stop routing", () => {
      withAccess({ a2a_proxy_update: true, a2a_proxy_delete: false }, stored);
      fireEvent.click(screen.getByLabelText("Route through gateway"));
      expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
      fireEvent.click(screen.getByLabelText("Route through gateway"));
      fireEvent.change(screen.getByLabelText("Upstream header"), { target: { value: "X-New" } });
      expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    });

    it("lets a delete-only role stop routing but not change the header", () => {
      withAccess({ a2a_proxy_update: false, a2a_proxy_delete: true }, stored);
      fireEvent.change(screen.getByLabelText("Upstream header"), { target: { value: "X-New" } });
      expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
      fireEvent.change(screen.getByLabelText("Upstream header"), { target: { value: "X-Key" } });
      fireEvent.click(screen.getByLabelText("Route through gateway"));
      expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    });

    it("hides the security settings without the agent update and deploy scopes", () => {
      withAccess({ agent_deploy_settings_update: false }, stored);
      expect(screen.queryByRole("button", { name: "Security settings" })).toBeNull();
    });

    it("hides the edit and retry controls without the proxy update and delete scopes", () => {
      withAccess(
        { a2a_proxy_update: false, a2a_proxy_delete: false },
        a2aProxy({ state: "FAILED", reason: "DEPLOYMENT_TIMEOUT" }),
      );
      expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    });
  });

  it("saves a toggle-only change", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} />);
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("Route through gateway"));
    save();
    expect(setProxy).toHaveBeenCalledWith({ params, body: {}, create: true }, expect.anything());
  });

  it("disables the controls while a routing save is in flight", () => {
    const { rerender } = render(<EnvA2AProxySection params={params} cardUrl={cardUrl} />);
    fireEvent.click(screen.getByLabelText("Route through gateway"));
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    rerender(<EnvA2AProxySection params={params} cardUrl={cardUrl} saving />);
    expect(screen.getByLabelText("Route through gateway")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("keeps the stored secret when only the header changes", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={stored} />);
    expect(screen.getByText("A value is stored.")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Upstream header"), { target: { value: "X-New" } });
    save();
    expect(setProxy).toHaveBeenCalledWith(
      { params, body: { upstreamAuth: { header: "X-New" } }, create: false }, expect.anything());
  });

  it("forgets a replaced secret once it is saved under the same header", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={stored} />);
    fireEvent.click(screen.getByRole("button", { name: "Replace" }));
    fireEvent.change(screen.getByLabelText("Header value"), { target: { value: "s3cret" } });
    save();
    expect(setProxy).toHaveBeenCalledWith(
      { params, body: { upstreamAuth: { header: "X-Key", value: "s3cret" } }, create: false },
      expect.objectContaining({ onSuccess: expect.any(Function) }),
    );
    act(() => setProxy.mock.calls[0][1].onSuccess());
    expect(screen.queryByLabelText("Header value")).not.toBeInTheDocument();
    expect(screen.getByText("A value is stored.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("refuses a new value while the card URL is http", () => {
    render(<EnvA2AProxySection params={params} cardUrl="http://agent.example.com/card.json" proxy={stored} />);
    fireEvent.click(screen.getByRole("button", { name: "Replace" }));
    fireEvent.change(screen.getByLabelText("Header value"), { target: { value: "s3cret" } });
    expect(screen.getByText("The card URL must use https to send a header value")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("asks before clearing the stored value", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={stored} />);
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    save();
    expect(setProxy).not.toHaveBeenCalled();
    addConfirmation.mock.calls[0][0].onConfirm();
    expect(setProxy).toHaveBeenCalledWith({ params, body: {}, create: false }, expect.anything());
  });

  it("asks before switching to direct", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={stored} />);
    fireEvent.click(screen.getByLabelText("Route through gateway"));
    save();
    expect(removeProxy).not.toHaveBeenCalled();
    addConfirmation.mock.calls[0][0].onConfirm();
    expect(removeProxy).toHaveBeenCalledWith(params);
  });

  it("keeps Save disabled for a value the gateway cannot carry", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} />);
    fireEvent.click(screen.getByLabelText("Route through gateway"));
    fireEvent.change(screen.getByLabelText("Upstream header"), { target: { value: "X-Key" } });
    fireEvent.change(screen.getByLabelText("Header value"), { target: { value: "it's" } });
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it.each([
    ["DEPLOYING", "Deploying to gateway"],
    ["DEPLOYED", "Routed through gateway"],
    ["UNDEPLOYING", "Removing from gateway"],
    ["UNDEPLOYED", "Not on gateway"],
    ["FAILED", "Gateway deploy failed"],
  ] as const)("labels a %s proxy", (status, label) => {
    const proxy = a2aProxy({ ...storedFields, state: status });
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={proxy} />);
    expect(screen.getByText(label)).toBeInTheDocument();
  });

  it("shows a failed deploy with its reason and offers a retry", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={a2aProxy({ ...storedFields, state: "FAILED", reason: "no JSONRPC interface" })} />);
    expect(screen.getByText("Gateway deploy failed")).toBeInTheDocument();
    expect(screen.getByText(/no JSONRPC interface/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(republish).toHaveBeenCalledWith(params);
  });

  it("warns that a DEPLOYED proxy serves the previous configuration when its update failed", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={a2aProxy({ ...storedFields, reason: "card fetch failed" })} />);
    expect(screen.getByText(gatewayUrl)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "serving the previous configuration — last update failed: card fetch failed");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(republish).toHaveBeenCalledWith(params);
  });

  it("shows no warning for a healthy DEPLOYED proxy", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={stored} />);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("opens the gateway security settings only while proxied", async () => {
    const { rerender } = render(<EnvA2AProxySection params={params} cardUrl={cardUrl} />);
    expect(screen.queryByRole("button", { name: /security settings/i })).not.toBeInTheDocument();
    rerender(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={stored} />);
    fireEvent.click(screen.getByRole("button", { name: /security settings/i }));
    expect(await screen.findByText("security drawer")).toBeInTheDocument();
  });

  it("shows the gateway URL once deployed and copies it", async () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl} proxy={stored} />);
    expect(screen.getByText(gatewayUrl)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Copy gateway URL" }));
    expect(copyToClipboard).toHaveBeenCalledWith(gatewayUrl);
    fireEvent.mouseOver(screen.getByRole("button", { name: "Copy gateway URL" }));
    expect(await screen.findByText("Copied!")).toBeInTheDocument();
  });

  it("says no ingress gateway is mapped when the environment has none", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl}
      proxy={a2aProxy({ ...storedFields, state: "UNDEPLOYED", reason: "no gateway in this environment", gatewayUrl: "" })} />);
    expect(screen.getByText(/No ingress gateway is mapped/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copy gateway URL" })).not.toBeInTheDocument();
  });

  it("hides the gateway URL until the proxy is deployed and says what a deploy waits for", () => {
    render(<EnvA2AProxySection params={params} cardUrl={cardUrl}
      proxy={a2aProxy({ ...storedFields, state: "DEPLOYING", reason: "the origin's card can't be fetched" })} />);
    expect(screen.queryByText(gatewayUrl)).not.toBeInTheDocument();
    expect(screen.queryByText(/No ingress gateway is mapped/)).not.toBeInTheDocument();
    expect(screen.getByText("the origin's card can't be fetched")).toBeInTheDocument();
  });
});
