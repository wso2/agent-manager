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

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/views", () => ({
  PageLayout: ({ title, children }: { title: string; children: React.ReactNode }) => (
    <div>
      <h1>{title}</h1>
      {children}
    </div>
  ),
  StateNotice: ({ title }: { title: string }) => <div>{title}</div>,
}));

import { ResourceLoadState } from "./ResourceLoadState";

describe("ResourceLoadState", () => {
  it("shows a labelled spinner while the resource loads", () => {
    render(
      <MemoryRouter>
        <ResourceLoadState title="Model" backHref="/models" backLabel="Back" isLoading />
      </MemoryRouter>,
    );
    expect(screen.getByRole("progressbar", { name: "Loading page" })).toBeInTheDocument();
  });

  it("shows the load error when the request failed", () => {
    render(
      <MemoryRouter>
        <ResourceLoadState
          title="Model"
          backHref="/models"
          backLabel="Back"
          isLoading={false}
          error={new Error("boom")}
        />
      </MemoryRouter>,
    );
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    expect(screen.getByText("Model could not be loaded")).toBeInTheDocument();
  });
});
