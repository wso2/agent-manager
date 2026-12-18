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
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentDocument, AgentSetup, ProjectDocument } from "@agent-management-platform/types";
import type * as AgentsApi from "../../acp-core/apis/agents";
import { getAgent } from "../../acp-core/apis/agents";
import type * as ProjectsApi from "../../acp-core/apis/projects";
import { getProject } from "../../acp-core/apis/projects";
import { useGetAgent } from "../../acp-core/hooks/agents";
import { useGetProject } from "../../acp-core/hooks/projects";
import { getAgentSetup } from "../apis/setup";
import type { TraceReader, TraceScope } from "../apis/traceAccess";
import { useAgentSetup } from "./setup";
import { useTraceReader, useTraceReadersById } from "./traceAccess";

// The signed-in session useAuthHooks reports.
const auth = vi.hoisted(() => ({ getToken: vi.fn<() => Promise<string>>() }));

vi.mock("@agent-management-platform/auth", () => ({ useAuthHooks: () => auth }));
vi.mock("../../acp-core/apis/projects", async (importOriginal) => ({
  ...(await importOriginal<typeof ProjectsApi>()),
  getProject: vi.fn(),
}));
vi.mock("../../acp-core/apis/agents", async (importOriginal) => ({
  ...(await importOriginal<typeof AgentsApi>()),
  getAgent: vi.fn(),
}));
vi.mock("../apis/setup", () => ({ getAgentSetup: vi.fn() }));
vi.mock("../../shared/react-query-notifications", async () => {
  const rq = await import("@tanstack/react-query");
  return { useApiQuery: rq.useQuery, useApiMutation: rq.useMutation };
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const SCOPE: TraceScope = { organization: "org", project: "proj", agent: "bot" };
const PROJECT: ProjectDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Project",
  metadata: { name: "proj", uid: "p-1" },
  spec: { displayName: "Proj" },
};
const AGENT: AgentDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Agent",
  metadata: { name: "bot", uid: "a-1" },
  spec: { displayName: "Bot", provisioning: { type: "external" }, agentType: { type: "external-agent-api" } },
};
const SETUP: AgentSetup = { plane: "shared", otlpEndpoint: "http://localhost:4318", queryUrl: "http://localhost:9098" };
const ACCESS = { queryUrl: "http://localhost:9098", projectId: "p-1", agentId: "a-1" };

const mockProject = vi.mocked(getProject);
const mockAgent = vi.mocked(getAgent);
const mockSetup = vi.mocked(getAgentSetup);

let root: Root | undefined;
let reader: TraceReader;
let client: QueryClient;

/** Renders useTraceReader for scope, after usePage. */
function render(scope: Partial<TraceScope> | undefined, usePage: () => void = () => {}) {
  function Probe() {
    usePage();
    reader = useTraceReader(scope);
    return null;
  }
  root ??= createRoot(document.createElement("div"));
  act(() => {
    root!.render(
      <QueryClientProvider client={client}>
        <Probe />
      </QueryClientProvider>,
    );
  });
}

beforeEach(() => {
  client = new QueryClient();
  mockProject.mockReset();
  mockProject.mockResolvedValue(PROJECT);
  mockAgent.mockReset();
  mockAgent.mockResolvedValue(AGENT);
  mockSetup.mockReset();
  mockSetup.mockResolvedValue(SETUP);
  auth.getToken.mockReset();
  auth.getToken.mockResolvedValue("user-token");
});

afterEach(() => {
  act(() => root?.unmount());
  root = undefined;
});

