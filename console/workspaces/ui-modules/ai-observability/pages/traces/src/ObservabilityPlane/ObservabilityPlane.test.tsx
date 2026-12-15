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
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import type { ConfirmationEvent } from "@agent-management-platform/shared-component";

type Query = {
  data: unknown;
  isLoading: boolean;
  isFetching: boolean;
  isError: boolean;
  error: unknown;
  refetch: ReturnType<typeof vi.fn>;
};
type Callbacks = { onSuccess?: (answer: unknown) => void; onError?: (err: unknown) => void };
type Mutation = { mutate: ReturnType<typeof vi.fn>; isPending: boolean };

const state = vi.hoisted(() => ({
  setup: undefined as unknown as Query,
  plane: undefined as unknown as Query,
  planeCalls: [] as [boolean, number | undefined][],
  connect: undefined as unknown as Mutation,
  rotate: undefined as unknown as Mutation,
  disconnect: undefined as unknown as Mutation,
  confirmations: [] as ConfirmationEvent[],
  copied: [] as string[],
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  extractServerErrorMessage: (
    await orig<typeof import("@agent-management-platform/api-client")>()
  ).extractServerErrorMessage,
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useAgentSetup: () => state.setup,
  useObservabilityPlane: (enabled: boolean, pollMs?: number) => {
    state.planeCalls.push([enabled, pollMs]);
    if (enabled) return state.plane;
    return { data: undefined, isLoading: false, isFetching: false, isError: false, error: null };
  },
  useConnectObservabilityPlane: () => state.connect,
  useRotateObservabilityPlaneCredential: () => state.rotate,
  useDisconnectObservabilityPlane: () => state.disconnect,
}));

vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({
    addConfirmation: (event: ConfirmationEvent) => state.confirmations.push(event),
  }),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
  copyToClipboard: (text: string) => {
    state.copied.push(text);
    return Promise.resolve(true);
  },
}));

import { ObservabilityPlane } from "./ObservabilityPlane";
import { SLOW_AFTER_MS } from "./subComponents/ConnectPlane";

const PLANE_PATH = "/org/o/observability-plane";
const CONNECT_PATH = `${PLANE_PATH}/connect`;
// Made at run time: no credential-shaped literal in the repository.
const CREDENTIAL = `test-${crypto.randomUUID()}`;

const SHARED = {
  plane: "shared",
  otlpEndpoint: "https://otel.shared.example.com",
  gatewayOtlpEndpoint: "https://gw-otel.shared.example.com:4319",
  queryUrl: "https://traces.shared.example.com",
};
const OWN_ADDRESSES = {
  otlpEndpoint: "https://otel.acme.example.com",
  gatewayOtlpEndpoint: "https://gw-otel.acme.example.com:4319",
  queryUrl: "https://traces.acme.example.com",
};
const OWN = { plane: "own", ...OWN_ADDRESSES, sharedQueryUrl: SHARED.queryUrl };

const query = (data: unknown, extra: Partial<Query> = {}): Query => ({
  data,
  isLoading: false,
  isFetching: false,
  isError: false,
  error: null,
  refetch: vi.fn(),
  ...extra,
});
const mutation = (): Mutation => ({ mutate: vi.fn(), isPending: false });
// What httpGET throws for a status that isn't OK.
const httpError = (status: number) =>
  Object.assign(new Error(`HTTP error! status: ${status}`), { status });
// What a POST or DELETE throws when the API answers with a message.
const apiError = (status: number, message: string) =>
  Object.assign(new Error(message), { status, body: { message } });

const ownPlane = (extra: Record<string, unknown> = {}) => ({
  ...OWN_ADDRESSES,
  credentialId: "cred-id",
  connectedBy: "alice",
  connectedAt: new Date(Date.now() - 3_600_000).toISOString(),
  connected: true,
  lastSeenAt: new Date(Date.now() - 20_000).toISOString(),
  ...extra,
});

function Where() {
  return <div data-testid="where">{useLocation().pathname}</div>;
}

