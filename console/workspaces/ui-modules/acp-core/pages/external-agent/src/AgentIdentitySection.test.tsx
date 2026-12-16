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

import { useState } from "react";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentExternalIdentity } from "@agent-management-platform/types";
import { AgentIdentitySection } from "./AgentIdentitySection";
const state = vi.hoisted(() => ({
  installed: true as boolean | undefined,
  options: [] as unknown[],
  query: {
    data: {
      list: [
        { displayName: "Example", issuer: "https://idp.example.com" },
        { displayName: "Duplicate", issuer: "https://idp.example.com" },
      ],
    },
    isLoading: false,
    isFetching: false,
    error: null as Error | null,
    refetch: vi.fn(),
  },
}));
vi.mock("react-router-dom", () => ({
  useParams: () => ({ orgId: "example" }),
}));
vi.mock("@agent-management-platform/api-client", () => ({
  useListIdentityProviders: (_params: unknown, options: unknown) => {
    state.options.push(options);
    return state.query;
  },
}));
vi.mock("@agent-management-platform/views", () => ({
  DrawerWrapper: ({ open, children }: { open: boolean; children: React.ReactNode }) =>
    open ? <div>{children}</div> : null,
  DrawerHeader: () => null,
  DrawerContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  useIsUIModuleInstalled: () => state.installed,
  StateNotice: ({
    title,
    description,
    actions,
  }: {
    title: string;
    description: string;
    actions?: React.ReactNode;
  }) => (
    <div>
      <h3>{title}</h3>
      <p>{description}</p>
      {actions}
    </div>
  ),
  TextInput: ({
    label,
    select,
    children,
    maxLength,
    hideCharacterCount,
    multiline,
    minRows,
    slotProps,
    ...props
  }: {
    label: string;
    select?: boolean;
    children?: React.ReactNode;
    maxLength?: number;
    hideCharacterCount?: boolean;
    multiline?: boolean;
    minRows?: number;
    slotProps?: unknown;
  }) => {
    void hideCharacterCount;
    void multiline;
    void minRows;
    void slotProps;
    return (
      <label>
        {label}
        {select ? (
          <select {...props}>{children}</select>
        ) : (
          <input maxLength={maxLength} {...props} />
        )}
      </label>
    );
  },
}));
vi.mock("@wso2/oxygen-ui", async (original) => ({
  ...(await original<typeof import("@wso2/oxygen-ui")>()),
  MenuItem: ({
    children,
    value,
    disabled,
  }: {
    children: React.ReactNode;
    value: string;
    disabled?: boolean;
  }) => (
    <option value={value} disabled={disabled}>
      {children}
    </option>
  ),
}));
const identity: AgentExternalIdentity = {
  source: "trusted_idp",
  issuer: "https://idp.example.com",
  claims: [{ claim: "sub", value: "agent" }],
};
function Harness({
  initial,
  validity = vi.fn(),
  disabled = false,
}: {
  initial?: AgentExternalIdentity;
  validity?: (valid: boolean) => void;
  disabled?: boolean;
}) {
  const [value, onChange] = useState(initial);
  return (
    <AgentIdentitySection
      value={value}
      onChange={onChange}
      onValidityChange={validity}
      disabled={disabled}
    />
  );
}
beforeEach(() => {
  state.installed = true;
  state.options = [];
  state.query.isLoading = false;
  state.query.isFetching = false;
  state.query.error = null;
  state.query.data.list = [
    { displayName: "Example", issuer: identity.issuer },
    { displayName: "Duplicate", issuer: identity.issuer },
  ];
  vi.clearAllMocks();
});
describe("AgentIdentitySection", () => {
  it("preserves legacy off state, defaults on, and reports validity", () => {
    const validity = vi.fn();
    render(<Harness validity={validity} />);
    expect(validity).toHaveBeenLastCalledWith(true);
    fireEvent.click(screen.getByRole("switch"));
    expect(screen.getByLabelText("Claim 1")).toHaveValue("sub");
    expect(screen.getByLabelText("Value 1")).toHaveValue("");
    expect(validity).toHaveBeenLastCalledWith(false);
    expect(
      screen.queryByText(/unique identifying claims/),
    ).not.toBeInTheDocument();
    expect(
      within(
        screen.getByRole("group", { name: "Identifying claims" }),
      ).getByRole("button", { name: "Fill from token" }),
    ).toBeInTheDocument();
    fireEvent.blur(screen.getByLabelText("Value 1"));
    expect(screen.getByText(/unique identifying claims/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Identity provider"), {
      target: { value: identity.issuer },
    });
    fireEvent.change(screen.getByLabelText("Value 1"), {
      target: { value: "agent" },
    });
    expect(validity).toHaveBeenLastCalledWith(true);
    expect(
      screen.queryByText(/unique identifying claims/),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch"));
    expect(validity).toHaveBeenLastCalledWith(true);
  });
  it("uses compact icon controls and resets interaction errors when re-enabled", () => {
    render(<Harness />);
    fireEvent.click(screen.getByRole("switch"));
    expect(
      screen.getByRole("button", { name: "Add claim" }),
    ).toHaveTextContent("Add claim");
    expect(
      screen.getByRole("button", { name: "Remove claim 1" }),
    ).not.toHaveTextContent("Remove");
    fireEvent.blur(screen.getByLabelText("Value 1"));
    expect(screen.getByText(/unique identifying claims/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch"));
    fireEvent.click(screen.getByRole("switch"));
    expect(screen.getByLabelText("Claim 1")).toHaveValue("sub");
    expect(
      screen.queryByText(/unique identifying claims/),
    ).not.toBeInTheDocument();
  });
  it("loads identity providers only while identity is on", () => {
    render(<Harness />);
    expect(state.options[state.options.length - 1]).toEqual({ enabled: false });
    fireEvent.click(screen.getByRole("switch"));
    expect(state.options[state.options.length - 1]).toEqual({ enabled: true });
  });
  it("keeps the token drawer mounted during a provider refresh", () => {
    const { rerender } = render(<Harness initial={identity} />);
    fireEvent.click(screen.getByRole("button", { name: "Fill from token" }));
    fireEvent.change(screen.getByLabelText("Token"), {
      target: { value: "pasted token" },
    });
    state.query.isFetching = true;
    rerender(<Harness initial={identity} />);
    expect(screen.getByLabelText("Token")).toHaveValue("pasted token");
  });
  it("does not offer a provider whose issuer an agent identity cannot use", () => {
    state.query.data.list = [
      { displayName: "Example", issuer: identity.issuer },
      { displayName: "With query", issuer: "https://idp.example.com?tenant=a" },
    ];
    render(<Harness initial={identity} />);
    expect(screen.getByRole("option", { name: "Example" })).toBeInTheDocument();
    expect(
      screen.queryByRole("option", { name: "With query" }),
    ).not.toBeInTheDocument();
  });
  it("deduplicates exact issuers, excludes Thunder and disables future modes", () => {
    render(<Harness initial={identity} />);
    expect(
      screen.queryByRole("option", { name: /Duplicate|Thunder/ }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("option", { name: /ACP managed/ })).toBeDisabled();
    expect(
      screen.getByRole("option", { name: /Identity only/ }),
    ).toBeDisabled();
    expect(screen.getByText(`Issuer: ${identity.issuer}`)).toBeInTheDocument();
  });
  it("adds, validates, and removes rows up to ten", () => {
    const validity = vi.fn();
    render(<Harness initial={identity} validity={validity} />);
    fireEvent.click(screen.getByRole("button", { name: "Add claim" }));
    fireEvent.change(screen.getByLabelText("Claim 2"), {
      target: { value: "sub" },
    });
    fireEvent.change(screen.getByLabelText("Value 2"), {
      target: { value: "other" },
    });
    expect(validity).toHaveBeenLastCalledWith(false);
    fireEvent.change(screen.getByLabelText("Claim 2"), {
      target: { value: "oid" },
    });
    expect(validity).toHaveBeenLastCalledWith(true);
    for (let i = 2; i < 10; i++)
      fireEvent.click(screen.getByRole("button", { name: "Add claim" }));
    expect(screen.getByRole("button", { name: "Add claim" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Remove claim 10" }));
    expect(screen.getByRole("button", { name: "Add claim" })).toBeEnabled();
  });
  it.each([
    "loading",
    "detecting",
    "error",
    "empty",
    "stale",
    "off",
    "refreshing",
  ])("blocks enabled identity when %s", (mode) => {
    if (mode === "loading") state.query.isLoading = true;
    if (mode === "detecting") state.installed = undefined;
    if (mode === "error") state.query.error = new Error("unavailable");
    if (mode === "empty") state.query.data.list = [];
    if (mode === "stale")
      state.query.data.list = [
        { displayName: "Other", issuer: identity.issuer + "/" },
      ];
    if (mode === "off") state.installed = false;
    if (mode === "refreshing") state.query.isFetching = true;
    const validity = vi.fn();
    render(<Harness initial={identity} validity={validity} />);
    expect(validity).toHaveBeenLastCalledWith(false);
    expect(
      screen.getByRole("button", { name: "Fill from token" }),
    ).toBeDisabled();
    if (["error", "empty", "stale"].includes(mode)) {
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      expect(state.query.refetch).toHaveBeenCalledOnce();
    }
    if (["loading", "detecting", "refreshing"].includes(mode))
      expect(
        screen.getByLabelText("Loading identity providers"),
      ).toBeInTheDocument();
    expect(screen.getByText(`Issuer: ${identity.issuer}`)).toBeInTheDocument();
  });
  it("accepts 256 Unicode characters and guards the next character without a native value cap", () => {
    render(<Harness initial={identity} />);
    const input = screen.getByLabelText("Value 1");
    const boundary = "😀".repeat(256);
    expect(input).not.toHaveAttribute("maxlength");
    expect(screen.getByLabelText("Claim 1")).toHaveAttribute(
      "maxlength",
      "100",
    );
    fireEvent.change(input, { target: { value: boundary } });
    expect(input).toHaveValue(boundary);
    fireEvent.change(input, { target: { value: boundary + "😀" } });
    expect(input).toHaveValue(boundary);
  });
  it("keeps off valid without providers and respects disabled", () => {
    state.installed = false;
    const validity = vi.fn();
    const { rerender } = render(<Harness validity={validity} />);
    expect(validity).toHaveBeenLastCalledWith(true);
    rerender(
      <AgentIdentitySection
        value={identity}
        onChange={vi.fn()}
        disabled
        error="Identity rejected"
      />,
    );
    expect(screen.getByRole("switch")).toBeDisabled();
    expect(screen.getByLabelText("Claim 1")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Add claim" })).toBeDisabled();
    expect(screen.getByText("Identity rejected")).toBeInTheDocument();
  });
});