describe("useTraceReader", () => {
  it("gives the IDs and observability-controller's URL with the latest user token, looking each up once", async () => {
    render(SCOPE);
    await expect(reader()).resolves.toEqual({ ...ACCESS, token: "user-token" });
    auth.getToken.mockResolvedValue("renewed-user-token");
    await expect(reader()).resolves.toEqual({ ...ACCESS, token: "renewed-user-token" });
    expect(mockProject).toHaveBeenCalledTimes(1);
    expect(mockProject).toHaveBeenCalledWith({ orgName: "org", projName: "proj" }, auth.getToken);
    expect(mockAgent).toHaveBeenCalledTimes(1);
    expect(mockAgent).toHaveBeenCalledWith(
      { orgName: "org", projName: "proj", agentName: "bot" },
      auth.getToken,
    );
    expect(mockSetup).toHaveBeenCalledTimes(1);
    expect(mockSetup).toHaveBeenCalledWith(auth.getToken);
  });

  it("asks for nothing a page's hooks have loaded", async () => {
    const loaded: boolean[] = [];
    render(SCOPE, () => {
      loaded[0] = useGetProject({ orgName: "org", projName: "proj" }).isSuccess;
      loaded[1] = useGetAgent({ orgName: "org", projName: "proj", agentName: "bot" }).isSuccess;
      loaded[2] = useAgentSetup(true).isSuccess;
    });
    for (let i = 0; i < 50 && !loaded.every(Boolean); i += 1) {
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 0));
      });
    }
    expect(loaded).toEqual([true, true, true]);
    await expect(reader()).resolves.toEqual({ ...ACCESS, token: "user-token" });
    expect(mockProject).toHaveBeenCalledTimes(1);
    expect(mockAgent).toHaveBeenCalledTimes(1);
    expect(mockSetup).toHaveBeenCalledTimes(1);
  });

  it("looks another agent up, in the project it has", async () => {
    render(SCOPE);
    await reader();
    mockAgent.mockResolvedValue({ ...AGENT, metadata: { name: "another", uid: "a-2" } });
    render({ ...SCOPE, agent: "another" });
    await expect(reader()).resolves.toMatchObject({ projectId: "p-1", agentId: "a-2" });
    expect(mockProject).toHaveBeenCalledTimes(1);
  });

  it("looks the project, the agent and observability-controller's URL up again once 8 seconds old", async () => {
    render(SCOPE);
    await reader();
    const own = "https://traces.acme.example.com";
    mockAgent.mockResolvedValue({ ...AGENT, metadata: { name: "bot", uid: "a-2" } });
    // The organization moved to its own plane meanwhile.
    mockSetup.mockResolvedValue({ ...SETUP, plane: "own", queryUrl: own });
    vi.useFakeTimers({ toFake: ["Date"] });
    try {
      vi.setSystemTime(Date.now() + 9000);
      await expect(reader()).resolves.toMatchObject({ projectId: "p-1", agentId: "a-2", queryUrl: own });
    } finally {
      vi.useRealTimers();
    }
    expect(mockProject).toHaveBeenCalledTimes(2);
    expect(mockAgent).toHaveBeenCalledTimes(2);
    expect(mockSetup).toHaveBeenCalledTimes(2);
  });

  it("fails with a lookup's error and looks it up again next time", async () => {
    const err = new Error("HTTP error! status: 500");
    mockAgent.mockRejectedValueOnce(err);
    render(SCOPE);
    await expect(reader()).rejects.toBe(err);
    await expect(reader()).resolves.toMatchObject(ACCESS);
  });

  it("leaves retries to the query that reads, whatever the app's default", async () => {
    client = new QueryClient({ defaultOptions: { queries: { retry: 3, retryDelay: 0 } } });
    mockSetup.mockRejectedValue(new Error("HTTP error! status: 500"));
    render(SCOPE);
    await expect(reader()).rejects.toThrow("HTTP error! status: 500");
    expect(mockSetup).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["the project's ID", () => mockProject.mockResolvedValue({ ...PROJECT, metadata: { name: "proj" } })],
    ["the agent's ID", () => mockAgent.mockResolvedValue({ ...AGENT, metadata: { name: "bot" } })],
    ["observability-controller's URL", () => mockSetup.mockResolvedValue({ ...SETUP, queryUrl: "" })],
  ])("fails without %s", async (_what, omit) => {
    omit();
    render(SCOPE);
    await expect(reader()).rejects.toThrow("gave no observability-controller URL");
  });

  it("refuses while the scope is incomplete", async () => {
    render({ organization: "org", project: "proj" });
    await expect(reader()).rejects.toThrow("Missing required parameters");
    expect(mockProject).not.toHaveBeenCalled();
    expect(mockAgent).not.toHaveBeenCalled();
    expect(mockSetup).not.toHaveBeenCalled();
  });
});

describe("useTraceReadersById", () => {
  /** A reader for the agent with this ID, in SCOPE's project. */
  function readerById(agentId: string): TraceReader {
    let readerFor: ReturnType<typeof useTraceReadersById> | undefined;
    render(undefined, () => {
      readerFor = useTraceReadersById();
    });
    return readerFor!({ organization: "org", project: "proj", agentId });
  }

  it("takes the agent's ID as given, looking only the project and observability-controller's URL up", async () => {
    const byId = readerById("a-9");
    await expect(byId()).resolves.toEqual({ ...ACCESS, agentId: "a-9", token: "user-token" });
    await byId();
    expect(mockAgent).not.toHaveBeenCalled();
    expect(mockProject).toHaveBeenCalledTimes(1);
    expect(mockProject).toHaveBeenCalledWith({ orgName: "org", projName: "proj" }, auth.getToken);
    expect(mockSetup).toHaveBeenCalledTimes(1);
  });

  it("fails with the project lookup's own error", async () => {
    const err = Object.assign(new Error("HTTP error! status: 503"), { status: 503 });
    mockProject.mockRejectedValueOnce(err);
    await expect(readerById("a-1")()).rejects.toBe(err);
  });

  it.each([
    ["the project's ID", "a-1", () => mockProject.mockResolvedValue({ ...PROJECT, metadata: { name: "proj" } })],
    ["the agent's ID", "", () => {}],
  ])("fails without %s", async (_what, agentId, omit) => {
    omit();
    await expect(readerById(agentId)()).rejects.toThrow("gave no observability-controller URL");
  });
});
