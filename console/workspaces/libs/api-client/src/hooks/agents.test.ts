/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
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
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("./telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis", () => ({ deleteAgent: vi.fn(async () => undefined) }));

import { deleteAgent } from "../apis";
import { useDeleteAgent } from "./agents";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let unmount: (() => void) | undefined;
afterEach(() => unmount?.());

async function mountDelete() {
  const result = {} as { current: ReturnType<typeof useDeleteAgent> };
  const Probe = () => {
    result.current = useDeleteAgent();
    return null;
  };
  const qc = new QueryClient();
  const root = createRoot(document.createElement("div"));
  await act(async () =>
    root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))));
  unmount = () => act(() => root.unmount());
  return { result, qc };
}

// The lists the delete refreshes: Agent Registry's unmanaged list, the Discovery counts, the
// project and org agent lists, and Agent Registry's managed list.
const keys = [
  ["shadow-agents", "findings", "acme", "agent-registry"],
  ["shadow-agents", "summary", "acme"],
  ["agents", { orgName: "acme", projName: "p" }],
  ["org-agents", { orgName: "acme" }],
  ["agent-registry", { orgName: "acme" }],
];

describe("useDeleteAgent", () => {
  it("refreshes the agent lists and Shadow Agent Discovery after a delete", async () => {
    const { result, qc } = await mountDelete();
    for (const key of keys) qc.setQueryData(key, {});

    await act(async () => {
      await result.current.mutateAsync({ orgName: "acme", projName: "p", agentName: "a" });
    });

    for (const key of keys) {
      expect(qc.getQueryState(key)?.isInvalidated).toBe(true);
    }
  });

  it("refreshes them when the delete fails, since it may have removed the link first", async () => {
    vi.mocked(deleteAgent).mockRejectedValueOnce(new Error("artifact cleanup failed"));
    const { result, qc } = await mountDelete();
    for (const key of keys) qc.setQueryData(key, {});

    await act(async () => {
      await expect(
        result.current.mutateAsync({ orgName: "acme", projName: "p", agentName: "a" }),
      ).rejects.toThrow("artifact cleanup failed");
    });

    for (const key of keys) {
      expect(qc.getQueryState(key)?.isInvalidated).toBe(true);
    }
  });
});
