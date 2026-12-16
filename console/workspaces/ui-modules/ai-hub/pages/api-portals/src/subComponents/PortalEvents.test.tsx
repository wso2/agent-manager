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

import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { WebhookSecret } from "@agent-management-platform/types";
import { PortalEvents } from "./PortalEvents";

type Callbacks = { onSuccess?: (s?: unknown) => void };
const mutation = () => ({ mutate: vi.fn(), isPending: false });

const state = vi.hoisted(() => ({
  access: new Set<string>(),
  secret: undefined as WebhookSecret | null | undefined,
  isLoading: false,
  isError: false,
  create: { mutate: vi.fn(), isPending: false },
  rotate: { mutate: vi.fn(), isPending: false },
  removeVersion: { mutate: vi.fn(), isPending: false },
  removeSecret: { mutate: vi.fn(), isPending: false },
  addConfirmation: vi.fn(),
  config: {} as { gatewayControlPlaneUrl?: string; portalControlPlaneUrl?: string },
  secretParams: undefined as unknown,
  /** When the list was last read; 0 is a read from before anything was issued. */
  dataUpdatedAt: 0,
}));

vi.mock("@agent-management-platform/types", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  get globalConfig() {
    return state.config;
  },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  usePortalWebhookSecret: (params: unknown) => {
    state.secretParams = params;
    return {
      data: state.secret,
      isLoading: state.isLoading,
      isError: state.isError,
      isSuccess: !state.isLoading && !state.isError,
      isFetching: false,
      dataUpdatedAt: state.dataUpdatedAt,
    };
  },
  useCreateWebhookSecret: () => state.create,
  useRotateWebhookSecret: () => state.rotate,
  useDeleteWebhookSecretVersion: () => state.removeVersion,
  useDeleteWebhookSecret: () => state.removeSecret,
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => state.access.has(key),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  CommandBlock: ({ display }: { display: string }) => <pre>{display}</pre>,
  formatRelativeTime: (at: string) => `at ${at}`,
  useConfirmationDialog: () => ({ addConfirmation: state.addConfirmation }),
}));

const ALL = [
  "webhook_secret_read",
  "webhook_secret_create",
  "webhook_secret_rotate",
  "webhook_secret_delete",
];
const version = (n: number, hash = `hash-${n}`) => ({
  version: n,
  hash,
  maskedSecret: `whsec_…${n}${n}${n}${n}`,
  createdAt: `day-${n}`,
  createdBy: n === 1 ? "alice" : "",
});
const secretWith = (versions: number[], id = "partners") =>
  ({
    id,
    name: "Partners",
    referenceId: "portal-uid-1",
    versions: versions.map((n) => version(n)),
  }) as unknown as WebhookSecret;
/** The list as read from the server now, after anything issued so far. */
const readNow = (secret: WebhookSecret | null) => {
  state.secret = secret;
  state.dataUpdatedAt = Date.now() + 1;
};
/** A create or rotate reply: the versions newest first, with the new value. */
const issuedReply = (value: string, versions: number[]) => ({
  secret: value,
  versions: versions.map((n) => version(n)),
});

const renderEvents = () =>
  render(
    <PortalEvents orgId="acme" portalId="portal-uid-1" portalHandle="partners" portalName="Partners" />,
  );

beforeEach(() => {
  vi.resetAllMocks();
  Object.assign(state, {
    dataUpdatedAt: 0,
    config: {},
    access: new Set(ALL),
    secret: null,
    isLoading: false,
    isError: false,
    create: mutation(),
    rotate: mutation(),
    removeVersion: mutation(),
    removeSecret: mutation(),
  });
});

