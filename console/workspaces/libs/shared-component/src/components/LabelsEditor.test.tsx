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

import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, it, expect, vi } from "vitest";
import { LabelsEditor } from "./LabelsEditor";

/** The editor in a parent that keeps its labels, as the forms do. */
function Harness({
  initial = {},
  onChange,
  onValidityChange,
}: {
  initial?: Record<string, string>;
  onChange: (labels: Record<string, string>) => void;
  onValidityChange?: (hasErrors: boolean) => void;
}) {
  const [labels, setLabels] = useState(initial);
  return (
    <LabelsEditor
      value={labels}
      onValidityChange={onValidityChange}
      onChange={(next) => {
        setLabels(next);
        onChange(next);
      }}
    />
  );
}

describe("LabelsEditor", () => {
  it("shows key and value fields on Add label, and the label takes effect as it is typed", () => {
    const onChange = vi.fn();
    render(<Harness onChange={onChange} />);

    fireEvent.click(screen.getByRole("button", { name: "Add label" }));
    fireEvent.change(screen.getByLabelText("Label 1 key"), { target: { value: "env" } });
    fireEvent.change(screen.getByLabelText("Label 1 value"), { target: { value: "prod" } });

    expect(onChange).toHaveBeenLastCalledWith({ env: "prod" });
    // No confirm step: the only button besides remove is still "Add label".
    expect(screen.queryByRole("button", { name: "Add" })).toBeNull();
  });

  it("leaves out a row with an error until it is fixed", () => {
    const onChange = vi.fn();
    render(<Harness initial={{ env: "prod" }} onChange={onChange} />);

    fireEvent.click(screen.getByRole("button", { name: "Add label" }));
    fireEvent.change(screen.getByLabelText("Label 2 key"), { target: { value: "env" } });
    expect(screen.getByText("A label with this key already exists")).toBeTruthy();
    expect(onChange).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText("Label 2 key"), { target: { value: "team" } });
    expect(onChange).toHaveBeenLastCalledWith({ env: "prod", team: "" });
  });

  it("removes a label with its row", () => {
    const onChange = vi.fn();
    render(<Harness initial={{ env: "prod", team: "core" }} onChange={onChange} />);

    fireEvent.click(screen.getByRole("button", { name: "Delete label 1" }));

    expect(onChange).toHaveBeenLastCalledWith({ team: "core" });
    expect(screen.getByLabelText("Label 1 key")).toHaveProperty("value", "team");
  });

  it("reports a row with an error, so a form can block saving, and clears it when fixed", () => {
    const onValidityChange = vi.fn();
    render(<Harness onChange={vi.fn()} onValidityChange={onValidityChange} />);
    expect(onValidityChange).toHaveBeenLastCalledWith(false);

    fireEvent.click(screen.getByRole("button", { name: "Add label" }));
    // An empty row isn't an error: it isn't a label yet.
    expect(onValidityChange).toHaveBeenLastCalledWith(false);
    fireEvent.change(screen.getByLabelText("Label 1 key"), { target: { value: "env-" } });
    expect(onValidityChange).toHaveBeenLastCalledWith(true);

    fireEvent.change(screen.getByLabelText("Label 1 key"), { target: { value: "env" } });
    expect(onValidityChange).toHaveBeenLastCalledWith(false);
  });
});
