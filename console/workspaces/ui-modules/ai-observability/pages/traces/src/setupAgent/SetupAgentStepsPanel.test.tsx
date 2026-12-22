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

import { fireEvent, render, renderHook, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const state = vi.hoisted(() => ({
  modules: undefined as { name: string }[] | undefined,
  setupEnabled: [] as boolean[],
  setupFails: false,
  setupLoading: false,
  plane: "shared" as "own" | "shared" | "none",
  connected: undefined as boolean | undefined,
  otlpEndpoint: "http://localhost:14318",
  refetchSetup: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useRuntimeConfig: () => ({
    data: state.modules && { modules: state.modules.map((m) => m.name) },
    isLoading: !state.modules,
  }),
  useAgentSetup: (enabled: boolean) => {
    state.setupEnabled.push(enabled);
    if (state.setupFails) {
      return { data: undefined, error: new Error("HTTP error! status: 500"), refetch: state.refetchSetup };
    }
    if (state.setupLoading) {
      return { data: undefined, error: null, isLoading: true, refetch: state.refetchSetup };
    }
    return {
      data: { plane: state.plane, otlpEndpoint: state.otlpEndpoint, connected: state.connected },
      error: null,
      refetch: state.refetchSetup,
    };
  },
}));

import { PLUGIN_MOUNT_POINTS } from "@agent-management-platform/types";
import { SetupAgentStepsPanel } from "./SetupAgentStepsPanel";
import { tracesPlugin, useObservabilityModule, useObservabilityPlaneServes } from "../plugin";

const panel = (apiKey: string | null = null) => (
  <SetupAgentStepsPanel orgName="org" projName="proj" agentName="agent" environment="dev" apiKey={apiKey} firstStep={2} />
);

const text = () => document.body.textContent ?? "";

// The step titled title, with its number.
const step = (title: string) => screen.getByText(title).parentElement?.textContent;

const chooseLanguage = (name: string) => {
  fireEvent.mouseDown(screen.getByRole("combobox", { name: /language/i }));
  fireEvent.click(screen.getByRole("option", { name }));
};

afterEach(() => {
  state.modules = undefined;
  state.setupEnabled = [];
  state.setupFails = false;
  state.setupLoading = false;
  state.plane = "shared";
  state.connected = undefined;
  state.otlpEndpoint = "http://localhost:14318";
  state.refetchSetup.mockClear();
  localStorage.clear();
  sessionStorage.clear();
});

describe("SetupAgentStepsPanel", () => {
  it("shows the module's trace endpoint for amp-instrumentation and for any OpenTelemetry SDK, from its first step", () => {
    render(panel());

    expect(screen.getByText("Zero-code Instrumentation Guide")).toBeInTheDocument();
    expect(step("Install ACP Instrumentation Package")).toBe("2Install ACP Instrumentation Package");
    expect(step("Set environment variables")).toBe("3Set environment variables");
    expect(step("Run Agent with Instrumentation Enabled")).toBe("4Run Agent with Instrumentation Enabled");
    expect(text()).toContain("pip install --upgrade amp-instrumentation");
    expect(text()).toContain('export AMP_OTEL_ENDPOINT="http://localhost:14318"');
    expect(text()).toContain('export AMP_AGENT_API_KEY="<your-agent-key>"');
    expect(text()).toContain("amp-instrument <run_command>");
    expect(state.setupEnabled).toEqual(expect.arrayContaining([true]));

    chooseLanguage("Other");
    expect(screen.getByText("OpenTelemetry Export Guide")).toBeInTheDocument();
    expect(step("Configure Your OTLP Exporter")).toBe("2Configure Your OTLP Exporter");
    expect(text()).toContain('export OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:14318"');
    expect(text()).toContain('export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"');
    expect(text()).toContain('export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer%20<your-agent-key>"');
    expect(text()).not.toMatch(/x-amp-api-key|\/m\/observability|pip install/);
  });

  it("puts the drawer's key into both ways, and never stores it", () => {
    render(panel("key-of-agent-dev"));

    expect(text()).toContain('export AMP_AGENT_API_KEY="key-of-agent-dev"');
    chooseLanguage("Other");
    expect(text()).toContain('OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer%20key-of-agent-dev"');
    for (const storage of [localStorage, sessionStorage]) {
      for (let i = 0; i < storage.length; i++) {
        const name = storage.key(i) ?? "";
        expect(`${name}=${storage.getItem(name)}`).not.toContain("key-of-agent-dev");
      }
    }
  });

  it("shows the organization's own collector once the organization has its own plane", () => {
    state.plane = "own";
    state.otlpEndpoint = "https://otel.acme.example.com";
    render(panel());

    expect(text()).toContain('export AMP_OTEL_ENDPOINT="https://otel.acme.example.com"');
    chooseLanguage("Other");
    expect(text()).toContain('export OTEL_EXPORTER_OTLP_ENDPOINT="https://otel.acme.example.com"');
    expect(text()).not.toContain("localhost");
  });

  it("shows a skeleton, with nothing to copy, while the trace endpoint loads", () => {
    state.setupLoading = true;
    render(panel("acp_key_123"));
    expect(screen.getByTestId("setup-endpoint-loading")).toBeInTheDocument();
    expect(text()).not.toMatch(/AMP_OTEL_ENDPOINT|<trace-endpoint>/);
    chooseLanguage("Other");
    expect(screen.getByTestId("setup-endpoint-loading")).toBeInTheDocument();
    expect(text()).not.toMatch(/OTEL_EXPORTER_OTLP|<trace-endpoint>/);
  });

  it("shows an error with a retry when the trace endpoint fails to load", () => {
    state.setupFails = true;
    render(panel());

    expect(screen.getByText("Couldn't load the trace endpoint")).toBeInTheDocument();
    expect(text()).toContain("pip install --upgrade amp-instrumentation");
    expect(text()).not.toMatch(/AMP_OTEL_ENDPOINT|amp-instrument <run_command>|<trace-endpoint>/);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(state.refetchSetup).toHaveBeenCalledTimes(1);

    chooseLanguage("Other");
    expect(screen.getByText("Couldn't load the trace endpoint")).toBeInTheDocument();
    expect(text()).not.toMatch(/OTEL_EXPORTER_OTLP|<trace-endpoint>/);
  });
});

describe("tracesPlugin's activation", () => {
  it.each(["overview-observability", "page", "nav"])(
    "turns %s off while the observability module is off, so nothing calls it",
    (id) => {
      const contribution = tracesPlugin.contributions.find((c) => c.id === id);
      expect(contribution?.useActivation).toBe(useObservabilityPlaneServes);
      state.modules = [{ name: "ai-gateway" }];
      const { result } = renderHook(() => contribution?.useActivation?.());
      expect(result.current).toBe(false);
    },
  );
});

describe("tracesPlugin's setup steps", () => {
  it("fill the Set up agent drawer's steps only while the observability module is active", () => {
    const contribution = tracesPlugin.contributions.find((c) => c.id === "setup-agent-steps");
    expect(contribution).toMatchObject({ type: "panel", mountPoint: PLUGIN_MOUNT_POINTS.setupAgentSteps });
    expect(contribution?.useActivation).toBe(useObservabilityPlaneServes);

    const { result, rerender } = renderHook(() => useObservabilityModule());
    expect(result.current).toBeUndefined();
    state.modules = [{ name: "ai-gateway" }];
    rerender();
    expect(result.current).toBe(false);
    state.modules = [{ name: "ai-gateway" }, { name: "observability" }];
    rerender();
    expect(result.current).toBe(true);
  });

  it("hide the trace pages and steps while no plane serves the organization", () => {
    state.modules = [{ name: "observability" }];
    const { result, rerender } = renderHook(() => useObservabilityPlaneServes());
    expect(result.current).toBe(true);
    state.plane = "none";
    rerender();
    expect(result.current).toBe(false);
    state.plane = "own";
    rerender();
    expect(result.current).toBe(true);
    state.modules = [{ name: "ai-gateway" }];
    rerender();
    expect(result.current).toBe(false);
    expect(state.setupEnabled[state.setupEnabled.length - 1]).toBe(false);
  });

  it("stay while the shared plane isn't connected, with a warning", () => {
    state.modules = [{ name: "observability" }];
    state.connected = false;
    const { result } = renderHook(() => useObservabilityPlaneServes());
    expect(result.current).toBe(true);

    const warning = /The shared plane's observability-controller hasn't connected to ACP/;
    const { rerender } = render(panel());
    expect(screen.getByText(warning)).toBeInTheDocument();
    expect(screen.getByText("Set environment variables")).toBeInTheDocument();
    state.connected = true;
    rerender(panel());
    expect(screen.queryByText(warning)).not.toBeInTheDocument();
  });
});
