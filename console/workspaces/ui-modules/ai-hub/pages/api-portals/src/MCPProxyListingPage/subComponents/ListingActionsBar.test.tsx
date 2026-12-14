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
import {
  DraftActionsBar,
  PublishedActionsBar,
  type DraftActionsBarProps,
} from "./ListingActionsBar";

const draft = (over: Partial<DraftActionsBarProps> = {}): DraftActionsBarProps => ({
  isLive: false,
  canDeprecate: false,
  canSaveDraft: true,
  canPublish: true,
  saving: false,
  publishing: false,
  deprecating: false,
  unpublishing: false,
  onSaveDraft: vi.fn(),
  onPublish: vi.fn(),
  onDeprecate: vi.fn(),
  onUnpublish: vi.fn(),
  ...over,
});

describe("DraftActionsBar", () => {
  it("shows only Save draft to someone who may edit drafts but not publish", () => {
    render(<DraftActionsBar {...draft({ showPublish: false })} />);
    expect(screen.getByRole("button", { name: "Save draft" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: /publish/i })).toBeNull();
  });
  it("publishes from the main button; the arrow is off with nothing else to pick", () => {
    const props = draft();
    render(<DraftActionsBar {...props} />);
    fireEvent.click(screen.getByRole("button", { name: "Publish" }));
    expect(props.onPublish).toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "More publish actions" })).toBeDisabled();
  });

  it("reads Republish once live, and arms Deprecate from the menu instead of running it", () => {
    const props = draft({ isLive: true, canDeprecate: true });
    render(<DraftActionsBar {...props} />);
    expect(screen.getByRole("button", { name: "Republish" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "More publish actions" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Deprecate" }));
    expect(props.onDeprecate).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Deprecate" }));
    expect(props.onDeprecate).toHaveBeenCalled();
  });

  it("shows a spinner and the running label, at a fixed width", () => {
    render(<DraftActionsBar {...draft({ publishing: true })} />);
    const button = screen.getByRole("button", { name: /Publishing…/ });
    expect(button).toBeDisabled();
    expect(button.querySelector(".MuiCircularProgress-root")).not.toBeNull();
    // Every label sits in the same grid cell; only the current one is visible.
    expect(button).toHaveTextContent("Publish");
    expect(screen.queryByRole("button", { name: "Publish" })).not.toBeInTheDocument();
  });
});

describe("PublishedActionsBar", () => {
  it("unpublishes from the main button, with Deprecate behind the arrow", () => {
    const onUnpublish = vi.fn();
    const onDeprecate = vi.fn();
    render(
      <PublishedActionsBar
        canDeprecate
        deprecating={false}
        unpublishing={false}
        onDeprecate={onDeprecate}
        onUnpublish={onUnpublish}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Unpublish" }));
    expect(onUnpublish).toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "More publish actions" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Deprecate" }));
    fireEvent.click(screen.getByRole("button", { name: "Deprecate" }));
    expect(onDeprecate).toHaveBeenCalled();
  });

  it("turns the arrow off once deprecated", () => {
    render(
      <PublishedActionsBar
        canDeprecate={false}
        deprecating={false}
        unpublishing={false}
        onDeprecate={vi.fn()}
        onUnpublish={vi.fn()}
      />,
    );
    expect(screen.getByRole("button", { name: "More publish actions" })).toBeDisabled();
  });
});
