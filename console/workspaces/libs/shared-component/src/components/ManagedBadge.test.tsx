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

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { ManagedStatus } from "@agent-management-platform/types";
import { ManagedBadge, managedLockReason } from "./ManagedBadge";

const managed: ManagedStatus = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "prod-eu",
  editableFields: ["description"],
};

describe("managedLockReason", () => {
  it("names the gateway a gateway import came from", () => {
    expect(managedLockReason(managed)).toBe(
      'Managed by the gateway "prod-eu". Change or remove it there.',
    );
  });

  it("names another module and its source", () => {
    expect(
      managedLockReason({ ...managed, manager: "catalog-sync", managerDisplayName: "Catalog Sync" }),
    ).toBe("Managed by Catalog Sync from prod-eu. Change or remove it there.");
  });

  it("says the resource stays locked while its module is off", () => {
    expect(managedLockReason({ ...managed, managerActive: false })).toMatch(
      /AI Gateway is off; it stays locked\.$/,
    );
  });
});

describe("ManagedBadge", () => {
  it("shows a gateway import, with its source and the reason on hover", async () => {
    render(
      <ThemeProvider theme={createTheme()}>
        <ManagedBadge managed={managed} />
      </ThemeProvider>,
    );
    const chip = screen.getByText("Gateway import");
    fireEvent.mouseOver(chip);
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      'Managed by the gateway "prod-eu". Change or remove it there.',
    );
  });

  it("names another module and its source", () => {
    render(
      <ThemeProvider theme={createTheme()}>
        <ManagedBadge
          managed={{ ...managed, manager: "catalog-sync", managerDisplayName: "Catalog Sync" }}
        />
      </ThemeProvider>,
    );
    expect(screen.getByText("Managed by Catalog Sync · prod-eu")).toBeInTheDocument();
  });

  it("shows nothing for a resource no module manages", () => {
    const { container } = render(<ManagedBadge />);
    expect(container).toBeEmptyDOMElement();
  });
});
