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
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentExternalIdentity } from "@agent-management-platform/types";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { AgentIdentitySection } from "./AgentIdentitySection";
const state = vi.hoisted(() => ({
  options: [] as unknown[],
  canCreate: true,
  query: {
    data: {
      list: [] as unknown[],
    },
    isLoading: false,
    isFetching: false,
    error: null as Error | null,
    refetch: vi.fn(),
  },
}));
vi.mock("react-router-dom", async (original) => ({
  ...(await original<typeof import("react-router-dom")>()),
  useParams: () => ({ orgId: "example" }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useIdentityProviderFeatures: () => ({ canCreate: state.canCreate }),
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
  returnToState: () => ({ returnTo: "/back" }),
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
const issuer = "https://idp.example.com";
const entra = { displayName: "Entra", issuer, agentId: { enabled: true, claims: ["oid", "tid"] } };
const blank: AgentExternalIdentity = { source: "trusted_idp", issuer: "", claims: [] };
const identity: AgentExternalIdentity = {
  source: "trusted_idp",
  issuer,
  claims: [
    { claim: "oid", value: "object" },
    { claim: "tid", value: "tenant" },
  ],
};
function Harness({
  initial = blank,
  validity = vi.fn(),
  disabled = false,
}: {
  initial?: AgentExternalIdentity;
  validity?: (valid: boolean) => void;
  disabled?: boolean;
}) {
  const [value, onChange] = useState(initial);
  return (
    <MemoryRouter initialEntries={["/org/example/agent-id"]}>
      <Routes>
        <Route
          path="*"
          element={
            <AgentIdentitySection
              value={value}
              onChange={onChange}
              onValidityChange={validity}
              disabled={disabled}
            />
          }
        />
      </Routes>
    </MemoryRouter>
  );
}
beforeEach(() => {
  state.options = [];
  state.canCreate = true;
  state.query.isLoading = false;
  state.query.isFetching = false;
  state.query.error = null;
  state.query.data.list = [entra];
  vi.clearAllMocks();
});
describe("AgentIdentitySection", () => {
  it("shows the configured identity provider and asks only for the claim values", () => {
    const validity = vi.fn();
    render(<Harness validity={validity} />);
    expect(screen.getByText("Entra")).toBeInTheDocument();
    expect(screen.getByText(`Issuer: ${issuer}`)).toBeInTheDocument();
    expect(screen.queryByLabelText("Identity provider")).not.toBeInTheDocument();
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Identity mode/)).not.toBeInTheDocument();
    expect(screen.getByLabelText("oid")).toHaveValue("");
    expect(screen.getByLabelText("tid")).toHaveValue("");
    expect(validity).toHaveBeenLastCalledWith(false);
    expect(screen.queryByText(/Enter a value for every claim/)).not.toBeInTheDocument();
    fireEvent.blur(screen.getByLabelText("oid"));
    expect(screen.getByText(/Enter a value for every claim/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("oid"), { target: { value: "object" } });
    fireEvent.change(screen.getByLabelText("tid"), { target: { value: "tenant" } });
    expect(validity).toHaveBeenLastCalledWith(true);
    expect(screen.queryByText(/Enter a value for every claim/)).not.toBeInTheDocument();
  });
  it("has no controls to add, rename or remove claims", () => {
    render(<Harness initial={identity} />);
    expect(screen.queryByRole("button", { name: /Add claim|Remove claim/ })).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/^Claim \d/)).not.toBeInTheDocument();
    expect(screen.getAllByRole("textbox").map((box) => box.getAttribute("value"))).toEqual([
      "object",
      "tenant",
    ]);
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
  it("uses only a provider configured for AgentID whose issuer an identity can use", () => {
    state.query.data.list = [
      { displayName: "Not enabled", issuer: "https://off.example.com" },
      { displayName: "Turned off", issuer: "https://off2.example.com", agentId: { enabled: false } },
      {
        displayName: "With query",
        issuer: "https://idp.example.com?tenant=a",
        agentId: { enabled: true, claims: ["sub"] },
      },
      entra,
    ];
    render(<Harness />);
    expect(screen.getByText("Entra")).toBeInTheDocument();
    expect(screen.queryByText(/Not enabled|Turned off|With query/)).not.toBeInTheDocument();
  });
  it("takes the provider's issuer and claims, keeping the values they share", () => {
    state.query.data.list = [{ ...entra, agentId: { enabled: true, claims: ["oid", "sub"] } }];
    const validity = vi.fn();
    render(<Harness initial={identity} validity={validity} />);
    expect(screen.getByLabelText("oid")).toHaveValue("object");
    expect(screen.getByLabelText("sub")).toHaveValue("");
    expect(screen.queryByLabelText("tid")).not.toBeInTheDocument();
    expect(validity).toHaveBeenLastCalledWith(false);
  });
  it("replaces an issuer the provider no longer has", () => {
    render(<Harness initial={{ ...identity, issuer: "https://gone.example.com" }} />);
    expect(screen.getByText(`Issuer: ${issuer}`)).toBeInTheDocument();
    expect(screen.getByLabelText("oid")).toHaveValue("object");
  });
  it("blocks the identity while the providers refresh, without losing what is shown", () => {
    state.query.isFetching = true;
    const validity = vi.fn();
    render(<Harness initial={identity} validity={validity} />);
    expect(validity).toHaveBeenLastCalledWith(false);
    expect(screen.getByLabelText("oid")).toHaveValue("object");
    expect(screen.getByRole("button", { name: "Fill from token" })).toBeDisabled();
  });
  it.each(["loading", "error", "none", "not configured"])(
    "blocks the identity when %s",
    (mode) => {
      if (mode === "loading") state.query.isLoading = true;
      if (mode === "error") state.query.error = new Error("unavailable");
      if (mode === "none") state.query.data.list = [];
      if (mode === "not configured") state.query.data.list = [{ displayName: "Entra", issuer }];
      const validity = vi.fn();
      render(<Harness initial={identity} validity={validity} />);
      expect(validity).toHaveBeenLastCalledWith(false);
      expect(screen.queryByLabelText("oid")).not.toBeInTheDocument();
      if (mode === "error") {
        fireEvent.click(screen.getByRole("button", { name: "Retry" }));
        expect(state.query.refetch).toHaveBeenCalledOnce();
      }
      // Nothing to retry when no provider is configured: the way forward is to add one.
      if (mode === "none" || mode === "not configured")
        expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
      if (mode === "none" || mode === "not configured")
        expect(screen.getByText("No identity provider is configured for AgentID")).toBeInTheDocument();
      if (mode === "loading")
        expect(screen.getByLabelText("Loading identity providers")).toBeInTheDocument();
    },
  );
  it("links to adding an identity provider, and back, when none is configured", () => {
    state.query.data.list = [];
    render(<Harness />);
    expect(screen.getByRole("link", { name: "Add identity provider" })).toHaveAttribute(
      "href",
      "/org/example/identity-providers/add",
    );
  });
  it("only points to an administrator when the user cannot add one", () => {
    state.query.data.list = [];
    state.canCreate = false;
    render(<Harness />);
    expect(screen.queryByRole("link", { name: "Add identity provider" })).not.toBeInTheDocument();
    expect(screen.getByText(/Ask an administrator/)).toBeInTheDocument();
  });
  it("guards the value length without a native cap, counting characters", () => {
    render(<Harness initial={identity} />);
    const input = screen.getByLabelText("oid");
    const boundary = "😀".repeat(256);
    expect(input).not.toHaveAttribute("maxlength");
    fireEvent.change(input, { target: { value: boundary } });
    expect(input).toHaveValue(boundary);
    fireEvent.change(input, { target: { value: boundary + "😀" } });
    expect(input).toHaveValue(boundary);
  });
  it("respects disabled and shows a server error", () => {
    render(
      <MemoryRouter>
        <AgentIdentitySection
          value={identity}
          onChange={vi.fn()}
          disabled
          error="Another agent already uses this identity"
        />
      </MemoryRouter>,
    );
    expect(screen.getByLabelText("oid")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Fill from token" })).toBeDisabled();
    expect(screen.getByText("Another agent already uses this identity")).toBeInTheDocument();
  });
});