describe("PortalEvents", () => {
  it("shows the webhook target on the configured internal URL", () => {
    state.config = { portalControlPlaneUrl: "https://amp.internal:9243/" };
    renderEvents();
    expect(
      screen.getByText("https://amp.internal:9243/m/ai-hub/webhooks/events"),
    ).toBeInTheDocument();
    expect(screen.queryByText(/with this control plane/)).not.toBeInTheDocument();
  });

  it("uses the portal's address, not the gateways'", () => {
    state.config = {
      gatewayControlPlaneUrl: "https://localhost:9243",
      portalControlPlaneUrl: "https://host.docker.internal:9243/",
    };
    renderEvents();
    expect(
      screen.getByText("https://host.docker.internal:9243/m/ai-hub/webhooks/events"),
    ).toBeInTheDocument();
    expect(screen.queryByText(/localhost:9243/)).not.toBeInTheDocument();
  });

  it("keeps the placeholder when only the gateways' address is set", () => {
    state.config = { gatewayControlPlaneUrl: "https://amp.internal:9243", portalControlPlaneUrl: "  " };
    renderEvents();
    expect(
      screen.getByText("<agent-manager-internal-url>/m/ai-hub/webhooks/events"),
    ).toBeInTheDocument();
    expect(screen.getByText(/with this control plane/)).toBeInTheDocument();
  });

  it("falls back to a placeholder, with a hint, when no internal URL is configured", () => {
    state.config = {};
    renderEvents();
    expect(
      screen.getByText("<agent-manager-internal-url>/m/ai-hub/webhooks/events"),
    ).toBeInTheDocument();
    expect(screen.getByText(/with this control plane/)).toBeInTheDocument();
  });

  it("finds the portal's secret by the portal's id", () => {
    renderEvents();
    expect(state.secretParams).toEqual({ orgName: "acme", portalId: "portal-uid-1" });
  });

  it("generates a secret tagged with the portal's id, named after the portal, and shows its value once", () => {
    state.create.mutate.mockImplementation((_body, cb: Callbacks) =>
      cb.onSuccess?.(issuedReply("whsec_new", [1])),
    );
    renderEvents();
    fireEvent.click(screen.getByRole("button", { name: "Generate webhook secret" }));
    expect(state.create.mutate.mock.calls[0][0]).toEqual({
      id: "partners",
      name: "Partners",
      referenceId: "portal-uid-1",
    });
    expect(screen.getByText("Copy it now. It won't be shown again.")).toBeInTheDocument();
    expect(screen.getByText("whsec_new")).toBeInTheDocument();
  });

  it("keeps the new value while it is read back, and drops it once the secret is deleted elsewhere", () => {
    state.create.mutate.mockImplementation((_body, cb: Callbacks) =>
      cb.onSuccess?.(issuedReply("whsec_new", [1])),
    );
    const view = renderEvents();
    const rerender = () =>
      view.rerender(
        <PortalEvents orgId="acme" portalId="portal-uid-1" portalHandle="partners" portalName="Partners" />,
      );
    fireEvent.click(screen.getByRole("button", { name: "Generate webhook secret" }));
    expect(screen.getByText("whsec_new")).toBeInTheDocument();

    readNow(secretWith([1]));
    rerender();
    expect(screen.getByText("whsec_new")).toBeInTheDocument();

    readNow(null);
    rerender();
    expect(screen.queryByText("whsec_new")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Generate webhook secret" })).toBeInTheDocument();
  });

  it("drops the new value once its version is deleted elsewhere, and keeps it through a rotation's refresh", () => {
    state.secret = secretWith([1]);
    state.rotate.mutate.mockImplementation((_p, cb: Callbacks) =>
      cb.onSuccess?.(issuedReply("whsec_v2", [2, 1])),
    );
    const view = renderEvents();
    const rerender = () =>
      view.rerender(
        <PortalEvents orgId="acme" portalId="portal-uid-1" portalHandle="partners" portalName="Partners" />,
      );
    fireEvent.click(screen.getByRole("button", { name: "Rotate" }));
    expect(screen.getByText("whsec_v2")).toBeInTheDocument(); // still the old list: kept

    readNow(secretWith([2, 1]));
    rerender();
    expect(screen.getByText("whsec_v2")).toBeInTheDocument();

    readNow(secretWith([1]));
    rerender();
    expect(screen.queryByText("whsec_v2")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate webhook secret" })).not.toBeInTheDocument();
  });

  it("drops the new value when the secret is deleted elsewhere before it is first read back", () => {
    state.create.mutate.mockImplementation((_body, cb: Callbacks) =>
      cb.onSuccess?.(issuedReply("whsec_new", [1])),
    );
    const view = renderEvents();
    const rerender = () =>
      view.rerender(
        <PortalEvents orgId="acme" portalId="portal-uid-1" portalHandle="partners" portalName="Partners" />,
      );
    fireEvent.click(screen.getByRole("button", { name: "Generate webhook secret" }));
    rerender(); // the list from before it was issued: kept
    expect(screen.getByText("whsec_new")).toBeInTheDocument();
    readNow(null);
    rerender();
    expect(screen.queryByText("whsec_new")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Generate webhook secret" })).toBeInTheDocument();
  });

  it("drops the new value when the secret is made again elsewhere, though it is v1 too", () => {
    state.create.mutate.mockImplementation((_body, cb: Callbacks) =>
      cb.onSuccess?.(issuedReply("whsec_new", [1])),
    );
    const view = renderEvents();
    fireEvent.click(screen.getByRole("button", { name: "Generate webhook secret" }));
    readNow({ ...secretWith([1]), versions: [version(1, "another-hash")] } as WebhookSecret);
    view.rerender(
      <PortalEvents orgId="acme" portalId="portal-uid-1" portalHandle="partners" portalName="Partners" />,
    );
    expect(screen.queryByText("whsec_new")).not.toBeInTheDocument();
  });

  it("asks for no portal reference", () => {
    renderEvents();
    expect(screen.queryByLabelText(/Portal reference/)).not.toBeInTheDocument();
  });

  it("lists the versions, with who made them", () => {
    state.secret = secretWith([2, 1]);
    renderEvents();
    expect(screen.getByText("v2")).toBeInTheDocument();
    expect(screen.getByText("whsec_…1111")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(
      screen.getByText(
        "All versions work. Delete the old ones once the portal uses the newest secret.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Generate webhook secret" }),
    ).not.toBeInTheDocument();
  });

  it("rotates the secret by its own id, and shows the new value once", () => {
    state.secret = secretWith([1], "partners-events");
    state.rotate.mutate.mockImplementation((_p, cb: Callbacks) =>
      cb.onSuccess?.(issuedReply("whsec_rotated", [2, 1])),
    );
    renderEvents();
    fireEvent.click(screen.getByRole("button", { name: "Rotate" }));
    expect(state.rotate.mutate.mock.calls[0][0]).toEqual({
      orgName: "acme",
      secretId: "partners-events",
    });
    expect(screen.getByText("whsec_rotated")).toBeInTheDocument();
  });

  it("keeps the new value when an older version is deleted, and drops it with its own version", () => {
    state.secret = secretWith([2, 1]);
    state.rotate.mutate.mockImplementation((_p, cb: Callbacks) =>
      cb.onSuccess?.(issuedReply("whsec_v2", [2, 1])),
    );
    state.removeVersion.mutate.mockImplementation((_p, cb: Callbacks) => cb.onSuccess?.());
    renderEvents();
    fireEvent.click(screen.getByRole("button", { name: "Rotate" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete version 1" }));
    act(() => state.addConfirmation.mock.calls[0][0].onConfirm());
    expect(screen.getByText("whsec_v2")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Delete version 2" }));
    act(() => state.addConfirmation.mock.calls[1][0].onConfirm());
    expect(screen.queryByText("whsec_v2")).not.toBeInTheDocument();
  });

  it("deletes one version when there are several", () => {
    state.secret = secretWith([2, 1]);
    renderEvents();
    fireEvent.click(screen.getByRole("button", { name: "Delete version 1" }));
    const confirm = state.addConfirmation.mock.calls[0][0];
    expect(confirm.title).toBe("Delete version 1?");
    expect(confirm.description).toContain("whsec_…1111");
    act(() => confirm.onConfirm());
    expect(state.removeVersion.mutate.mock.calls[0][0]).toEqual({
      orgName: "acme",
      secretId: "partners",
      version: 1,
    });
  });

  it("deletes the whole secret when only one version is left, after typing the portal's name", () => {
    state.secret = secretWith([1]);
    renderEvents();
    fireEvent.click(screen.getByRole("button", { name: "Delete version 1" }));
    const confirm = state.addConfirmation.mock.calls[0][0];
    expect(confirm.title).toBe("Delete the webhook secret?");
    expect(confirm.confirmationText).toBe("Partners");
    act(() => confirm.onConfirm());
    expect(state.removeSecret.mutate.mock.calls[0][0]).toEqual({
      orgName: "acme",
      secretId: "partners",
    });
  });

  it("shows loading and a failed read", () => {
    state.secret = undefined;
    state.isLoading = true;
    const loading = renderEvents();
    expect(
      screen.queryByRole("button", { name: "Generate webhook secret" }),
    ).not.toBeInTheDocument();
    loading.unmount();
    state.isLoading = false;
    state.isError = true;
    renderEvents();
    expect(screen.getByRole("alert")).toHaveTextContent("Couldn't load the webhook secret");
  });

  it("shows work in progress", () => {
    state.create.isPending = true;
    const generating = renderEvents();
    expect(screen.getByRole("button", { name: "Generating…" })).toBeDisabled();
    generating.unmount();
    state.create.isPending = false;
    state.rotate.isPending = true;
    state.secret = secretWith([1]);
    renderEvents();
    expect(screen.getByRole("button", { name: "Rotating…" })).toBeDisabled();
  });

  it("offers only what the user may do", () => {
    state.access = new Set(["webhook_secret_read"]);
    state.secret = secretWith([1]);
    const readOnly = renderEvents();
    expect(screen.queryByRole("button", { name: "Rotate" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete version 1" })).not.toBeInTheDocument();
    readOnly.unmount();
    state.secret = null;
    renderEvents();
    expect(
      screen.queryByRole("button", { name: "Generate webhook secret" }),
    ).not.toBeInTheDocument();
  });

  it("says so to a user who can't view webhook secrets", () => {
    state.access = new Set();
    renderEvents();
    expect(screen.getByText("You need permission to view webhook secrets.")).toBeInTheDocument();
  });
});
