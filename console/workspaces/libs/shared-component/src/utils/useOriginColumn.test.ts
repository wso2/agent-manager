/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
import { beforeEach, expect, it, vi } from "vitest";
import { useOriginColumn } from "./useOriginColumn";

const hoisted = vi.hoisted(() => ({ projects: vi.fn() }));
vi.mock("@agent-management-platform/api-client", () => ({
  useListAllProjects: hoisted.projects,
}));

beforeEach(() => {
  hoisted.projects.mockReturnValue({
    data: { list: [{ metadata: { name: "web" }, spec: { displayName: "Web shop" } }] },
  });
});

it("names each item's project on the organization's page, leaving its own items blank", () => {
  const { result } = renderHook(() => useOriginColumn("acme"));
  expect(result.current.title).toBe("Project");
  expect(result.current.originOf("web")).toBe("Web shop");
  expect(result.current.originOf(undefined)).toBe("");
});

it("gives each item's level on a project's page", () => {
  const { result } = renderHook(() => useOriginColumn("acme", "web"));
  expect(result.current.title).toBe("Level");
  expect(result.current.originOf(undefined)).toBe("Organization");
  expect(result.current.originOf("web")).toBe("Project");
});

it("falls back to the project's handle until the names load", () => {
  hoisted.projects.mockReturnValue({ data: undefined });
  expect(renderHook(() => useOriginColumn("acme")).result.current.originOf("web")).toBe("web");
});
