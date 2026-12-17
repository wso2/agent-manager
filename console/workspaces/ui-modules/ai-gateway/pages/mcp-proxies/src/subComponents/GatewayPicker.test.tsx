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
import { describe, expect, it, vi } from "vitest";
import type { GatewayResponse } from "@agent-management-platform/types";
import { GatewayPicker } from "./GatewayPicker";

const gateway = (name: string, envId: string) =>
  ({ name, displayName: name, environments: [{ id: envId }] }) as GatewayResponse;

describe("GatewayPicker", () => {
  it("replaces the gateway of the same environment and keeps the others", () => {
    const onChange = vi.fn();
    render(
      <GatewayPicker
        gateways={[gateway("a", "dev"), gateway("b", "dev"), gateway("c", "prod")]}
        value={["a", "c"]}
        onChange={onChange}
      />,
    );
    fireEvent.click(screen.getByRole("checkbox", { name: "b" }));
    expect(onChange).toHaveBeenLastCalledWith(["c", "b"]);
    fireEvent.click(screen.getByRole("checkbox", { name: "a" }));
    expect(onChange).toHaveBeenLastCalledWith(["c"]);
  });

  it("shows each gateway's state and address", () => {
    const active = { ...gateway("a", "dev"), status: "ACTIVE", vhost: "gw.example.com" };
    render(
      <GatewayPicker
        gateways={[active as GatewayResponse, gateway("b", "prod")]}
        value={["a"]}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByText("Active · gw.example.com")).toBeInTheDocument();
    expect(screen.getByText("Inactive")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "a" })).toBeChecked();
  });

  it("says where the proxy goes instead of offering a choice of one", () => {
    const only = { ...gateway("a", "dev"), status: "ACTIVE" } as GatewayResponse;
    const view = render(<GatewayPicker gateways={[only]} value={["a"]} onChange={vi.fn()} />);
    expect(screen.getByRole("alert")).toHaveTextContent(/^The MCP proxy will be deployed to a\.$/);
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();

    view.rerender(
      <GatewayPicker gateways={[gateway("a", "dev")]} value={["a"]} onChange={vi.fn()} />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("This gateway is currently inactive.");
  });

  it("shows a failed read as an error, not as having no gateways", () => {
    render(
      <GatewayPicker gateways={[]} error={new Error("boom")} value={[]} onChange={vi.fn()} />,
    );
    expect(screen.getByText(/Couldn't load the gateways: boom/)).toBeInTheDocument();
    expect(screen.queryByText(/No gateway can serve/)).not.toBeInTheDocument();
  });
});
