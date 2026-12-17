/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import React from "react";
import { render, screen, fireEvent, waitFor, within } from "@testing-library/react";
import { describe, it, expect, vi, beforeEach } from "vitest";
import {
  useGetAgent,
  useGetAgentConfigurations,
  useGetAgentEndpoints,
  useTestAgentAPIKey,
} from "@agent-management-platform/api-client";
import { AgentChat } from "./AgentChat";

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: vi.fn(),
  useGetAgentEndpoints: vi.fn(),
  useTestAgentAPIKey: vi.fn(),
  useGetAgentConfigurations: vi.fn(),
  useTrack: () => ({ track: vi.fn() }),
  ConsoleAction: { TestInvoke: "test-invoke" },
}));

const pushSnackBar = vi.fn();

// The confirmation dialog lives in the app shell; here a confirmation is accepted at once.
const addConfirmation = vi.fn((confirmation: { onConfirm: () => void }) =>
  confirmation.onConfirm(),
);
vi.mock("@agent-management-platform/shared-component", () => ({
  useConfirmationDialog: () => ({ addConfirmation }),
  formatRelativeTime: () => "Just now",
  copyToClipboard: vi.fn().mockResolvedValue(true),
}));

vi.mock("@agent-management-platform/views", () => ({
  FadeIn: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  MarkdownView: ({ content }: { content: string }) => <div>{content}</div>,
  useSnackBar: () => ({ pushSnackBar }),
}));

vi.mock("react-router-dom", async (importOriginal) => {
  const actual = await importOriginal<typeof import("react-router-dom")>();
  return {
    ...actual,
    useParams: () => ({
      agentId: "agent-1",
      orgId: "org-1",
      projectId: "proj-1",
      envId: "env-1",
    }),
  };
});

function mockHooks() {
  // The environment's own security settings: none, so no test key is needed.
  vi.mocked(useGetAgentConfigurations).mockReturnValue({
    data: { enableApiKeySecurity: false, enableOAuthSecurity: false },
  } as unknown as ReturnType<typeof useGetAgentConfigurations>);

  vi.mocked(useGetAgentEndpoints).mockReturnValue({
    data: { dev: { url: "https://agent.example.test" } },
    isLoading: false,
  } as unknown as ReturnType<typeof useGetAgentEndpoints>);

  vi.mocked(useGetAgent).mockReturnValue({
    data: {
      displayName: "Test Agent",
      configurations: {
        enableApiKeySecurity: false,
        enableOAuthSecurity: false,
      },
    },
  } as ReturnType<typeof useGetAgent>);

  vi.mocked(useTestAgentAPIKey).mockReturnValue({
    data: undefined,
    isLoading: false,
    error: null,
    refetch: vi.fn(),
  } as unknown as ReturnType<typeof useTestAgentAPIKey>);
}

function enableApiKeySecurity() {
  vi.mocked(useGetAgentConfigurations).mockReturnValue({
    data: { enableApiKeySecurity: true, enableOAuthSecurity: false },
  } as unknown as ReturnType<typeof useGetAgentConfigurations>);

  vi.mocked(useTestAgentAPIKey).mockReturnValue({
    data: { apiKey: "test-key", gatewayConnected: true },
    isLoading: false,
    error: null,
    refetch: vi.fn(),
  } as unknown as ReturnType<typeof useTestAgentAPIKey>);
}

async function sendMessage(text: string) {
  const input = await screen.findByPlaceholderText("Type your message...");
  fireEvent.change(input, { target: { value: text } });
  const sendButton = screen.getByRole("button", { name: /send/i });
  fireEvent.click(sendButton);
}

