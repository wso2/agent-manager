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

import { fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../../test-utils/render";
import { TIME_RANGE_OPTIONS, TimeRangeSelector } from "./TimeRangeSelector";

afterEach(() => {
    vi.useRealTimers();
});

describe("TimeRangeSelector custom range", () => {
    // The pickers' hidden inputs take typed text, as autofill does.
    const pickerInputs = () =>
        Array.from(document.querySelectorAll<HTMLInputElement>("input.MuiPickersInputBase-input"));

    it("applies the last hour by default and refuses a start that isn't before the end", () => {
        vi.useFakeTimers({ toFake: ["Date"] });
        vi.setSystemTime(new Date(2026, 11, 3, 12, 0));
        const onCustomRangeApply = vi.fn();
        renderWithProviders(
            <TimeRangeSelector
                preset="1h"
                options={TIME_RANGE_OPTIONS}
                onPresetChange={vi.fn()}
                onCustomRangeApply={onCustomRangeApply}
            />,
        );

        fireEvent.mouseDown(screen.getByRole("combobox"));
        fireEvent.click(screen.getByRole("option", { name: "Custom time range" }));
        const apply = screen.getByRole("button", { name: "Apply" });
        expect(apply).toBeEnabled();

        const [start] = pickerInputs();
        fireEvent.change(start, { target: { value: "12/03/2026 12:00 PM" } });
        expect(apply).toBeDisabled();
        fireEvent.change(start, { target: { value: "12/03/2026 10:00 AM" } });
        fireEvent.click(apply);
        expect(onCustomRangeApply).toHaveBeenCalledWith(
            new Date(2026, 11, 3, 10, 0).toISOString(),
            new Date(2026, 11, 3, 12, 0).toISOString(),
        );
    });
});
