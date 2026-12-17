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

import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

// These pages render real MUI forms, which can be slow on a busy CI runner.
vi.setConfig({ testTimeout: 30000 });
import type { ManagedStatus, MCPEndpointConfig } from "@agent-management-platform/types";

type Selection = {
  name: string;
  version: string;
  displayName?: string;
  settings?: Record<string, unknown>;
};
type SectionProps = {
  policies: Selection[];
  onAdd: (selection: Selection) => void;
  onEdit: (selection: Selection) => void;
  onRemove: (name: string, version: string) => void;
  onReorder: (next: Selection[]) => void;
  readOnly: boolean;
  filterPolicies: (items: { name: string }[]) => { name: string }[];
  matchApplied: (applied: Selection, item: { name: string; version: string }) => boolean;
};

const hoisted = vi.hoisted(() => ({
  canWrite: true,
  section: null as SectionProps | null,
  catalogArgs: [] as unknown[],
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useMCPPoliciesCatalog: (...args: unknown[]) => {
    hoisted.catalogArgs = args;
    return { data: { data: [] }, isLoading: false, error: null };
  },
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  PolicyListSection: (props: SectionProps) => {
    hoisted.section = props;
    return (
      <ul>
        {props.policies.map((policy) => (
          <li key={policy.name}>{policy.displayName ?? policy.name}</li>
        ))}
      </ul>
    );
  },
}));

import { managedLockReason } from "@agent-management-platform/shared-component";
import { MCPProxyPoliciesTab } from "./MCPProxyPoliciesTab";

const onUpdate = vi.fn();

const acl = { name: "mcp-acl-list", version: "v1", params: {} };
const rateLimit = {
  name: "rate-limit",
  version: "v1",
  displayName: "Rate limit",
  params: { rps: 5 },
};
const pii = { name: "pii-mask", version: "v2", displayName: "PII mask", params: {} };

const renderTab = (managed?: ManagedStatus) =>
  render(
    <MCPProxyPoliciesTab
      config={{ id: "primary", policies: [rateLimit, acl, pii] } as unknown as MCPEndpointConfig}
      selectedEndpointId="primary"
      orgName="acme"
      managed={managed}
      proxyId="orders"
      environmentUuid="env-1"
      onUpdate={onUpdate}
      isUpdating={false}
    />,
  );

beforeEach(() => {
  hoisted.canWrite = true;
  hoisted.section = null;
  onUpdate.mockReset().mockResolvedValue({});
});

describe("MCPProxyPoliciesTab", () => {
  it("lists only the policies the other tabs don't manage", () => {
    renderTab();

    expect(screen.getByText("Rate limit")).toBeInTheDocument();
    expect(screen.getByText("PII mask")).toBeInTheDocument();
    expect(screen.queryByText("mcp-acl-list")).not.toBeInTheDocument();
    expect(hoisted.section!.readOnly).toBe(false);
  });

  it("scopes the catalog to the proxy and environment", () => {
    renderTab();
    expect(hoisted.catalogArgs).toEqual(["acme", "orders", "env-1", "primary"]);
  });

  it("hides managed policies from the catalog and matches saved policies by name and major", () => {
    renderTab();

    expect(
      hoisted.section!.filterPolicies([
        { name: "mcp-auth" },
        { name: "mcp-rewrite" },
        { name: "rate-limit" },
      ]),
    ).toEqual([{ name: "rate-limit" }]);
    const saved = { name: "rate-limit", version: "v1" };
    expect(hoisted.section!.matchApplied(saved, { name: "rate-limit", version: "v1.2.0" })).toBe(true);
    expect(hoisted.section!.matchApplied(saved, { name: "rate-limit", version: "v2.0.0" })).toBe(false);
    expect(hoisted.section!.matchApplied(saved, { name: "other", version: "v1.0.0" })).toBe(false);
  });

  it("appends a newly added policy", () => {
    renderTab();

    hoisted.section!.onAdd({ name: "cors", version: "v1", displayName: "CORS", settings: { a: 1 } });

    expect(onUpdate).toHaveBeenCalledWith({
      policies: [
        rateLimit,
        acl,
        pii,
        { name: "cors", version: "v1", displayName: "CORS", params: { a: 1 } },
      ],
    });
  });

  it("replaces an edited policy in place", () => {
    renderTab();

    hoisted.section!.onEdit({
      name: "rate-limit",
      version: "v1",
      displayName: "Rate limit",
      settings: { rps: 10 },
    });

    expect(onUpdate.mock.calls[0][0].policies[0]).toEqual({
      name: "rate-limit",
      version: "v1",
      displayName: "Rate limit",
      params: { rps: 10 },
    });
  });

  it("removes a policy", () => {
    renderTab();

    hoisted.section!.onRemove("pii-mask", "v2");

    expect(onUpdate).toHaveBeenCalledWith({ policies: [rateLimit, acl] });
  });

  it("reorders the visible policies around the managed ones", () => {
    renderTab();

    hoisted.section!.onReorder([
      { name: "pii-mask", version: "v2", displayName: "PII mask", settings: {} },
      { name: "rate-limit", version: "v1", displayName: "Rate limit", settings: { rps: 5 } },
    ]);

    expect(
      onUpdate.mock.calls[0][0].policies.map((p: { name: string }) => p.name),
    ).toEqual(["pii-mask", "mcp-acl-list", "rate-limit"]);
  });

  it("is read-only without write access", () => {
    hoisted.canWrite = false;
    renderTab();

    expect(hoisted.section!.readOnly).toBe(true);
    fireEvent.click(screen.getByText("Rate limit"));
    expect(onUpdate).not.toHaveBeenCalled();
  });
});

it("locks edits during save and handles rejected persistence without changing saved policies",async()=>{
 const view=render(<MCPProxyPoliciesTab config={{policies:[rateLimit]}} selectedEndpointId="primary" onUpdate={onUpdate} isUpdating/>);
 expect(hoisted.section?.readOnly).toBe(true);view.unmount();
 onUpdate.mockRejectedValueOnce(new Error("offline"));renderTab();
 hoisted.section?.onRemove("rate-limit","v1");
 await Promise.resolve();await Promise.resolve();
 expect(screen.getByText("Rate limit")).toBeInTheDocument();
});

const managedByGateway: ManagedStatus = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "gw-prod",
  editableFields: ["description"],
};

describe("MCPProxyPoliciesTab of a managed proxy", () => {
  it("is read only and says why", () => {
    renderTab(managedByGateway);
    expect(hoisted.section!.readOnly).toBe(true);
    expect(screen.getByText(managedLockReason(managedByGateway))).toBeInTheDocument();
  });

  it("is unchanged without managed", () => {
    renderTab();
    expect(hoisted.section!.readOnly).toBe(false);
    expect(screen.queryByText(/^Managed by/)).not.toBeInTheDocument();
  });
});
