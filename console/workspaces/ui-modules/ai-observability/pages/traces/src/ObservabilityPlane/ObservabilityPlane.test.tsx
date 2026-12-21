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

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ObservabilityPlane as Plane } from "@agent-management-platform/types";

const state = vi.hoisted(() => {
  // config.js sets the runtime config in the app; the page reads it when its module loads.
  const w = window as unknown as { __RUNTIME_CONFIG__?: Record<string, unknown> };
  w.__RUNTIME_CONFIG__ ??= {};
  return {
    scopes: new Set<string>(),
    setup: undefined as Record<string, unknown> | undefined,
    plane: null as unknown,
    credential: "",
    calls: [] as unknown[][],
    // When set, every mutation fails with this message.
    fail: undefined as string | undefined,
    planeMoved: vi.fn(),
  };
});

vi.mock("@agent-management-platform/api-client", async (importOriginal) => {
  // Each mutation records what it was asked and answers with success, or with state.fail.
  const mutation =
    (name: string, answer: () => unknown = () => undefined) =>
    () => ({
      isPending: false,
      mutate: (
        vars: unknown,
        opts?: { onSuccess?: (a: unknown) => void; onError?: (e: unknown) => void },
      ) => {
        state.calls.push([name, vars]);
        if (state.fail) opts?.onError?.(new Error(state.fail));
        else opts?.onSuccess?.(answer());
      },
    });
  return {
    ...(await importOriginal<object>()),
    useTokenScopes: () => ({ enforced: true, resolved: true, scopes: state.scopes }),
    useAgentSetup: () => ({
      data: state.setup,
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    }),
    useObservabilityPlane: (enabled: boolean) =>
      enabled
        ? { data: state.plane, isLoading: false, isError: false, refetch: vi.fn() }
        : { data: undefined, isLoading: false, isError: false, refetch: vi.fn() },
    useObservabilityPlaneMoved: () => state.planeMoved,
    useConnectObservabilityPlane: mutation("connect", () => ({ credential: state.credential })),
    useNewObservabilityPlaneCredential: mutation("newCredential", () => ({
      credential: state.credential,
    })),
    useCreateObservabilityPlaneJoinCode: mutation("joinCode", () => ({
      code: state.credential,
      expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
    })),
    useJoinObservabilityPlane: mutation("join"),
    useRemoveObservabilityPlaneOrganization: mutation("remove"),
    useDisconnectObservabilityPlane: mutation("disconnect"),
  };
});

import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import { ConfirmationDialogProvider } from "@agent-management-platform/shared-component";
import { SnackBarProvider } from "@agent-management-platform/views";
import { ObservabilityPlane } from "./ObservabilityPlane";
import { JOIN_NOTE, PLANE_MANAGE_SCOPE } from "./planeForm";

const ADMIN = new Set([PLANE_MANAGE_SCOPE]);

/** The page; sharing turns on joining and adding organizations, which are off by default. */
const page = (path = "/org/acme/observability-plane", sharing = false) => (
  <FeatureManagementProvider featureFlags={{ enableObservabilityPlaneSharing: sharing }}>
    <MemoryRouter initialEntries={[path]}>
      <SnackBarProvider>
        <ConfirmationDialogProvider>
          <Routes>
            <Route path="/org/:orgId/observability-plane/*" element={<ObservabilityPlane />} />
          </Routes>
        </ConfirmationDialogProvider>
      </SnackBarProvider>
    </MemoryRouter>
  </FeatureManagementProvider>
);
const sharingPage = () => page(undefined, true);

const plane = (over: Partial<Plane> = {}): Plane => ({
  id: "plane-1",
  name: "Acme EU plane",
  otlpEndpoint: "https://otel.acme.example.com",
  gatewayOtlpEndpoint: "",
  controllerUrl: "https://traces.acme.example.com",
  owner: true,
  serving: true,
  connectedBy: "admin",
  connectedAt: new Date().toISOString(),
  connected: true,
  lastSeenAt: new Date().toISOString(),
  organizations: [
    { id: "org-acme", handle: "acme", owner: true, joinedAt: new Date().toISOString() },
    { id: "org-beta", handle: "beta", owner: false, joinedAt: new Date().toISOString() },
  ],
  ...over,
});

