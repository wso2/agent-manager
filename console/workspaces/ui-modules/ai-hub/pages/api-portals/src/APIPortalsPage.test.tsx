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
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { OrgAPIPortals } from "./APIPortalsPage";

vi.mock("./APIPortalsList", () => ({ APIPortalsList: () => <p>list</p> }));
vi.mock("./APIPortalEditor", () => ({ APIPortalEditor: () => <p>editor</p> }));
vi.mock("./APIPortalDetail", () => ({ APIPortalDetail: () => <p>detail</p> }));

const at = (path: string) =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/org/:orgId/api-portals/*" element={<OrgAPIPortals />} />
      </Routes>
    </MemoryRouter>,
  );

describe("OrgAPIPortals", () => {
  it.each([
    ["/org/acme/api-portals", "list"],
    ["/org/acme/api-portals/create", "editor"],
    ["/org/acme/api-portals/partners", "detail"],
    ["/org/acme/api-portals/partners/edit", "editor"],
    ["/org/acme/api-portals/partners/edit/more", "list"],
  ])("%s opens the %s", (path, page) => {
    at(path);
    expect(screen.getByText(page)).toBeInTheDocument();
  });
});
