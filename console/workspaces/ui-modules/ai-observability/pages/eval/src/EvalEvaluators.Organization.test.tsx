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

import type { ReactNode } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useListEvaluators: vi.fn(),
  useDeleteCustomEvaluator: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
  useResourceAccess: vi.fn(),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  getErrorMessage: (error: unknown) => String(error),
  isListEmpty: (p: { isLoading?: boolean; count: number; isFiltered?: boolean }) =>
    !p.isLoading && p.count === 0 && !p.isFiltered,
  useConfirmationDialog: () => ({ addConfirmation: vi.fn() }),
}));
vi.mock("@agent-management-platform/views", () => ({
  PageLayout: (p: { title: ReactNode; actions?: ReactNode; children: ReactNode }) => (
    <div>
      <h1>{p.title}</h1>
      {p.actions}
      {p.children}
    </div>
  ),
}));
vi.mock("./subComponents/JudgeConnectionDrawer", () => ({
  JUDGE_CONNECTION_PARAM: "judgeConnection",
  JudgeConnectionDrawer: (p: { open: boolean; onClose: () => void }) =>
    p.open ? <button onClick={p.onClose}>close judge drawer</button> : null,
}));

import { useDeleteCustomEvaluator, useListEvaluators } from "@agent-management-platform/api-client";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import { EvalEvaluatorsOrganization } from "./EvalEvaluators.Organization";

const CODE_EVALUATOR = {
  identifier: "my-check",
  displayName: "My check",
  type: "code",
  level: "trace",
  isBuiltin: false,
  tags: [],
};

function grant(granted: string[], write: boolean) {
  vi.mocked(useFeatureAccess).mockImplementation((feature: string) => granted.includes(feature));
  vi.mocked(useResourceAccess).mockReturnValue({
    canRead: true,
    canWrite: write,
  } as unknown as ReturnType<typeof useResourceAccess>);
}

function Search() {
  return <div>{`search ${useLocation().search}`}</div>;
}

const renderPage = (entry = "/org/default/evaluators") =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={[entry]}>
        <Routes>
          <Route
            path="/org/:orgId/evaluators"
            element={
              <>
                <EvalEvaluatorsOrganization />
                <Search />
              </>
            }
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

describe("EvalEvaluatorsOrganization", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(useListEvaluators).mockReturnValue({
      data: { evaluators: [CODE_EVALUATOR], total: 1 },
      isLoading: false,
      error: null,
    } as unknown as ReturnType<typeof useListEvaluators>);
    vi.mocked(useDeleteCustomEvaluator).mockReturnValue({
      mutate: vi.fn(),
      error: null,
      reset: vi.fn(),
    } as unknown as ReturnType<typeof useDeleteCustomEvaluator>);
  });

  it("opens and closes the judge connection drawer for a judge admin", () => {
    grant(["judge_manage"], false);
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Judge connection" }));
    expect(screen.getByText("search ?judgeConnection=open")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "close judge drawer" }));
    expect(screen.getByText("search")).toBeInTheDocument();
  });

  it("opens the drawer from a link that asks for it", () => {
    grant(["judge_manage"], false);
    renderPage("/org/default/evaluators?judgeConnection=open");
    expect(screen.getByRole("button", { name: "close judge drawer" })).toBeInTheDocument();
  });

  it("hides the judge connection from everyone else, even from the link", () => {
    grant([], true);
    renderPage("/org/default/evaluators?judgeConnection=open");
    expect(screen.queryByRole("button", { name: "Judge connection" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "close judge drawer" })).not.toBeInTheDocument();
  });

  it("lets only a code writer edit or delete a code evaluator", () => {
    grant([], true);
    const { unmount } = renderPage();
    expect(screen.getByText("My check")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
    unmount();
    grant(["evaluator_write_code"], true);
    renderPage();
    expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
  });

  it("says when a delete fails", () => {
    grant([], true);
    vi.mocked(useDeleteCustomEvaluator).mockReturnValue({
      mutate: vi.fn(),
      error: { message: "still used by a monitor" },
      reset: vi.fn(),
    } as unknown as ReturnType<typeof useDeleteCustomEvaluator>);
    renderPage();
    expect(screen.getByText("still used by a monitor")).toBeInTheDocument();
  });
});