describe("AgentChat", () => {
  beforeEach(() => {
    mockHooks();
    pushSnackBar.mockClear();
    addConfirmation.mockClear();
    window.sessionStorage.clear();
  });

  it("renders the assistant reply from a buffered JSON response", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ response: "Hello from agent" }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
      ),
    );

    render(<AgentChat />);
    await sendMessage("Hi");

    await waitFor(() =>
      expect(screen.getByText("Hello from agent")).toBeInTheDocument(),
    );
  });

  it("renders and accumulates the assistant reply as SSE chunks stream in", async () => {
    const encoder = new TextEncoder();
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const stream = new ReadableStream<Uint8Array>({
      start(c) {
        controller = c;
      },
    });

    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(stream, {
          status: 200,
          headers: { "content-type": "text/event-stream" },
        }),
      ),
    );

    render(<AgentChat />);
    await sendMessage("Hi");

    await waitFor(() =>
      expect(screen.getByRole("button", { name: /stop/i })).toBeInTheDocument(),
    );

    controller.enqueue(
      encoder.encode(
        'data: {"node":"answer","content":[{"type":"text","text":"Hel"}]}\n\n',
      ),
    );
    await waitFor(() => expect(screen.getByText("Hel")).toBeInTheDocument());

    controller.enqueue(
      encoder.encode(
        'data: {"node":"answer","content":[{"type":"text","text":"lo"}]}\n\n',
      ),
    );
    await waitFor(() => expect(screen.getByText("Hello")).toBeInTheDocument());

    controller.close();
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: /stop/i })).not.toBeInTheDocument(),
    );
  });

  it("aborts the stream and keeps the partial reply when Stop is clicked", async () => {
    const encoder = new TextEncoder();
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const stream = new ReadableStream<Uint8Array>({
      start(c) {
        controller = c;
      },
    });

    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
        init?.signal?.addEventListener("abort", () => {
          controller.error(new DOMException("Aborted", "AbortError"));
        });
        return Promise.resolve(
          new Response(stream, {
            status: 200,
            headers: { "content-type": "text/event-stream" },
          }),
        );
      }),
    );

    render(<AgentChat />);
    await sendMessage("Hi");

    await waitFor(() =>
      expect(screen.getByRole("button", { name: /stop/i })).toBeInTheDocument(),
    );

    controller.enqueue(
      encoder.encode(
        'data: {"node":"answer","content":[{"type":"text","text":"Partial"}]}\n\n',
      ),
    );
    await waitFor(() => expect(screen.getByText("Partial")).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: /stop/i }));

    await waitFor(() =>
      expect(screen.queryByRole("button", { name: /stop/i })).not.toBeInTheDocument(),
    );
    expect(screen.getByText("Partial")).toBeInTheDocument();
    // Stopping is not an error. (The "saved temporarily" notice is also an alert.)
    expect(screen.queryByText(/Request failed/)).not.toBeInTheDocument();
  });

  it("shows a hint and no crash when a buffered JSON response is missing `response`", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ unexpected: "shape" }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
      ),
    );

    render(<AgentChat />);
    await sendMessage("Hi");

    await waitFor(() =>
      expect(screen.getByText(/Expected JSON body/i)).toBeInTheDocument(),
    );
    expect(pushSnackBar).toHaveBeenCalledWith(
      expect.objectContaining({ type: "info", message: expect.stringContaining("Response didn't match") }),
    );
  });

  it("shows a hint when the stream ends without a recognized answer chunk", async () => {
    const encoder = new TextEncoder();
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const stream = new ReadableStream<Uint8Array>({
      start(c) {
        controller = c;
      },
    });

    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(stream, {
          status: 200,
          headers: { "content-type": "text/event-stream" },
        }),
      ),
    );

    render(<AgentChat />);
    await sendMessage("Hi");

    await waitFor(() =>
      expect(screen.getByRole("button", { name: /stop/i })).toBeInTheDocument(),
    );

    controller.enqueue(encoder.encode('data: {"unexpected":"shape"}\n\n'));
    controller.close();

    await waitFor(() =>
      expect(screen.getByText(/Expected an SSE data:/i)).toBeInTheDocument(),
    );
    expect(pushSnackBar).toHaveBeenCalledWith(
      expect.objectContaining({ type: "info", message: expect.stringContaining("Streamed response didn't match") }),
    );
  });

  it("shows a failed request once, as an error in the conversation", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ detail: "Incorrect API key provided" }), {
          status: 500,
          headers: { "content-type": "application/json" },
        }),
      ),
    );

    render(<AgentChat />);
    await sendMessage("Hi");

    // The error block, not the "saved temporarily" notice, which is an alert too.
    const title = await screen.findByText("Request failed (500)");
    const alert = title.closest('[role="alert"]');
    expect(alert).toHaveTextContent("Request failed (500)");
    expect(alert).toHaveTextContent("Incorrect API key provided");
    expect(screen.getAllByText(/Incorrect API key provided/)).toHaveLength(1);
  });

  it("keeps conversations for the session, each on its own", async () => {
    const reply = (text: string) =>
      new Response(JSON.stringify({ response: text }), {
        status: 200,
        headers: { "content-type": "application/json" },
      });
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(reply("First reply"))
      .mockResolvedValueOnce(reply("Second reply"));
    vi.stubGlobal("fetch", fetchMock);

    const first = render(<AgentChat />);
    await sendMessage("Reset my password");
    await waitFor(() => expect(screen.getByText("First reply")).toBeInTheDocument());

    // A new chat starts empty, with its own session id for the agent.
    fireEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(screen.queryByText("First reply")).not.toBeInTheDocument();
    await sendMessage("Order a laptop");
    await waitFor(() => expect(screen.getByText("Second reply")).toBeInTheDocument());
    const sessionIds = fetchMock.mock.calls.map(([, init]) => JSON.parse(init.body).session_id);
    expect(sessionIds[0]).not.toBe(sessionIds[1]);
    first.unmount();

    // Coming back to the page: the same agent and environment get them back, with the
    // one that was open still open.
    render(<AgentChat />);
    expect(screen.getByText("Second reply")).toBeInTheDocument();
    const list = screen.getByRole("navigation", { name: "Conversations" });
    fireEvent.click(within(list).getByText("Reset my password"));
    expect(screen.getByText("First reply")).toBeInTheDocument();
    expect(screen.queryByText("Second reply")).not.toBeInTheDocument();

    // Deleting the open one opens the other; deleting the last leaves nothing stored.
    fireEvent.click(screen.getByRole("button", { name: "Delete chat: Reset my password" }));
    expect(screen.getByText("Second reply")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Delete chat: Order a laptop" }));
    expect(screen.queryByText("Second reply")).not.toBeInTheDocument();
    expect(window.sessionStorage.length).toBe(0);
  });

  it("clears every chat after a confirmation", async () => {
    const reply = (text: string) =>
      new Response(JSON.stringify({ response: text }), {
        status: 200,
        headers: { "content-type": "application/json" },
      });
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValueOnce(reply("First reply")).mockResolvedValueOnce(reply("Second reply")),
    );

    render(<AgentChat />);
    await sendMessage("Reset my password");
    await waitFor(() => expect(screen.getByText("First reply")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "New chat" }));
    await sendMessage("Order a laptop");
    await waitFor(() => expect(screen.getByText("Second reply")).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));

    expect(addConfirmation).toHaveBeenCalledWith(
      expect.objectContaining({ title: "Clear all chats?", confirmButtonText: "Clear all" }),
    );
    expect(screen.queryByText("Second reply")).not.toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Conversations" })).not.toBeInTheDocument();
    expect(screen.getByText("Start a conversation")).toBeInTheDocument();
    expect(window.sessionStorage.length).toBe(0);
  });

  it("says once when the browser refuses to save the chat", async () => {
    const reply = () =>
      new Response(JSON.stringify({ response: "Hello from agent" }), {
        status: 200,
        headers: { "content-type": "application/json" },
      });
    vi.stubGlobal("fetch", vi.fn().mockImplementation(() => Promise.resolve(reply())));
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });

    try {
      render(<AgentChat />);
      await sendMessage("Hi");
      await waitFor(() => expect(screen.getByText("Hello from agent")).toBeInTheDocument());
      await sendMessage("Again");
      await waitFor(() => expect(screen.getAllByText("Hello from agent")).toHaveLength(2));

      // The chat still works, and the warning is not repeated for every message.
      const warnings = pushSnackBar.mock.calls.filter(([snack]) =>
        String(snack.message).startsWith("Couldn't save this chat"),
      );
      expect(warnings).toHaveLength(1);
    } finally {
      setItem.mockRestore();
    }
  });

  it("says chats are saved temporarily, until the notice is closed", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ response: "Hello from agent" }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
      ),
    );
    const notice = /Chat history is stored temporarily in this browser tab/;

    const first = render(<AgentChat />);
    // Nothing is saved before the first message, so nothing to say yet.
    expect(screen.queryByText(notice)).not.toBeInTheDocument();
    await sendMessage("Hi");
    await waitFor(() => expect(screen.getByText(notice)).toBeVisible());

    fireEvent.click(screen.getByRole("button", { name: /close/i }));
    await waitFor(() => expect(screen.queryByText(notice)).not.toBeVisible());
    first.unmount();

    // Closed for this browser tab: it does not come back with the page.
    render(<AgentChat />);
    expect(screen.getByText("Hello from agent")).toBeInTheDocument();
    expect(screen.queryByText(notice)).not.toBeVisible();
  });

  it("does not blame the test key when the request is blocked before reaching the agent", async () => {
    enableApiKeySecurity();
    const fetchMock = vi
      .fn()
      .mockRejectedValue(new TypeError("Failed to fetch"));
    vi.stubGlobal("fetch", fetchMock);

    render(<AgentChat />);
    await sendMessage("Hi");

    // One retry, then a neutral message: an opaque failure can be a block
    // in front of the gateway, not a bad key.
    await waitFor(
      () =>
        expect(
          screen.getByText(/could not reach the agent/i),
        ).toBeInTheDocument(),
      { timeout: 5000 },
    );
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(screen.queryByText(/may not be active/i)).not.toBeInTheDocument();
    expect(screen.getByPlaceholderText("Type your message...")).toHaveValue(
      "Hi",
    );
  }, 10000);

  it("still blames the test key when the gateway answers 401", async () => {
    enableApiKeySecurity();
    const fetchMock = vi.fn().mockImplementation(() =>
      Promise.resolve(
        new Response(JSON.stringify({ detail: "Unauthorized" }), {
          status: 401,
          headers: { "content-type": "application/json" },
        }),
      ),
    );
    vi.stubGlobal("fetch", fetchMock);

    render(<AgentChat />);
    await sendMessage("Hi");

    await waitFor(
      () =>
        expect(screen.getByText(/may not be active/i)).toBeInTheDocument(),
      { timeout: 5000 },
    );
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(
      screen.queryByText(/could not reach the agent/i),
    ).not.toBeInTheDocument();
    expect(screen.getByPlaceholderText("Type your message...")).toHaveValue(
      "Hi",
    );
  }, 10000);
});
