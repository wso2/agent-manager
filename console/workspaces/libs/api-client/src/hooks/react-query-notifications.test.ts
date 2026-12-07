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
import { beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const { pushSnackBar, logout } = vi.hoisted(() => ({ pushSnackBar: vi.fn(), logout: vi.fn() }));
vi.mock("@agent-management-platform/views", () => ({ useSnackBar: () => ({ pushSnackBar }) }));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout }),
}));
vi.mock("./telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));

import { useApiMutation } from "./react-query-notifications";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** Runs one mutation that fails with `error` and waits for it to settle. */
async function failMutation(error: unknown, showError: boolean) {
  const result = {} as { current: ReturnType<typeof useApiMutation<void, unknown, void>> };
  const Probe = () => {
    result.current = useApiMutation<void, unknown, void>({
      showError,
      mutationFn: () => Promise.reject(error),
    });
    return null;
  };
  const root = createRoot(document.createElement("div"));
  await act(async () =>
    root.render(
      createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Probe)),
    ),
  );
  await act(async () => {
    await result.current.mutateAsync().catch(() => undefined);
  });
  await act(async () => root.unmount());
}

const sessionExpired = { code: "SPA-AUTH_CLIENT-VM-IV02" };

describe("useApiMutation errors", () => {
  beforeEach(() => {
    pushSnackBar.mockClear();
    logout.mockClear();
  });

  it("logs out on an expired session even when showError is off", async () => {
    await failMutation(sessionExpired, false);
    expect(logout).toHaveBeenCalledTimes(1);
    expect(pushSnackBar).not.toHaveBeenCalled();
  });

  it("logs out on an expired session without a notice when showError is on", async () => {
    await failMutation(sessionExpired, true);
    expect(logout).toHaveBeenCalledTimes(1);
    expect(pushSnackBar).not.toHaveBeenCalled();
  });

  it("shows other errors only when showError is on", async () => {
    const serverError = Object.assign(new Error("boom"), { status: 500 });
    await failMutation(serverError, false);
    expect(pushSnackBar).not.toHaveBeenCalled();
    await failMutation(serverError, true);
    expect(pushSnackBar).toHaveBeenCalledTimes(1);
    expect(logout).not.toHaveBeenCalled();
  });
});
