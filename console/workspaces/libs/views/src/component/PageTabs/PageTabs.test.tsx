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

import { render, renderHook, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { LockedPageTab, PageTabsProvider, usePageTabs, type PageTabOption } from ".";

const tab = (extra: Partial<PageTabOption>): PageTabOption => ({
  key: "gw:deploy",
  pluginId: "gw",
  type: "page-tab",
  id: "deploy",
  page: "llm-provider",
  label: "Deployment",
  ...extra,
});

describe("page tabs", () => {
  it("lists only the tabs of the page asked for", () => {
    const tabs = [tab({}), tab({ key: "gw:other", page: "elsewhere" })];
    const wrapper = ({ children }: { children: ReactNode }) => (
      <PageTabsProvider value={tabs}>{children}</PageTabsProvider>
    );
    const { result } = renderHook(() => usePageTabs("llm-provider"), { wrapper });
    expect(result.current.map((t) => t.key)).toEqual(["gw:deploy"]);
  });

  it("says what a locked tab needs turned on", () => {
    render(
      <LockedPageTab
        tab={tab({ requires: { type: "config-module", module: "AI Gateway" } })}
      />,
    );
    expect(screen.getByText("Deployment requires the AI Gateway module")).toBeInTheDocument();
    expect(screen.getByText(/not enabled for this deployment/)).toBeInTheDocument();
  });
});
