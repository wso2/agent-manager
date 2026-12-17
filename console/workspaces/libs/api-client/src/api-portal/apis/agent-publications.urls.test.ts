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

// The agent calls through the real HTTP helpers, to check the exact URLs they send. The helpers
// add the "?" themselves, so a project with a space must reach the server whole, with no stray "?".

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type * as Types from "@agent-management-platform/types";

const auth = vi.hoisted(() => ({
  backendFetch: vi.fn(),
  fetchWithBackendToken: vi.fn(),
}));
vi.mock("@agent-management-platform/auth", () => auth);
vi.mock("@agent-management-platform/types", async (importOriginal) => ({
  ...(await importOriginal<typeof Types>()),
  globalConfig: { apiBaseUrl: "https://api.test" },
  getMaxRequestBodyBytes: () => 0,
}));

import { SERVICE_BASE } from "../../shared/utils";
import {
  deleteAgentDraftContent,
  deprecateAgent,
  getAgentListingCard,
  getAgentPublicationDraft,
  listAgentPublications,
  publishAgent,
  replaceAgentPublicationDraftCard,
  saveAgentDraftLandingPage,
  saveAgentDraftThumbnail,
  saveAgentPublicationDraft,
  unpublishAgent,
} from "./api-portals";

const params = {
  orgName: "acme",
  portalHandle: "partners",
  projectName: "finance team",
  agentName: "invoice-triage",
};
const listing = `https://api.test${SERVICE_BASE}/ai-hubs/partners/agents/invoice-triage`;

/** Runs a call to completion, skipping the helpers' built-in settle delay. */
async function settle<T>(promise: Promise<T>): Promise<T> {
  const outcome = promise.then(
    (value) => ({ value }),
    (error: unknown) => ({ error }),
  );
  await vi.runAllTimersAsync();
  const result = (await outcome) as { value?: T; error?: unknown };
  if ("error" in result) throw result.error;
  return result.value as T;
}

const sentUrl = () => auth.backendFetch.mock.calls[auth.backendFetch.mock.calls.length - 1][0];

beforeEach(() => {
  vi.useFakeTimers();
  auth.backendFetch.mockImplementation(async () => new Response("{}", { status: 200 }));
});
afterEach(() => {
  vi.useRealTimers();
  vi.resetAllMocks();
});

describe("agent URLs with a project that has a space", () => {
  it("lists the agent's publications with the project as the only query", async () => {
    await settle(listAgentPublications(params));
    expect(sentUrl()).toBe(
      `https://api.test${SERVICE_BASE}/agents/invoice-triage/publications?project=finance+team`,
    );
    expect(new URL(sentUrl()).searchParams.get("project")).toBe("finance team");
  });

  it.each([
    ["reading the draft", () => getAgentPublicationDraft(params), "draft"],
    ["reading a card", () => getAgentListingCard(params, "publication"), "publication/definition"],
    ["saving the draft", () => saveAgentPublicationDraft(params, { displayName: "D", version: "v1" }), "draft"],
    ["replacing the card", () => replaceAgentPublicationDraftCard(params, { name: "D" }), "draft/definition"],
    ["removing content", () => deleteAgentDraftContent(params, "thumbnail"), "draft/thumbnail"],
    ["saving the landing page", () => saveAgentDraftLandingPage(params, "# Hi"), "draft/landing-page"],
    [
      "saving the thumbnail",
      () => saveAgentDraftThumbnail(params, new Blob(["png"]), "a.png"),
      "draft/thumbnail",
    ],
  ])("sends the exact URL when %s", async (_what, call, part) => {
    await settle(call() as Promise<unknown>);
    expect(sentUrl()).toBe(`${listing}/${part}?project=finance+team`);
    expect(new URL(sentUrl()).searchParams.get("project")).toBe("finance team");
  });

  it.each([
    ["publishing", () => publishAgent(params), "PUBLISH"],
    ["unpublishing", () => unpublishAgent(params), "UNPUBLISH"],
    ["deprecating", () => deprecateAgent(params), "DEPRECATE"],
  ])("sends the exact URL when %s", async (_what, call, action) => {
    await settle(call() as Promise<unknown>);
    expect(sentUrl()).toBe(`${listing}/change-status?action=${action}&project=finance+team`);
  });
});