/** Presses a button, then the confirm dialog's button named confirm; returns the dialog's text. */
const confirmVia = async (button: string, confirm: string) => {
  fireEvent.click(screen.getByRole("button", { name: button }));
  const dialog = screen.getByRole("dialog");
  const text = dialog.textContent ?? "";
  fireEvent.click(within(dialog).getByRole("button", { name: confirm }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  return text;
};

afterEach(() => {
  state.scopes = new Set();
  state.setup = undefined;
  state.plane = null;
  state.calls = [];
  state.fail = undefined;
  state.planeMoved.mockClear();
});

describe("ObservabilityPlane", () => {
  it("has one Connect your own button and a join form when no plane serves the organization", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "none" };
    render(sharingPage());
    expect(screen.getByText("No observability plane serves your organization")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Connect your own" })).toHaveLength(1);
    expect(screen.getByText("Join a plane another organization runs")).toBeInTheDocument();
  });

  it("hides joining and adding organizations while sharing is off", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "none" };
    const { unmount } = render(page());
    expect(screen.getAllByRole("button", { name: "Connect your own" })).toHaveLength(1);
    expect(screen.queryByText("Join a plane another organization runs")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Join code")).not.toBeInTheDocument();
    expect(screen.queryByText(/joins one/)).not.toBeInTheDocument();
    unmount();

    state.setup = { plane: "own" };
    state.plane = plane();
    render(page());
    expect(screen.getByText("Acme EU plane")).toBeInTheDocument();
    expect(screen.queryByText("Organizations on this plane")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add an organization" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New credential" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Disconnect" })).toBeInTheDocument();
  });

  it("says the same and offers no button without the permission", () => {
    state.setup = {
      plane: "shared",
      otlpEndpoint: "http://localhost:4318",
      controllerUrl: "http://localhost:9098",
    };
    render(page());
    expect(screen.getByText("Your organization uses the shared plane")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect your own" })).not.toBeInTheDocument();
    expect(screen.queryByText("Join a plane another organization runs")).not.toBeInTheDocument();
  });

  it("says when the shared plane isn't connected, and still offers Connect your own", () => {
    state.scopes = ADMIN;
    state.setup = {
      plane: "shared",
      otlpEndpoint: "http://localhost:4318",
      controllerUrl: "http://localhost:9098",
      connected: false,
    };
    render(page());
    expect(screen.getByText("The shared plane isn't connected")).toBeInTheDocument();
    expect(
      screen.getByText(
        "The shared plane's observability-controller hasn't connected to ACP, so traces sent to " +
          "it may not be kept. Connect your own to keep them on your machines and your ClickHouse.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText("Your organization uses the shared plane")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Connect your own" })).toBeInTheDocument();
  });

  it("says the shared plane keeps the traces while it is connected", () => {
    state.setup = { plane: "shared", otlpEndpoint: "http://localhost:4318", connected: true };
    render(page());
    expect(screen.getByText("Your organization uses the shared plane")).toBeInTheDocument();
    expect(screen.queryByText("The shared plane isn't connected")).not.toBeInTheDocument();
  });

  it("requires the gateways' address, and suggests one from the agents' without filling it in", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "none" };
    render(page("/org/acme/observability-plane/connect"));
    const agents = screen.getByLabelText("Agents send spans to");
    const gateways = screen.getByLabelText("AI gateways send spans to");
    expect(gateways).toHaveAttribute("placeholder", "e.g. https://gateway-otel.example.com:4319");
    fireEvent.change(agents, { target: { value: "http://localhost:4318" } });
    expect(gateways).toHaveAttribute("placeholder", "e.g. http://localhost:4319");
    expect(gateways).toHaveValue("");

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Acme EU plane" } });
    fireEvent.change(screen.getByLabelText("The console reads traces from"), {
      target: { value: "https://traces.acme.example.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create credential" }));
    expect(state.calls).toEqual([]);
    expect(screen.getAllByText("Enter the address.")).toHaveLength(1);
  });

  it("shows no download command on a dev build, which has no release", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "none" };
    render(page("/org/acme/observability-plane/connect"));
    expect(screen.getByRole("heading", { name: "Download" })).toBeInTheDocument();
    expect(screen.queryByText(/curl -fsSL/)).not.toBeInTheDocument();
  });

  it("downloads a release's bundle from its release tag", () => {
    const config = (window as unknown as { __RUNTIME_CONFIG__: Record<string, unknown> })
      .__RUNTIME_CONFIG__;
    config.acpVersion = "2.0.0-alpha";
    config.acpDist = "choreo-ai-gateway";
    try {
      state.scopes = ADMIN;
      state.setup = { plane: "none" };
      render(page("/org/acme/observability-plane/connect"));
      expect(
        screen.getByText(
          /choreo-ai-gateway\/v2\.0\.0-alpha\/choreo-ai-gateway-2\.0\.0-alpha\.tar\.gz/,
        ),
      ).toBeInTheDocument();
    } finally {
      delete config.acpVersion;
      delete config.acpDist;
    }
  });

  it("keeps the connect steps from a user without the permission", () => {
    state.setup = { plane: "none" };
    render(page("/org/acme/observability-plane/connect"));
    expect(screen.queryByText("Download")).not.toBeInTheDocument();
    expect(screen.getByText("No observability plane serves your organization")).toBeInTheDocument();
  });

  it("connects in four steps, shows the credential once and turns to Connected", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "none" };
    state.credential = crypto.randomUUID();
    const { rerender, unmount } = render(page());
    fireEvent.click(screen.getByRole("button", { name: "Connect your own" }));
    for (const title of ["Download", "Configure", "Start", "Wait for your plane to connect"]) {
      expect(screen.getByRole("heading", { name: title })).toBeInTheDocument();
    }
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Acme EU plane" } });
    fireEvent.change(screen.getByLabelText("Agents send spans to"), {
      target: { value: "https://otel.acme.example.com/" },
    });
    fireEvent.change(screen.getByLabelText("AI gateways send spans to"), {
      target: { value: "https://otel.acme.example.com:4319" },
    });
    fireEvent.change(screen.getByLabelText("The console reads traces from"), {
      target: { value: "https://traces.acme.example.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create credential" }));
    expect(state.calls).toEqual([
      [
        "connect",
        {
          name: "Acme EU plane",
          otlpEndpoint: "https://otel.acme.example.com",
          gatewayOtlpEndpoint: "https://otel.acme.example.com:4319",
          controllerUrl: "https://traces.acme.example.com",
        },
      ],
    ]);
    expect(screen.getAllByText(state.credential)).toHaveLength(1);
    expect(screen.getByText("cp .env.example .env")).toBeInTheDocument();
    expect(
      screen.getByText("OBSERVABILITY_CONTROLLER_CREDENTIAL=<the credential above>"),
    ).toBeInTheDocument();
    expect(screen.queryByText(/echo "OBSERVABILITY_CONTROLLER_CREDENTIAL/)).not.toBeInTheDocument();

    // The ClickHouse URL fills its line, and is not sent to ACP.
    expect(screen.getByText(/url: <your ClickHouse's https URL>/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Your ClickHouse's URL (optional)"), {
      target: { value: "https://clickhouse.acme.example.com:8443" },
    });
    expect(screen.getByText(/url: https:\/\/clickhouse\.acme\.example\.com:8443/)).toBeVisible();
    expect(state.calls).toHaveLength(1);

    // What only some setups need stays folded away until asked for.
    expect(screen.queryByText(/key_manager_issuer/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Advanced setup" }));
    expect(screen.getByText(/key_manager_issuer/)).toBeInTheDocument();
    expect(screen.getByText(/OBSERVABILITY_CORE_CA_DIR/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create credential" })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Waiting for your plane")).toBeInTheDocument();

    state.plane = plane({ connected: true, serving: true });
    rerender(page());
    expect(
      screen.getByText("Connected. Your organization now uses its own plane."),
    ).toBeInTheDocument();
    expect(state.planeMoved).toHaveBeenCalled();

    unmount();
    render(page("/org/acme/observability-plane/connect"));
    expect(screen.queryByText(state.credential)).not.toBeInTheDocument();
  });

  it("joins only after a confirm that says what joining means", () => {
    state.scopes = ADMIN;
    state.setup = {
      plane: "shared",
      otlpEndpoint: "http://localhost:4318",
      controllerUrl: "http://localhost:9098",
    };
    const code = crypto.randomUUID();
    render(sharingPage());
    fireEvent.change(screen.getByLabelText("Join code"), { target: { value: ` ${code} ` } });
    fireEvent.click(screen.getByRole("button", { name: "Join" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog.textContent).toContain(JOIN_NOTE);
    expect(dialog.textContent).toContain("judge connection's key");
    expect(dialog.textContent).toContain("in ACP as those users");
    expect(state.calls).toEqual([]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Join" }));
    expect(state.calls).toEqual([["join", code]]);
  });

  it("gives the owner its organizations, a join code, a new credential and Disconnect, each confirmed", async () => {
    state.scopes = ADMIN;
    state.setup = { plane: "own" };
    state.plane = plane();
    state.credential = crypto.randomUUID();
    render(sharingPage());
    expect(screen.getByRole("heading", { name: "Acme EU plane" })).toBeInTheDocument();
    expect(screen.getByText("Connected")).toBeInTheDocument();
    expect(screen.getByText(/^Connected by admin, /)).toBeInTheDocument();
    expect(screen.getByText("https://otel.acme.example.com")).toBeInTheDocument();
    expect(screen.getByText("Disconnect this plane")).toBeInTheDocument();

    expect(await confirmVia("Add an organization", "Make a join code")).toContain(
      "good for one hour",
    );
    expect(screen.getByText(state.credential)).toBeInTheDocument();

    expect(await confirmVia("Remove", "Remove")).toContain("beta goes back");
    expect(await confirmVia("New credential", "Make a new credential")).toContain(
      "stops working at once",
    );
    expect(await confirmVia("Disconnect", "Disconnect")).toContain("Traces sent before stay");
    expect(
      state.calls.map(([name, vars]) => (vars === undefined ? name : `${name} ${vars}`)),
    ).toEqual(["joinCode", "remove org-beta", "newCredential", "disconnect"]);
  });

  it("copies an address from its card, and offers no copy for one that isn't set", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    state.scopes = ADMIN;
    state.setup = { plane: "own" };
    state.plane = plane();
    render(page());
    fireEvent.click(screen.getByRole("button", { name: "Copy address: Agents send spans to" }));
    expect(writeText).toHaveBeenCalledWith("https://otel.acme.example.com");
    expect(await screen.findByText("Address copied to clipboard")).toBeInTheDocument();

    const gateways = screen.getByText("AI gateways send spans to").closest("div");
    expect(gateways).toHaveTextContent("Not set");
    expect(
      screen.queryByRole("button", { name: "Copy address: AI gateways send spans to" }),
    ).not.toBeInTheDocument();
    vi.unstubAllGlobals();
  });

  it("shows a plane that isn't connected, and that it has sent no report", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "own" };
    state.plane = plane({ connected: false, lastSeenAt: undefined });
    render(page());
    expect(screen.getByText("Not connected")).toBeInTheDocument();
    expect(screen.getByText(/Its channel to ACP is closed/)).toBeInTheDocument();
    expect(screen.getByText("Last seen").closest("div")).toHaveTextContent("Never");
    expect(screen.getByText("Last report").closest("div")).toHaveTextContent("None yet");
    expect(screen.queryByText("Trace store")).not.toBeInTheDocument();
  });

  it("shows what the plane's last report said of its trace store", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "own" };
    const reportedAt = new Date().toISOString();
    state.plane = plane({
      report: { store: "clickhouse", storeReachable: true, newestSpan: reportedAt, reportedAt },
    });
    const { rerender } = render(page());
    const store = () => screen.getByText("Trace store").closest("div");
    expect(store()).toHaveTextContent("clickhouse");
    expect(store()).toHaveTextContent("Reachable");
    expect(screen.getByText("Newest span")).toBeInTheDocument();
    expect(screen.getByText("Last report")).toBeInTheDocument();

    state.plane = plane({
      report: { store: "clickhouse", storeReachable: false, error: "timeout", reportedAt },
    });
    rerender(page());
    expect(store()).toHaveTextContent("Timed out");
    expect(screen.getByText("Newest span").closest("div")).toHaveTextContent("None yet");

    // A report that doesn't say whether the store answered.
    state.plane = plane({ report: { store: "clickhouse", reportedAt } });
    rerender(page());
    expect(store()).toHaveTextContent("Unknown");
  });

  it("gives a member Leave, confirmed, and none of the owner's actions", async () => {
    state.scopes = ADMIN;
    state.setup = { plane: "own" };
    state.plane = plane({
      owner: false,
      organizations: undefined,
      credentialId: undefined,
      connectedBy: undefined,
    });
    render(page());
    expect(screen.queryByText(/Connected by/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Unknown/)).not.toBeInTheDocument();
    expect(screen.getByText("Joined")).toBeInTheDocument();
    expect(screen.getByText("Leave this plane")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add an organization" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New credential" })).not.toBeInTheDocument();
    expect(await confirmVia("Leave", "Leave")).toContain("goes back to the shared plane");
    expect(state.calls).toEqual([["disconnect", undefined]]);
  });

  it("shows a user without the permission which plane the organization uses, with only copy buttons", () => {
    state.setup = {
      plane: "own",
      otlpEndpoint: "https://otel.acme.example.com",
      controllerUrl: "https://traces.acme.example.com",
    };
    render(page());
    expect(screen.getByText("Your organization uses its own plane")).toBeInTheDocument();
    expect(screen.getByText("https://traces.acme.example.com")).toBeInTheDocument();
    // Only the addresses' copy buttons.
    expect(screen.getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual([
      "Copy address: Agents send spans to",
      "Copy address: The console reads traces from",
    ]);
  });

  it("shows why a connect failed and keeps what the admin typed", () => {
    state.scopes = ADMIN;
    state.setup = { plane: "none" };
    state.fail = "controllerUrl must be https unless its host is this machine";
    render(page("/org/acme/observability-plane/connect"));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Acme EU plane" } });
    fireEvent.change(screen.getByLabelText("Agents send spans to"), {
      target: { value: "https://otel.acme.example.com" },
    });
    fireEvent.change(screen.getByLabelText("AI gateways send spans to"), {
      target: { value: "https://otel.acme.example.com:4319" },
    });
    fireEvent.change(screen.getByLabelText("The console reads traces from"), {
      target: { value: "http://traces.acme.example.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create credential" }));
    expect(screen.getByText(state.fail)).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveValue("Acme EU plane");
    expect(screen.getByLabelText("The console reads traces from")).toHaveValue(
      "http://traces.acme.example.com",
    );
    expect(screen.getByRole("button", { name: "Create credential" })).toBeInTheDocument();
  });

  it("shows why a join failed and keeps the code", async () => {
    state.scopes = ADMIN;
    state.setup = { plane: "none" };
    state.fail = "the join code is wrong or has expired";
    const code = crypto.randomUUID();
    render(sharingPage());
    fireEvent.change(screen.getByLabelText("Join code"), { target: { value: code } });
    await confirmVia("Join", "Join");
    expect(screen.getByText(state.fail)).toBeInTheDocument();
    expect(screen.getByLabelText("Join code")).toHaveValue(code);
  });

  it("shows why a new credential or a disconnect failed, and changes nothing", async () => {
    state.scopes = ADMIN;
    state.setup = { plane: "own" };
    state.plane = plane();
    state.fail = "the observability module is unavailable";
    render(page());
    await confirmVia("New credential", "Make a new credential");
    expect(screen.getByText(state.fail)).toBeInTheDocument();
    expect(screen.queryByText("Copy the credential now", { exact: false })).not.toBeInTheDocument();

    state.fail = "another organization is still on this plane";
    await confirmVia("Disconnect", "Disconnect");
    expect(screen.getByText(state.fail)).toBeInTheDocument();
    expect(screen.getByText("Acme EU plane")).toBeInTheDocument();
    expect(state.planeMoved).not.toHaveBeenCalled();
  });
});
