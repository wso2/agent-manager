/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { InputInterface } from "./InputInterface";
import type { CreateAgentFormValues } from "../form/schema";

// The health check fields pull in the API client and its auth config; these tests do not use them.
vi.mock("@agent-management-platform/shared-component", () => ({ HealthCheckFields: () => null }));

// The create form starts every agent with a base path of "/", the custom API default.
function Harness() {
  const [formData, setFormData] = useState<CreateAgentFormValues>({
    interfaceType: "DEFAULT",
    basePath: "/",
    port: 9099,
  } as unknown as CreateAgentFormValues);
  return (
    <>
      <InputInterface
        formData={formData}
        setFormData={setFormData}
        errors={{}}
        setFieldError={() => undefined}
        validateField={() => undefined}
      />
      <output data-testid="basePath">{JSON.stringify(formData.basePath)}</output>
    </>
  );
}

describe("InputInterface for an A2A agent", () => {
  // Inheriting "/" would publish both bindings at the root and break an agent
  // serving /rpc and /rest.
  it("clears the inherited base path when A2A is chosen", () => {
    render(<Harness />);

    fireEvent.click(screen.getByText("A2A agent"));

    expect(screen.getByTestId("basePath").textContent).toBe('""');
    expect(screen.getByText(/JSON-RPC at/).textContent).toContain("/rpc");
    expect(screen.getByText(/JSON-RPC at/).textContent).toContain("/rest");
  });

  it("shows both transports at the base path once one is typed", () => {
    render(<Harness />);
    fireEvent.click(screen.getByText("A2A agent"));

    fireEvent.change(screen.getByLabelText("Base Path (optional)"), { target: { value: "/v1" } });

    expect(screen.getByText(/Both A2A transports at/).textContent).toContain("/v1");
  });

  it("keeps the typed base path when A2A is clicked again", () => {
    render(<Harness />);
    fireEvent.click(screen.getByText("A2A agent"));
    fireEvent.change(screen.getByLabelText("Base Path (optional)"), { target: { value: "/v1" } });

    fireEvent.click(screen.getByText("A2A agent"));

    expect(screen.getByTestId("basePath").textContent).toBe('"/v1"');
  });
});
