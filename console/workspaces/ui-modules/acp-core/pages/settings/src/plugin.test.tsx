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

import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  idp: true,
  access: new Set<string>(),
  eventsEnabled: true,
  canReadOrgEvents: false,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useEventsEnabled: () => hoisted.eventsEnabled,
  useCanReadOrgEvents: () => hoisted.canReadOrgEvents,
}));
vi.mock("@agent-management-platform/auth", () => ({
  get hasIdentityProvider() {
    return hoisted.idp;
  },
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({ hasAccess: (k: string) => hoisted.access.has(k) }),
}));
vi.mock("./index", () => ({
  metaData: { levels: { organization: "SettingsOrganization" } },
  OrgEvents: "OrgEvents",
  ProjectEvents: "ProjectEvents",
  AgentEvents: "AgentEvents",
}));

import { settingsPlugin } from "./plugin";

const contribution = (id: string) => {
  const c = settingsPlugin.contributions.find((x) => x.id === id);
  if (!c) throw new Error(`no contribution ${id}`);
  return c as unknown as {
    path?: string;
    load?: () => Promise<{ default: unknown }>;
    useActivation?: () => boolean;
  };
};
const activated = (id: string) =>
  renderHook(() => contribution(id).useActivation!()).result.current;

beforeEach(() => {
  hoisted.idp = true;
  hoisted.access = new Set(["member_read"]);
  hoisted.eventsEnabled = true;
  hoisted.canReadOrgEvents = false;
});

describe("settingsPlugin", () => {
  it("mounts each page on its route", async () => {
    expect(contribution("settings-page").path).toBe("/org/:orgId/settings/*");
    expect(contribution("org-events-page").path).toBe("/org/:orgId/events/*");
    expect((await contribution("settings-page").load!()).default).toBe("SettingsOrganization");
    expect((await contribution("org-events-page").load!()).default).toBe("OrgEvents");
    expect((await contribution("project-events-page").load!()).default).toBe("ProjectEvents");
    expect((await contribution("agent-events-page").load!()).default).toBe("AgentEvents");
  });

  it.each(["settings-nav", "settings-page"])(
    "offers %s with an identity provider and some identity access",
    (id) => {
      expect(activated(id)).toBe(true);

      hoisted.access = new Set();
      expect(activated(id)).toBe(false);

      // With file sign-in its pages are gone by URL too, so no form is offered
      // that the API would refuse.
      hoisted.access = new Set(["group_read"]);
      hoisted.idp = false;
      expect(activated(id)).toBe(false);
    },
  );

  it.each(["settings-nav", "settings-page"])(
    "offers %s for the LLM provider templates, with or without an identity provider",
    (id) => {
      hoisted.access = new Set(["llm_provider_template_read"]);
      expect(activated(id)).toBe(true);

      hoisted.idp = false;
      expect(activated(id)).toBe(true);
    },
  );

  it("shows org Events only to those who can read them", () => {
    expect(activated("org-events-nav")).toBe(false);

    hoisted.canReadOrgEvents = true;
    expect(activated("org-events-nav")).toBe(true);

    hoisted.eventsEnabled = false;
    expect(activated("org-events-nav")).toBe(false);
  });

  it("shows project and agent Events whenever events are enabled", () => {
    expect(activated("project-events-nav")).toBe(true);
    expect(activated("agent-events-nav")).toBe(true);

    hoisted.eventsEnabled = false;
    expect(activated("project-events-nav")).toBe(false);
  });
});
