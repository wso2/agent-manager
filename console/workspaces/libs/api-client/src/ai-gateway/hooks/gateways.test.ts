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

import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/gateways", () => ({
  updateSelfHostedGateway: vi.fn(async () => ({})),
  // Only the status matters to these tests.
  gatewayFromDocument: vi.fn((doc?: { status?: { state?: string } }) => ({
    status: doc?.status?.state ?? "INACTIVE",
  })),
  gatewayEnvironment: vi.fn(),
  deleteGateway: vi.fn(async () => undefined),
  rotateGatewayToken: vi.fn(async () => ({})),
  revokeGatewayToken: vi.fn(async () => undefined),
  getGateway: vi.fn(),
}));
vi.mock("../../agent-runtime/apis/deployments", () => ({
  listEnvironments: vi.fn(async () => []),
}));

import { getGateway } from "../apis/gateways";
import { POLL_INTERVAL } from "../../shared/utils";
import {
  useGetGateway,
  useCreateSelfHostedGatewayToken,
  useDeleteGateway,
  useRevokeSelfHostedGatewayToken,
  useUpdateSelfHostedGateway,
} from "./gateways";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const params = { orgName: "o", gatewayId: "g", tokenId: "t" };

const SEEDED = {
  gateways: ["gateways", {}],
  gateway: ["gateway", {}],
  tokens: ["self-hosted-gateway-tokens", { orgName: "o", gatewayId: "g" }],
  otherTokens: ["self-hosted-gateway-tokens", { orgName: "o", gatewayId: "other" }],
} as const;

async function invalidatedAfter(
  useHook: () => { mutateAsync: (v: never) => Promise<unknown> },
  variables: unknown,
): Promise<string[]> {
  const result = {} as { current: ReturnType<typeof useHook> };
  const Probe = () => {
    result.current = useHook();
    return null;
  };
  const qc = new QueryClient();
  Object.values(SEEDED).forEach((key) => qc.setQueryData(key, {}));
  const root = createRoot(document.createElement("div"));
  await act(async () =>
    root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
  );
  await act(async () => { await result.current.mutateAsync(variables as never); });
  return Object.entries(SEEDED)
    .filter(([, key]) => qc.getQueryState(key)?.isInvalidated)
    .map(([name]) => name);
}

describe("self-hosted gateway mutations", () => {
  it("update invalidates the list and detail views, not tokens", async () => {
    expect(await invalidatedAfter(useUpdateSelfHostedGateway, { params, body: {} }))
      .toEqual(["gateways", "gateway"]);
  });

  it("delete invalidates the list and detail views, not tokens", async () => {
    expect(await invalidatedAfter(useDeleteGateway, params))
      .toEqual(["gateways", "gateway"]);
  });

  it("token create invalidates only that gateway's tokens", async () => {
    expect(await invalidatedAfter(useCreateSelfHostedGatewayToken, params)).toEqual(["tokens"]);
  });

  it("token revoke invalidates only that gateway's tokens", async () => {
    expect(await invalidatedAfter(useRevokeSelfHostedGatewayToken, params)).toEqual(["tokens"]);
  });
});

describe("useGetGateway pollUntilActive", () => {
  it.each([
    [true, "INACTIVE", POLL_INTERVAL, false],
    [true, "ACTIVE", false, true],
    [false, "INACTIVE", false, false],
  ] as const)(
    "poll=%s status=%s refetches at %s and refreshes the list: %s",
    async (poll, status, interval, refreshesList) => {
      vi.mocked(getGateway).mockResolvedValueOnce({ status: { state: status } } as never);
      const qc = new QueryClient();
      qc.setQueryData(["gateways", {}], {});
      const gwParams = { orgName: "o", gatewayId: "g" };
      const Probe = () => {
        useGetGateway(gwParams, { pollUntilActive: poll });
        return null;
      };
      const root = createRoot(document.createElement("div"));
      await act(async () =>
        root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
      );
      await act(async () => { await new Promise((r) => setTimeout(r, 20)); });

      const query = qc.getQueryCache().find({ queryKey: ["gateway", gwParams] })!;
      const refetchInterval = query.observers[0].options.refetchInterval;
      expect(
        typeof refetchInterval === "function" ? refetchInterval(query) : refetchInterval,
      ).toBe(interval);
      expect(qc.getQueryState(["gateways", {}])?.isInvalidated).toBe(refreshesList);
      act(() => root.unmount());
    },
  );
});
