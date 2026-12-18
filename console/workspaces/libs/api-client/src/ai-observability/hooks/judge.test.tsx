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

import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  invalidatedKeys,
  renderHook,
  seed,
  testQueryClient,
  waitFor,
  type RenderedHook,
} from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({ getToken: async () => "tok" }));
const api = vi.hoisted(() => ({ getJudgeConnection: vi.fn(), setJudgeConnection: vi.fn() }));
const pushSnackBar = vi.hoisted(() => vi.fn());

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../apis/judge", () => api);

import { useJudgeConnection, useSetJudgeConnection } from "./judge";

const CONNECTION = {
  baseUrl: "http://gateway.example/judge",
  model: "gpt-4o-mini",
  apiKeyHeader: "api-key",
  hasApiKey: true,
  updatedBy: "admin",
  updatedAt: "2026-12-01T00:00:00Z",
};

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.clearAllMocks();
});

describe("useJudgeConnection", () => {
  it("reads the connection when enabled", async () => {
    api.getJudgeConnection.mockResolvedValue(CONNECTION);
    const r = await renderHook(() => useJudgeConnection("default"));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(r.result.current.data).toEqual(CONNECTION);
    expect(api.getJudgeConnection).toHaveBeenCalledWith(ui.getToken);
  });

  it("asks nothing while disabled, as for a user who may not manage it", async () => {
    rendered = await renderHook(() => useJudgeConnection("default", false));
    expect(api.getJudgeConnection).not.toHaveBeenCalled();
  });

  it("asks nothing before the organization is known", async () => {
    rendered = await renderHook(() => useJudgeConnection(undefined));
    expect(api.getJudgeConnection).not.toHaveBeenCalled();
  });
});

describe("useSetJudgeConnection", () => {
  it("saves the body and refreshes the connection", async () => {
    api.setJudgeConnection.mockResolvedValue(CONNECTION);
    const client = testQueryClient();
    seed(client, [["judge-connection", "default"]]);
    const r = await renderHook(() => useSetJudgeConnection(), { client });
    rendered = r;
    const body = { baseUrl: CONNECTION.baseUrl, model: CONNECTION.model };
    await act(async () => {
      await r.result.current.mutateAsync(body);
    });
    expect(api.setJudgeConnection).toHaveBeenCalledWith(body, ui.getToken);
    expect(invalidatedKeys(client, [["judge-connection", "default"]])).toEqual([
      ["judge-connection", "default"],
    ]);
  });

  it("shows no notification for a failed save, which the drawer shows", async () => {
    api.setJudgeConnection.mockRejectedValue(new Error("apiKey is required"));
    const r = await renderHook(() => useSetJudgeConnection());
    rendered = r;
    await act(async () => {
      await r.result.current
        .mutateAsync({ baseUrl: "https://other.example/judge", model: CONNECTION.model })
        .catch(() => undefined);
    });
    await waitFor(() => r.result.current.isError);
    expect(pushSnackBar).not.toHaveBeenCalled();
  });
});
