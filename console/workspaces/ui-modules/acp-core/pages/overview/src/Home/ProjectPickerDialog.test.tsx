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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ProjectPickerDialog } from "./ProjectPickerDialog";

const projects = [
  { name: "default", displayName: "Default Project" },
  { name: "support", displayName: "Support" },
];

const renderDialog = (onContinue = vi.fn(), onClose = vi.fn()) =>
  render(
    <ProjectPickerDialog
      open
      projects={projects}
      actionLabel="Register an agent"
      onContinue={onContinue}
      onClose={onClose}
    />,
  );

describe("ProjectPickerDialog", () => {
  it("starts on the first project and continues with it", () => {
    const onContinue = vi.fn();
    renderDialog(onContinue);
    expect(screen.getByRole("dialog", { name: "Choose a project" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Project" })).toHaveTextContent("Default Project");
    fireEvent.click(screen.getByRole("button", { name: "Register an agent" }));
    expect(onContinue).toHaveBeenCalledWith("default");
  });

  it("continues with the project the user picks", () => {
    const onContinue = vi.fn();
    renderDialog(onContinue);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Project" }));
    fireEvent.click(within(screen.getByRole("listbox")).getByText("Support"));
    fireEvent.click(screen.getByRole("button", { name: "Register an agent" }));
    expect(onContinue).toHaveBeenCalledWith("support");
  });

  it("keeps the user's choice when the project list refreshes while open", () => {
    const onContinue = vi.fn();
    const { rerender } = renderDialog(onContinue);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Project" }));
    fireEvent.click(within(screen.getByRole("listbox")).getByText("Support"));
    // A refetch hands over a new list with the same projects.
    rerender(
      <ProjectPickerDialog
        open
        projects={projects.map((p) => ({ ...p }))}
        actionLabel="Register an agent"
        onContinue={onContinue}
        onClose={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Register an agent" }));
    expect(onContinue).toHaveBeenCalledWith("support");
  });

  it("closes without choosing on Cancel", () => {
    const onContinue = vi.fn();
    const onClose = vi.fn();
    renderDialog(onContinue, onClose);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalled();
    expect(onContinue).not.toHaveBeenCalled();
  });
});
