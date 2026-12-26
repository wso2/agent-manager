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
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter, Route, Routes } from "react-router-dom";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useJudgeConnection: vi.fn(),
  useSetJudgeConnection: vi.fn(),
}));

import { useJudgeConnection, useSetJudgeConnection } from "@agent-management-platform/api-client";
import { JudgeConnectionDrawer } from "./JudgeConnectionDrawer";

const save = vi.fn();
const STORED = {
  baseUrl: "http://gateway.example/judge",
  model: "gpt-4o-mini",
  apiKeyHeader: "api-key",
  hasApiKey: true,
  updatedBy: "admin",
  updatedAt: "2026-12-01T00:00:00Z",
};

function mockConnection(data: typeof STORED | null) {
  vi.mocked(useJudgeConnection).mockReturnValue({
    data,
    isLoading: false,
    error: null,
  } as unknown as ReturnType<typeof useJudgeConnection>);
}

const renderDrawer = () =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={["/org/default/evaluators"]}>
        <Routes>
          <Route
            path="/org/:orgId/evaluators"
            element={<JudgeConnectionDrawer open onClose={vi.fn()} />}
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

const field = (id: string) => document.getElementById(id) as HTMLInputElement;
const saveButton = () => screen.getByRole("button", { name: "Save" });

describe("JudgeConnectionDrawer", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(useSetJudgeConnection).mockReturnValue({
      mutate: save,
      isPending: false,
      error: null,
      reset: vi.fn(),
    } as unknown as ReturnType<typeof useSetJudgeConnection>);
  });

  it("fills the address and model but never the key", () => {
    mockConnection(STORED);
    renderDrawer();
    expect(field("judgeBaseUrl").value).toBe(STORED.baseUrl);
    expect(field("judgeModel").value).toBe(STORED.model);
    expect(field("judgeApiKey").value).toBe("");
    expect(field("judgeApiKey").type).toBe("password");
    expect(screen.getByText("API key (optional)")).toBeInTheDocument();
    expect(vi.mocked(useJudgeConnection)).toHaveBeenCalledWith("default", true);
  });

  it("names both an LLM provider's address and an AI Gateway proxy", () => {
    mockConnection(null);
    renderDrawer();
    expect(screen.getByText(/an LLM provider's own, or\s+an AI Gateway proxy/)).toBeInTheDocument();
    expect(screen.getByText(/api\.anthropic\.com, or an AI Gateway proxy URL/)).toBeInTheDocument();
    expect(screen.getByText(/x-api-key for Anthropic\. Empty for an AI/)).toBeInTheDocument();
    expect(field("judgeApiKey").placeholder).toBe("The provider's or the proxy's API key");
  });

  it("saves with no key when the field is left empty, so the stored key is kept", () => {
    mockConnection(STORED);
    renderDrawer();
    fireEvent.change(field("judgeModel"), { target: { value: "gpt-4o" } });
    fireEvent.click(saveButton());
    expect(save).toHaveBeenCalledTimes(1);
    // The body as sent: an unset key is left out of the JSON.
    expect(JSON.parse(JSON.stringify(save.mock.calls[0][0]))).toEqual({
      baseUrl: STORED.baseUrl,
      model: "gpt-4o",
      apiKeyHeader: "api-key",
    });
  });

  it("sends a new key when one is typed", () => {
    mockConnection(STORED);
    renderDrawer();
    fireEvent.change(field("judgeApiKey"), { target: { value: "new-key" } });
    fireEvent.click(saveButton());
    expect(save.mock.calls[0][0]).toMatchObject({ apiKey: "new-key" });
  });

  it("needs a key when the address's scheme, host or port changes", () => {
    mockConnection(STORED);
    renderDrawer();
    fireEvent.change(field("judgeBaseUrl"), { target: { value: "https://gateway.example/judge" } });
    expect(saveButton()).toBeDisabled();
    expect(screen.getByText(/scheme, host or port changed/)).toBeInTheDocument();
    fireEvent.change(field("judgeApiKey"), { target: { value: "new-key" } });
    expect(saveButton()).toBeEnabled();
  });

  it("keeps the key optional for another path on the same host, or an address that does not parse", () => {
    mockConnection(STORED);
    renderDrawer();
    fireEvent.change(field("judgeBaseUrl"), { target: { value: "HTTP://Gateway.example:80/other" } });
    expect(saveButton()).toBeEnabled();
    fireEvent.change(field("judgeBaseUrl"), { target: { value: "not an address" } });
    expect(saveButton()).toBeEnabled();
  });

  it("shows a failed save in the drawer", () => {
    mockConnection(STORED);
    vi.mocked(useSetJudgeConnection).mockReturnValue({
      mutate: save,
      isPending: false,
      error: new Error("apiKey is required when the address's scheme, host or port changes"),
      reset: vi.fn(),
    } as unknown as ReturnType<typeof useSetJudgeConnection>);
    renderDrawer();
    expect(screen.getByRole("alert")).toHaveTextContent("apiKey is required");
  });

  it("needs a key before the first save", () => {
    mockConnection(null);
    renderDrawer();
    fireEvent.change(field("judgeBaseUrl"), { target: { value: STORED.baseUrl } });
    fireEvent.change(field("judgeModel"), { target: { value: STORED.model } });
    expect(saveButton()).toBeDisabled();
    fireEvent.change(field("judgeApiKey"), { target: { value: "first-key" } });
    expect(saveButton()).toBeEnabled();
  });
});
