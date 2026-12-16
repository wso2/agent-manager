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
import { MemoryRouter, useLocation } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { ConfigureInstrumentationButton } from "./ConfigureInstrumentationButton";

const BASE = "/org/o/project/p/agents/a";
const ids = { orgId: "o", projectId: "p", agentId: "a", envId: "dev" };

const Where = () => {
  const location = useLocation();
  return <div data-testid="where">{location.pathname + location.search}</div>;
};

const renderButton = (external: boolean, variant: "text" | "outlined" = "text") =>
  render(
    <MemoryRouter initialEntries={[`${BASE}?env=dev`]}>
      <ConfigureInstrumentationButton {...ids} external={external} variant={variant} />
      <Where />
    </MemoryRouter>,
  );

describe("ConfigureInstrumentationButton", () => {
  it("opens the Set up agent drawer for an external agent, keeping the URL's other params", () => {
    renderButton(true);

    fireEvent.click(screen.getByRole("button", { name: "Configure instrumentation" }));

    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}?env=dev&setup=true`);
  });

  it("shows nothing for a platform-hosted agent, which the platform traces", () => {
    renderButton(false);

    expect(
      screen.queryByRole("button", { name: "Configure instrumentation" }),
    ).not.toBeInTheDocument();
  });

  it("takes the header's variant", () => {
    renderButton(true, "outlined");

    expect(screen.getByRole("button", { name: "Configure instrumentation" })).toHaveClass(
      "MuiButton-outlined",
    );
  });
});