const tree = (canManage: boolean, path: string) => (
  <FeatureManagementProvider featureAccess={{ observability_plane_manage: canManage }}>
    <MemoryRouter
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      initialEntries={[path]}
    >
      <Routes>
        <Route path="/org/:orgId/observability-plane/*" element={<ObservabilityPlane />} />
      </Routes>
      <Where />
    </MemoryRouter>
  </FeatureManagementProvider>
);

const renderPage = (canManage = true, path = PLANE_PATH) => render(tree(canManage, path));

const where = () => screen.getByTestId("where").textContent;
const field = (name: string) => screen.getByRole("textbox", { name });
const type = (name: string, value: string) => fireEvent.change(field(name), { target: { value } });

const fillAddresses = () => {
  type("Agents send spans to", ` ${OWN_ADDRESSES.otlpEndpoint}/ `);
  type("AI gateways send spans to", OWN_ADDRESSES.gatewayOtlpEndpoint);
  type("The console reads traces from", `${OWN_ADDRESSES.queryUrl}/`);
};

// Connect answers with the credential; the setup then names the organization's own plane.
const connectSucceeds = () =>
  state.connect.mutate.mockImplementation((_body: unknown, cb: Callbacks) => {
    state.setup = query(OWN);
    const plane = ownPlane({ connected: false, lastSeenAt: undefined });
    cb.onSuccess?.({ plane, credential: CREDENTIAL });
  });

const lastConfirmation = () => state.confirmations[state.confirmations.length - 1];

beforeEach(() => {
  state.setup = query(SHARED);
  state.plane = query(undefined);
  state.planeCalls = [];
  state.connect = mutation();
  state.rotate = mutation();
  state.disconnect = mutation();
  state.confirmations = [];
  state.copied = [];
});

afterEach(() => {
  vi.useRealTimers();
  localStorage.clear();
  sessionStorage.clear();
});

