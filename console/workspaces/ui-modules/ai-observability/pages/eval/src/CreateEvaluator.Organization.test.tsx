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
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes } from "react-router-dom";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useCreateCustomEvaluator: () => ({ mutate: vi.fn(), isPending: false, error: null }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
  useResourceAccess: vi.fn(),
}));
vi.mock("@agent-management-platform/views", () => ({
  PageLayout: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));
vi.mock("./subComponents/EvaluatorForm", () => ({
  EvaluatorForm: ({ allowCode }: { allowCode: boolean }) => (
    <div>{allowCode ? "code allowed" : "code blocked"}</div>
  ),
}));

import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import { CreateEvaluatorOrganization } from "./CreateEvaluator.Organization";

function grant({ write, writeCode }: { write: boolean; writeCode: boolean }) {
  vi.mocked(useResourceAccess).mockReturnValue({
    canRead: true,
    canWrite: write,
  } as unknown as ReturnType<typeof useResourceAccess>);
  vi.mocked(useFeatureAccess).mockImplementation(
    (feature: string) => feature === "evaluator_write_code" && writeCode,
  );
}

const renderPage = () =>
  render(
    <MemoryRouter initialEntries={["/org/default/evaluators/create"]}>
      <Routes>
        <Route path="/org/:orgId/evaluators/create" element={<CreateEvaluatorOrganization />} />
        <Route path="/org/:orgId/evaluators" element={<div>evaluator list</div>} />
      </Routes>
    </MemoryRouter>,
  );

describe("CreateEvaluatorOrganization permission gates", () => {
  beforeEach(() => vi.clearAllMocks());

  it("sends a user without evaluator write back to the list", () => {
    grant({ write: false, writeCode: false });
    renderPage();
    expect(screen.getByText("evaluator list")).toBeInTheDocument();
  });

  it("blocks code evaluators without the code permission", () => {
    grant({ write: true, writeCode: false });
    renderPage();
    expect(screen.getByText("code blocked")).toBeInTheDocument();
  });

  it("allows code evaluators with the code permission", () => {
    grant({ write: true, writeCode: true });
    renderPage();
    expect(screen.getByText("code allowed")).toBeInTheDocument();
  });
});
