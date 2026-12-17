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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpGET } from "../utils";
import type { ShadowProviderListResponse } from "@agent-management-platform/types";
import { getAgentRegistryEntry, listAgentRegistry, listUnmanagedAgents } from "./agent-registry";

vi.mock("../utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils")>()),
  httpGET: vi.fn(),
}));

const httpError = (status: number) =>
  Object.assign(new Error(`HTTP error! status: ${status}`), { status });

beforeEach(() => {
  vi.mocked(httpGET).mockReset();
});

describe("Agent Registry request limit", () => {
  it("says to wait a minute when the list is refused over the limit", async () => {
    vi.mocked(httpGET).mockRejectedValue(httpError(429));
    await expect(listAgentRegistry({ orgName: "acme" })).rejects.toMatchObject({
      status: 429,
      message: expect.stringContaining("Too many Agent Registry requests"),
    });
  });

  it("says to wait a minute when the agent is refused over the limit", async () => {
    vi.mocked(httpGET).mockRejectedValue(httpError(429));
    await expect(
      getAgentRegistryEntry({ orgName: "acme", projName: "p", agentName: "notes" }),
    ).rejects.toMatchObject({
      status: 429,
      message: expect.stringContaining("Try again in a minute"),
    });
  });

  it("keeps any other error as it is", async () => {
    const error = httpError(500);
    vi.mocked(httpGET).mockRejectedValue(error);
    await expect(listAgentRegistry({ orgName: "acme" })).rejects.toBe(error);
  });
});

describe("listUnmanagedAgents", () => {
  const providers = {
    providers: [{ provider: "openai", displayName: "OpenAI" }],
    signals: [],
  } as unknown as ShadowProviderListResponse;
  const finding = {
    id: "f1",
    displayName: "Support Bot",
    provider: "openai",
    scope: "proj_1",
    ownerHint: {},
    firstSeenAt: "2026-11-01T00:00:00Z",
    lastSeenAt: "2026-11-10T00:00:00Z",
    present: true,
    onboarded: false,
    connectionName: "OpenAI prod",
    kind: "platform_agent",
    externalId: "agent_1",
    state: "active",
    foundBy: [],
  };

  it("asks the findings API for one page of agents not onboarded, with its search and filters", async () => {
    vi.mocked(httpGET).mockResolvedValue(
      new Response(JSON.stringify({ findings: [finding], total: 14000, limit: 25, offset: 50 })),
    );
    const page = await listUnmanagedAgents(
      { orgName: "acme" },
      { search: "bot", provider: "openai", connectionId: "c1", limit: 25, offset: 50 },
      providers,
    );

    // One request, however many agents there are.
    expect(httpGET).toHaveBeenCalledTimes(1);
    const [url, options] = vi.mocked(httpGET).mock.calls[0];
    expect(url).toMatch(/\/orgs\/acme\/shadow-agents\/findings$/);
    expect(options?.searchParams).toEqual({
      search: "bot",
      provider: "openai",
      connectionId: "c1",
      limit: "25",
      offset: "50",
      onboarded: "false",
    });
    expect(page.total).toBe(14000);
    expect(page.agents).toHaveLength(1);
    expect(page.agents[0]).toMatchObject({
      name: "f1",
      management: "unmanaged",
      discovery: { findingId: "f1", providerDisplayName: "OpenAI" },
    });
  });

  it("leaves out the filters that are not set", async () => {
    vi.mocked(httpGET).mockResolvedValue(
      new Response(JSON.stringify({ findings: [], total: 0, limit: 10, offset: 0 })),
    );
    await listUnmanagedAgents({ orgName: "acme" }, { limit: 10, offset: 0 }, providers);
    expect(vi.mocked(httpGET).mock.calls[0][1]?.searchParams).toEqual({
      limit: "10",
      offset: "0",
      onboarded: "false",
    });
  });
});
