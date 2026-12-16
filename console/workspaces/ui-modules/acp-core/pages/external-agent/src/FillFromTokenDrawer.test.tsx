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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { FillFromTokenDrawer } from "./FillFromTokenDrawer";
vi.mock("@agent-management-platform/views", () => ({
  DrawerWrapper: ({ open, children }: { open: boolean; children: React.ReactNode }) =>
    open ? <div>{children}</div> : null,
  DrawerHeader: ({ onClose }: { onClose: () => void }) => <button onClick={onClose}>Close</button>,
  DrawerContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  TextInput: ({
    label,
    maxLength,
    hideCharacterCount,
    multiline,
    minRows,
    ...props
  }: {
    label: string;
    maxLength?: number;
    hideCharacterCount?: boolean;
    multiline?: boolean;
    minRows?: number;
  }) => {
    void hideCharacterCount;
    void multiline;
    void minRows;
    return (
      <label>
        {label}
        <textarea maxLength={maxLength} {...props} />
      </label>
    );
  },
}));
const issuer = "https://idp.example.com";
const jwt = (payload: unknown) =>
  `e30.${Buffer.from(JSON.stringify(payload)).toString("base64url")}.c2ln`;
const decode = async (payload: unknown) => {
  fireEvent.change(screen.getByLabelText("Token"), {
    target: { value: jwt(payload) },
  });
  await waitFor(() => expect(screen.getAllByRole("checkbox").length).toBeGreaterThan(0), { timeout: 2000 });
};

describe("FillFromTokenDrawer", () => {
  it("keeps a selected token while trust is rechecked, but blocks applying it", async () => {
    const apply = vi.fn();
    const props = { issuer, onClose: vi.fn(), onApply: apply };
    const { rerender } = render(<FillFromTokenDrawer open canApply {...props} />);
    await decode({ iss: issuer, sub: "agent" });
    fireEvent.click(screen.getByRole("checkbox"));
    rerender(<FillFromTokenDrawer open canApply={false} {...props} />);
    expect(screen.getByLabelText("Token")).toHaveValue(jwt({ iss: issuer, sub: "agent" }));
    expect(screen.getByRole("checkbox")).toBeChecked();
    expect(screen.getByRole("button", { name: "Use selected claims" })).toBeDisabled();
    rerender(<FillFromTokenDrawer open canApply {...props} />);
    fireEvent.click(screen.getByRole("button", { name: "Use selected claims" }));
    expect(apply).toHaveBeenCalledOnce();
  });
  it("copies only selected claims without network or storage", async () => {
    const apply = vi.fn(),
      close = vi.fn();
    const network = vi.spyOn(globalThis, "fetch");
    const storage = vi.spyOn(Storage.prototype, "setItem");
    render(<FillFromTokenDrawer open canApply issuer={issuer} onClose={close} onApply={apply} />);
    expect(screen.getByText(/signature is not verified/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Use selected claims" })).toBeDisabled();
    await decode({ iss: issuer, sub: "agent", roles: "admin", oid: "object" });
    fireEvent.click(screen.getByRole("checkbox", { name: /sub: agent/ }));
    fireEvent.click(screen.getByRole("button", { name: "Use selected claims" }));
    expect(apply).toHaveBeenCalledWith([{ claim: "sub", value: "agent" }]);
    expect(close).toHaveBeenCalledOnce();
    expect(network).not.toHaveBeenCalled();
    expect(storage).not.toHaveBeenCalled();
    network.mockRestore();
    storage.mockRestore();
  });
  it("clears token, results, selection and errors on close and issuer change", async () => {
    const props = { issuer, canApply: true, onClose: vi.fn(), onApply: vi.fn() };
    const { rerender } = render(<FillFromTokenDrawer open {...props} />);
    await decode({ iss: issuer, sub: "agent" });
    fireEvent.click(screen.getByRole("checkbox"));
    rerender(<FillFromTokenDrawer open={false} {...props} />);
    rerender(<FillFromTokenDrawer open {...props} />);
    expect(screen.getByLabelText("Token")).toHaveValue("");
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Token"), { target: { value: jwt({ iss: "wrong" }) } });
    await screen.findByText(/must exactly match/, {}, { timeout: 2000 });
    rerender(<FillFromTokenDrawer open {...props} issuer="https://other.example.com" />);
    expect(screen.getByLabelText("Token")).toHaveValue("");
    expect(screen.queryByText(/must exactly match/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Use selected claims" })).toBeDisabled();
  });
  it("limits selection to ten and clears results when token changes", async () => {
    render(
      <FillFromTokenDrawer open canApply issuer={issuer} onClose={vi.fn()} onApply={vi.fn()} />,
    );
    await decode({
      iss: issuer,
      ...Object.fromEntries(Array.from({ length: 11 }, (_, i) => [`c${i}`, "a"])),
    });
    const boxes = screen.getAllByRole("checkbox");
    boxes.slice(0, 10).forEach((box) => fireEvent.click(box));
    expect(boxes[10]).toBeDisabled();
    fireEvent.click(boxes[0]);
    expect(boxes[10]).toBeEnabled();
    fireEvent.change(screen.getByLabelText("Token"), {
      target: { value: "invalid" },
    });
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    await screen.findByText(/three base64url/, {}, { timeout: 2000 });
  });
  it("explains tokens without eligible strings and supports drawer close", async () => {
    const close = vi.fn();
    render(<FillFromTokenDrawer open canApply issuer={issuer} onClose={close} onApply={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Token"), { target: { value: jwt({ iss: issuer, exp: 1 }) } });
    await screen.findByText(/No eligible string claims/, {}, { timeout: 2000 });
    fireEvent.click(screen.getByRole("button", { name: /close/i }));
    expect(close).toHaveBeenCalledOnce();
  });
});
