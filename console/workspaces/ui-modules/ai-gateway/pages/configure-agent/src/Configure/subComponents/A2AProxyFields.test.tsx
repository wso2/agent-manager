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
import { A2AProxyFields } from "./A2AProxyFields";

const replacing = { enabled: true, header: "X-Key", value: "typed", secret: "replace" as const };

const renderFields = (hasStoredSecret: boolean, onChange = vi.fn()) => {
  render(
    <A2AProxyFields
      draft={replacing}
      onChange={onChange}
      hasStoredSecret={hasStoredSecret}
      error={null}
    />,
  );
  return onChange;
};

describe("A2AProxyFields", () => {
  it("lets a stored secret's replacement be undone", () => {
    const onChange = renderFields(true);
    fireEvent.click(screen.getByRole("button", { name: "Keep stored value" }));
    expect(onChange).toHaveBeenCalledWith({ ...replacing, secret: "keep", value: "" });
  });

  it("offers no way back when no secret is stored", () => {
    renderFields(false);
    expect(screen.queryByRole("button", { name: "Keep stored value" })).not.toBeInTheDocument();
  });
});
