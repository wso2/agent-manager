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
const claimNames = ["oid", "tid"];
const jwt = (payload: unknown) =>
  `e30.${Buffer.from(JSON.stringify(payload)).toString("base64url")}.c2ln`;
const paste = (payload: unknown) =>
  fireEvent.change(screen.getByLabelText("Token"), { target: { value: jwt(payload) } });
const apply = () => screen.getByRole("button", { name: "Use these values" });

describe("FillFromTokenDrawer", () => {
  it("keeps the token while trust is rechecked, but blocks applying it", async () => {
    const onApply = vi.fn();
    const props = { issuer, claimNames, onClose: vi.fn(), onApply };
    const { rerender } = render(<FillFromTokenDrawer open canApply {...props} />);
    const token = { iss: issuer, oid: "object", tid: "tenant" };
    paste(token);
    await screen.findByText(/oid: object/, {}, { timeout: 2000 });
    rerender(<FillFromTokenDrawer open canApply={false} {...props} />);
    expect(screen.getByLabelText("Token")).toHaveValue(jwt(token));
    expect(apply()).toBeDisabled();
    rerender(<FillFromTokenDrawer open canApply {...props} />);
    fireEvent.click(apply());
    expect(onApply).toHaveBeenCalledOnce();
  });
  it("copies only the provider's claims, in its order, without network or storage", async () => {
    const onApply = vi.fn();
    const close = vi.fn();
    const network = vi.spyOn(globalThis, "fetch");
    const storage = vi.spyOn(Storage.prototype, "setItem");
    render(
      <FillFromTokenDrawer
        open
        canApply
        issuer={issuer}
        claimNames={claimNames}
        onClose={close}
        onApply={onApply}
      />,
    );
    expect(screen.getByText(/signature is not verified/)).toBeInTheDocument();
    expect(apply()).toBeDisabled();
    paste({ iss: issuer, tid: "tenant", sub: "agent", roles: "admin", oid: "object" });
    await screen.findByText(/oid: object/, {}, { timeout: 2000 });
    expect(screen.queryByText(/sub: agent/)).not.toBeInTheDocument();
    fireEvent.click(apply());
    expect(onApply).toHaveBeenCalledWith([
      { claim: "oid", value: "object" },
      { claim: "tid", value: "tenant" },
    ]);
    expect(close).toHaveBeenCalledOnce();
    expect(network).not.toHaveBeenCalled();
    expect(storage).not.toHaveBeenCalled();
    network.mockRestore();
    storage.mockRestore();
  });
  it("names the claims a token lacks and offers nothing to apply", async () => {
    render(
      <FillFromTokenDrawer
        open
        canApply
        issuer={issuer}
        claimNames={claimNames}
        onClose={vi.fn()}
        onApply={vi.fn()}
      />,
    );
    paste({ iss: issuer, oid: "object", exp: 1 });
    await screen.findByText(/no usable tid claim/, {}, { timeout: 2000 });
    expect(apply()).toBeDisabled();
  });
  it("clears token, results and errors on close and issuer change", async () => {
    const props = { issuer, claimNames, canApply: true, onClose: vi.fn(), onApply: vi.fn() };
    const { rerender } = render(<FillFromTokenDrawer open {...props} />);
    paste({ iss: issuer, oid: "object", tid: "tenant" });
    await screen.findByText(/oid: object/, {}, { timeout: 2000 });
    rerender(<FillFromTokenDrawer open={false} {...props} />);
    rerender(<FillFromTokenDrawer open {...props} />);
    expect(screen.getByLabelText("Token")).toHaveValue("");
    expect(screen.queryByText(/oid: object/)).not.toBeInTheDocument();
    paste({ iss: "wrong" });
    await screen.findByText(/must exactly match/, {}, { timeout: 2000 });
    rerender(<FillFromTokenDrawer open {...props} issuer="https://other.example.com" />);
    expect(screen.getByLabelText("Token")).toHaveValue("");
    expect(screen.queryByText(/must exactly match/)).not.toBeInTheDocument();
    expect(apply()).toBeDisabled();
  });
  it("clears results when the token changes, and supports drawer close", async () => {
    const close = vi.fn();
    render(
      <FillFromTokenDrawer
        open
        canApply
        issuer={issuer}
        claimNames={claimNames}
        onClose={close}
        onApply={vi.fn()}
      />,
    );
    paste({ iss: issuer, oid: "object", tid: "tenant" });
    await screen.findByText(/oid: object/, {}, { timeout: 2000 });
    fireEvent.change(screen.getByLabelText("Token"), { target: { value: "invalid" } });
    expect(screen.queryByText(/oid: object/)).not.toBeInTheDocument();
    await screen.findByText(/three base64url/, {}, { timeout: 2000 });
    fireEvent.click(screen.getByRole("button", { name: /close/i }));
    expect(close).toHaveBeenCalledOnce();
  });
});
