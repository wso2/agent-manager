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

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  agent: undefined as unknown,
  loading: false,
  canReadProviders: true,
  canWrite: true,
  providers: [] as { displayName: string; issuer: string }[],
}));
vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: () => ({ data: h.agent, isLoading: h.loading }),
  useListIdentityProviders: () => ({ data: { list: h.providers }, isLoading: false }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useIdentityProviderFeatures: () => ({ canView: h.canReadProviders }),
  useResourceAccess: () => ({ canWrite: h.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  OverviewCardHeader: (p: { title: string; actionHref?: string }) =>
    p.actionHref ? <a href={p.actionHref}>{p.title}</a> : <h3>{p.title}</h3>,
  OverviewCardLoading: (p: { label: string }) => <div role="progressbar" aria-label={p.label} />,
  OverviewEmptyState: (p: { title: string; action?: { label: string; href: string } }) => (
    <div>
      <p>{p.title}</p>
      {p.action && <a href={p.action.href}>{p.action.label}</a>}
    </div>
  ),
}));

import { AgentIdOverviewPanel } from "./AgentIdOverviewPanel";

const ISSUER = "https://idp.example/oauth2/token";

const renderPanel = () =>
  render(
    <MemoryRouter>
      <AgentIdOverviewPanel orgId="acme" projectId="shop" agentId="bot" envId="dev" />
    </MemoryRouter>,
  );

beforeEach(() => {
  h.agent = { name: "bot", identity: { source: "trusted_idp", issuer: ISSUER, claims: [] } };
  h.loading = false;
  h.canReadProviders = true;
  h.canWrite = true;
  h.providers = [{ displayName: "ThunderID", issuer: ISSUER }];
});

describe("AgentIdOverviewPanel", () => {
  it("names the trusted provider, marked externally managed, and links to Agent ID", () => {
    renderPanel();
    expect(screen.getByText("Identity provider")).toBeInTheDocument();
    expect(screen.getByText("ThunderID")).toBeInTheDocument();
    expect(screen.getByText("Externally managed")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Agent ID" })).toHaveAttribute(
      "href",
      "/org/acme/project/shop/agents/bot/agent-id",
    );
  });

  it("shows a spinner, and no link yet, while the agent loads", () => {
    h.agent = undefined;
    h.loading = true;
    renderPanel();
    expect(screen.getByRole("progressbar", { name: "Loading Agent ID" })).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it("doesn't name the provider to users who may not read providers", () => {
    h.canReadProviders = false;
    renderPanel();
    expect(screen.getByText("Trusted identity provider")).toBeInTheDocument();
    expect(screen.queryByText("ThunderID")).not.toBeInTheDocument();
  });

  it("says when no identity is configured, and offers to configure it", () => {
    h.agent = { name: "bot" };
    renderPanel();
    expect(screen.getByText("No external identity configured")).toBeInTheDocument();
    expect(screen.queryByText("Externally managed")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Configure Agent ID" })).toHaveAttribute(
      "href",
      "/org/acme/project/shop/agents/bot/agent-id/edit",
    );
    // One way in: Configure, not the header's link as well.
    expect(screen.queryByRole("link", { name: "Agent ID" })).not.toBeInTheDocument();
  });

  it("links to Agent ID, without Configure, for users who may not edit the agent", () => {
    h.agent = { name: "bot" };
    h.canWrite = false;
    renderPanel();
    expect(screen.queryByRole("link", { name: "Configure Agent ID" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Agent ID" })).toHaveAttribute(
      "href",
      "/org/acme/project/shop/agents/bot/agent-id",
    );
  });
});