describe("ObservabilityPlane: not connected", () => {
  it("shows an admin the shared plane's addresses and one action, connect your own", () => {
    renderPage();

    expect(screen.getByText("Your organization uses the shared plane")).toBeInTheDocument();
    expect(screen.getByText(SHARED.otlpEndpoint)).toBeInTheDocument();
    expect(screen.getByText(SHARED.gatewayOtlpEndpoint)).toBeInTheDocument();
    expect(screen.getByText(SHARED.queryUrl)).toBeInTheDocument();
    expect(screen.getByText(/each agent needs the new address and a new span key/))
      .toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Make a new credential" })).not.toBeInTheDocument();
    expect(state.planeCalls.every(([enabled]) => !enabled)).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: "Connect your own plane" }));
    expect(where()).toBe(CONNECT_PATH);
    expect(screen.getByText("Connect your own observability plane")).toBeInTheDocument();
  });

  it("shows a user without the permission which plane is used, with no action", () => {
    renderPage(false);

    expect(screen.getByText("Your organization uses the shared plane")).toBeInTheDocument();
    expect(screen.getByText(SHARED.otlpEndpoint)).toBeInTheDocument();
    expect(screen.getByText(/Only an admin of your organization can change it/))
      .toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("sends a user without the permission from the connect page back to the plane", () => {
    renderPage(false, CONNECT_PATH);
    expect(where()).toBe(PLANE_PATH);
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  });

  it("shows a user without the permission the organization's own plane, read-only", () => {
    state.setup = query(OWN);
    renderPage(false);

    expect(screen.getByText("Your organization uses its own plane")).toBeInTheDocument();
    expect(screen.getByText(OWN.queryUrl)).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(state.planeCalls.every(([enabled]) => !enabled)).toBe(true);
  });

  it("shows a spinner while loading, and an error with a retry when the setup can't be read", () => {
    state.setup = query(undefined, { isLoading: true });
    const { rerender } = renderPage();
    expect(screen.getByRole("progressbar", { name: "Loading observability plane" })).toBeInTheDocument();

    state.setup = query(undefined, { isError: true, error: httpError(503) });
    rerender(tree(true, PLANE_PATH));
    expect(screen.getByText("Couldn't load the observability plane")).toBeInTheDocument();
    expect(screen.getByText("Agent Manager didn't answer. Try again in a moment.")).toBeInTheDocument();
    expect(screen.queryByText(/HTTP error/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(state.setup.refetch).toHaveBeenCalled();
  });
});

describe("ObservabilityPlane: connect", () => {
  it("connects in three steps: addresses, the credential once, then Connected by itself", () => {
    connectSucceeds();
    state.plane = query(ownPlane({ connected: false, lastSeenAt: undefined }));
    const { rerender } = renderPage(true, CONNECT_PATH);

    expect(screen.getByText("Your plane's addresses")).toBeInTheDocument();
    expect(screen.queryByText("Start your plane with its credential")).not.toBeInTheDocument();
    fillAddresses();
    fireEvent.click(screen.getByRole("button", { name: "Connect plane" }));

    expect(state.connect.mutate).toHaveBeenCalledWith(OWN_ADDRESSES, expect.anything());
    expect(where()).toBe(CONNECT_PATH);
    // Step 2: the credential, once, with the .env line and the start command.
    expect(screen.getByText(CREDENTIAL)).toBeInTheDocument();
    expect(screen.getByText(/It is shown only once/)).toBeInTheDocument();
    expect(screen.getByText("OBSERVABILITY_QUERY_CREDENTIAL=<the credential above>")).toBeInTheDocument();
    expect(screen.getByText("docker compose up -d --wait")).toBeInTheDocument();
    expect(screen.getByText(/^query\.core-host: \S+ clickhouse\.url: /)).toBeInTheDocument();
    // Sign-in through an identity provider needs its issuer and audiences on the plane too.
    expect(screen.getByText(/auth\.mode: idp/)).toBeInTheDocument();
    expect(
      screen.getByText(/^query\.key-manager-issuer: .+ query\.key-manager-audience: /),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Copy credential" }));
    fireEvent.click(screen.getByRole("button", { name: "Copy .env line" }));
    expect(state.copied).toEqual([CREDENTIAL, `OBSERVABILITY_QUERY_CREDENTIAL=${CREDENTIAL}`]);
    expect(field("Agents send spans to")).toBeDisabled();
    // Step 3: waits, reading the plane every few seconds.
    expect(screen.getByText(/Waiting for your plane to call Agent Manager/)).toBeInTheDocument();
    expect(state.planeCalls).toContainEqual([true, 3000]);

    state.plane = query(ownPlane());
    rerender(tree(true, CONNECT_PATH));
    expect(screen.getByText("Connected. Your plane called Agent Manager.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(where()).toBe(PLANE_PATH);
    expect(screen.getByText("Your organization uses its own plane")).toBeInTheDocument();
    expect(screen.queryByText(CREDENTIAL)).not.toBeInTheDocument();
  });

  it("keeps the credential only on the page that shows it", () => {
    connectSucceeds();
    state.plane = query(ownPlane({ connected: false, lastSeenAt: undefined }));
    const first = renderPage(true, CONNECT_PATH);
    fillAddresses();
    fireEvent.click(screen.getByRole("button", { name: "Connect plane" }));
    expect(screen.getByText(CREDENTIAL)).toBeInTheDocument();
    first.unmount();

    // Back on the connect page later: nothing of it is left, in the page or in storage.
    state.setup = query(SHARED);
    renderPage(true, CONNECT_PATH);
    expect(screen.queryByText(CREDENTIAL)).not.toBeInTheDocument();
    expect(field("Agents send spans to")).toHaveValue("");
    const stored = JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage });
    expect(stored).not.toContain(CREDENTIAL);
  });

  it("says what to check when the plane hasn't called for a minute", () => {
    vi.useFakeTimers();
    connectSucceeds();
    state.plane = query(ownPlane({ connected: false, lastSeenAt: undefined }));
    renderPage(true, CONNECT_PATH);
    fillAddresses();
    fireEvent.click(screen.getByRole("button", { name: "Connect plane" }));
    expect(screen.queryByText(/hasn't called for a minute/)).not.toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(SLOW_AFTER_MS);
    });
    expect(screen.getByText(/hasn't called for a minute/)).toBeInTheDocument();
  });

  it("says when it can't check whether the plane called, with a retry", () => {
    connectSucceeds();
    state.plane = query(undefined, { isError: true, error: new Error("HTTP error! status: 503") });
    renderPage(true, CONNECT_PATH);
    fillAddresses();
    fireEvent.click(screen.getByRole("button", { name: "Connect plane" }));

    expect(screen.getByText("Couldn't check whether your plane called.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(state.plane.refetch).toHaveBeenCalled();
  });

  it("shows a failed connect's message and keeps what the admin typed", () => {
    const message = "queryUrl must be https unless its host is this machine";
    state.connect.mutate.mockImplementation((_body: unknown, cb: Callbacks) =>
      cb.onError?.(apiError(400, message)),
    );
    renderPage(true, CONNECT_PATH);
    fillAddresses();
    fireEvent.click(screen.getByRole("button", { name: "Connect plane" }));

    expect(screen.getByText(message)).toBeInTheDocument();
    expect(field("Agents send spans to")).toHaveValue(` ${OWN_ADDRESSES.otlpEndpoint}/ `);
    expect(field("The console reads traces from")).toHaveValue(`${OWN_ADDRESSES.queryUrl}/`);
    expect(field("Agents send spans to")).not.toBeDisabled();
    expect(screen.getByRole("button", { name: "Connect plane" })).toBeInTheDocument();
    expect(screen.queryByText("Start your plane with its credential")).not.toBeInTheDocument();
  });

  it("asks for each address, and leaves the rest of the checks to the module", () => {
    renderPage(true, CONNECT_PATH);
    type("Agents send spans to", "   ");
    fireEvent.click(screen.getByRole("button", { name: "Connect plane" }));
    expect(state.connect.mutate).not.toHaveBeenCalled();
    expect(screen.getAllByText("Enter the address.")).toHaveLength(3);

    // A default port is still a port: the module takes it.
    type("Agents send spans to", "https://otel.acme.example.com");
    type("AI gateways send spans to", "https://gw-otel.acme.example.com:443");
    type("The console reads traces from", "https://traces.acme.example.com");
    fireEvent.click(screen.getByRole("button", { name: "Connect plane" }));
    expect(state.connect.mutate).toHaveBeenCalledWith(
      expect.objectContaining({ gatewayOtlpEndpoint: "https://gw-otel.acme.example.com:443" }),
      expect.anything(),
    );
  });

  it("sends an admin whose organization has its own plane already to that plane", () => {
    state.setup = query(OWN);
    state.plane = query(ownPlane());
    renderPage(true, CONNECT_PATH);
    expect(where()).toBe(PLANE_PATH);
  });
});

describe("ObservabilityPlane: connected", () => {
  beforeEach(() => {
    state.setup = query(OWN);
    state.plane = query(ownPlane());
  });

  it("shows the plane's addresses, whether it calls, its last call, and who connected it when", () => {
    renderPage();

    expect(screen.getByText("Your organization uses its own plane")).toBeInTheDocument();
    expect(screen.getByText("Connected")).toBeInTheDocument();
    expect(screen.getByText(OWN_ADDRESSES.otlpEndpoint)).toBeInTheDocument();
    expect(screen.getByText(OWN_ADDRESSES.gatewayOtlpEndpoint)).toBeInTheDocument();
    expect(screen.getByText(OWN_ADDRESSES.queryUrl)).toBeInTheDocument();
    expect(screen.getByText("Last call")).toBeInTheDocument();
    expect(screen.getByText(/^alice, /)).toBeInTheDocument();
    expect(screen.getByText(/Older traces/)).toBeInTheDocument();
    expect(state.planeCalls).toContainEqual([true, 15000]);
    expect(screen.queryByRole("button", { name: "Connect your own plane" })).not.toBeInTheDocument();
  });

  it("says when the plane doesn't call", () => {
    state.plane = query(ownPlane({ connected: false, lastSeenAt: undefined }));
    renderPage();
    expect(screen.getByText("Not connected")).toBeInTheDocument();
    expect(screen.getByText(/Your plane hasn't called yet/)).toBeInTheDocument();
  });

  it("makes a new credential after a confirm that says the old one stops working", () => {
    state.rotate.mutate.mockImplementation((_v: unknown, cb: Callbacks) =>
      cb.onSuccess?.({ plane: ownPlane(), credential: CREDENTIAL }),
    );
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Make a new credential" }));

    expect(state.rotate.mutate).not.toHaveBeenCalled();
    expect(lastConfirmation().title).toBe("Make a new credential?");
    expect(lastConfirmation().description).toContain("The current credential stops working at once");
    act(() => lastConfirmation().onConfirm());

    expect(state.rotate.mutate).toHaveBeenCalled();
    expect(screen.getByText(CREDENTIAL)).toBeInTheDocument();
    expect(
      screen.getByText("docker compose up -d --wait --force-recreate observability-query"),
    ).toBeInTheDocument();
  });

  it("disconnects after a confirm that says what happens", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Disconnect" }));

    expect(state.disconnect.mutate).not.toHaveBeenCalled();
    const confirm = lastConfirmation();
    expect(confirm.title).toBe("Disconnect your own observability plane?");
    expect(confirm.description).toContain("goes back to the shared plane");
    expect(confirm.description).toContain("a new span key");
    expect(confirm.description).toContain("Traces on your own plane stay there");
    expect(confirm.confirmButtonColor).toBe("error");
    act(() => confirm.onConfirm());
    expect(state.disconnect.mutate).toHaveBeenCalled();
  });

  it("shows why a new credential or a disconnect failed", () => {
    state.rotate.mutate.mockImplementation((_v: unknown, cb: Callbacks) =>
      cb.onError?.(new Error("HTTP error! status: 502")),
    );
    state.disconnect.mutate.mockImplementation((_v: unknown, cb: Callbacks) =>
      cb.onError?.(apiError(404, "the organization has no observability plane of its own")),
    );
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Make a new credential" }));
    act(() => lastConfirmation().onConfirm());
    expect(screen.getByText("Couldn't make a new credential. Try again.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Disconnect" }));
    act(() => lastConfirmation().onConfirm());
    expect(
      screen.getByText("the organization has no observability plane of its own"),
    ).toBeInTheDocument();
  });

  it("shows a plain error, with a retry, when the plane can't be read at first", () => {
    state.plane = query(undefined, { isError: true, error: httpError(500) });
    renderPage();

    expect(screen.getByText("Agent Manager didn't answer. Try again in a moment.")).toBeInTheDocument();
    expect(screen.queryByText(/HTTP error/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(state.plane.refetch).toHaveBeenCalled();
  });

  it("keeps a new credential on screen when a later read fails", () => {
    state.rotate.mutate.mockImplementation((_v: unknown, cb: Callbacks) =>
      cb.onSuccess?.({ plane: ownPlane(), credential: CREDENTIAL }),
    );
    const { rerender } = renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Make a new credential" }));
    act(() => lastConfirmation().onConfirm());
    expect(screen.getByText(CREDENTIAL)).toBeInTheDocument();

    // The 15-second poll fails, then the setup's refresh does too: both keep their last answer.
    state.plane = query(ownPlane(), { isError: true, error: httpError(502) });
    rerender(tree(true, PLANE_PATH));
    state.setup = query(OWN, { isError: true, error: httpError(503) });
    rerender(tree(true, PLANE_PATH));

    expect(screen.getByText(CREDENTIAL)).toBeInTheDocument();
    expect(screen.getByText(OWN_ADDRESSES.otlpEndpoint)).toBeInTheDocument();
    expect(screen.getByText(/Couldn't refresh this page just now/)).toBeInTheDocument();
    expect(screen.queryByText("Couldn't load the observability plane")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(state.plane.refetch).toHaveBeenCalled();
    expect(state.setup.refetch).toHaveBeenCalled();
  });

  it("reads the setup again when the plane is gone", () => {
    // The plane hook reads a 404 as null.
    state.plane = query(null);
    renderPage();
    expect(state.setup.refetch).toHaveBeenCalled();
  });
});
