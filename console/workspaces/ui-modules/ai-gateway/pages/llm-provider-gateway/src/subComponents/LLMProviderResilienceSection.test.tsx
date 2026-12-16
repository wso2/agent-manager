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

import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { managedLockReason } from "@agent-management-platform/shared-component";
import { managedByGateway, makeProvider, renderWithProviders } from "../__test__/renderWithProviders";
import { LLMProviderResilienceSection } from "./LLMProviderResilienceSection";

const onUpdate = vi.fn();

const renderSection = (access: Record<string, boolean> = {}) =>
  renderWithProviders(
    <LLMProviderResilienceSection
      providerData={makeProvider({ resilience: { timeout: "30s" } })}
      onUpdate={onUpdate}
      isUpdating={false}
    />,
    { access },
  );

beforeEach(() => {
  onUpdate.mockReset().mockResolvedValue(makeProvider());
});

describe("LLMProviderResilienceSection", () => {
  it("saves the gateway's timeouts for the provider", async () => {
    renderSection();
    fireEvent.click(screen.getByText("Resilience"));
    expect(screen.getByLabelText("Request Timeout")).toHaveValue("30s");
    fireEvent.change(screen.getByLabelText("Idle Timeout"), { target: { value: "5m" } });
    fireEvent.click(screen.getByRole("button", { name: "Save timeouts" }));
    await waitFor(() =>
      expect(onUpdate).toHaveBeenCalledWith({ resilience: { timeout: "30s", idleTimeout: "5m" } }),
    );
  });

  it("refuses a value that is not a duration", () => {
    renderSection();
    fireEvent.click(screen.getByText("Resilience"));
    fireEvent.change(screen.getByLabelText("Request Timeout"), { target: { value: "ten" } });
    expect(screen.getByText("Enter a duration like 5s, 500ms, or 1m")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save timeouts" })).toBeDisabled();
  });

  it("is read only without write access", () => {
    renderSection({ llm_provider_gateway_write: false });
    expect(screen.queryByRole("button", { name: "Save timeouts" })).not.toBeInTheDocument();
  });
});

describe("LLMProviderResilienceSection of a managed provider", () => {
  const renderManaged = (managed?: typeof managedByGateway) =>
    renderWithProviders(
      <LLMProviderResilienceSection
        providerData={makeProvider({ resilience: { timeout: "30s" }, managed })}
        onUpdate={onUpdate}
        isUpdating={false}
      />,
    );

  it("disables the fields and hides Save, leaving the lock notice to the Deployment tab", () => {
    renderManaged(managedByGateway);
    fireEvent.click(screen.getByText("Resilience"));
    expect(screen.getByLabelText("Request Timeout")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save timeouts" })).not.toBeInTheDocument();
    expect(screen.queryByText(managedLockReason(managedByGateway))).not.toBeInTheDocument();
  });

  it("is unchanged without managed", () => {
    renderManaged();
    fireEvent.click(screen.getByText("Resilience"));
    expect(screen.getByLabelText("Request Timeout")).toBeEnabled();
    expect(screen.getByRole("button", { name: "Save timeouts" })).toBeInTheDocument();
    expect(screen.queryByText(/^Managed by/)).not.toBeInTheDocument();
  });
});
