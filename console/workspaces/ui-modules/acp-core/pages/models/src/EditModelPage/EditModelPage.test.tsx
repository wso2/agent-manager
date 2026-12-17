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
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);

import { api, query, resetApi } from "../__test__/apiClientMock";
import { makeModel, renderWithProviders } from "../__test__/renderWithProviders";
import { EditModelPage } from "./EditModelPage";
import { ModelDetailsForm } from "./ModelDetailsForm";
import type { ModelDocument } from "@agent-management-platform/types";

/** The form with a button that swaps in `next`, as a refetch does. */
function Refetching({ next }: { next: ModelDocument }) {
  const [model, setModel] = useState(makeModel({ description: "Before" }));
  return (
    <>
      <button type="button" onClick={() => setModel(next)}>
        refetch
      </button>
      <ModelDetailsForm orgId="acme" model={model} />
    </>
  );
}

const renderRefetching = (next: ModelDocument) =>
  renderWithProviders(<Refetching next={next} />, {
    path: "/org/acme/models/view/support-router/edit",
    route: "/org/:orgId/models/view/:modelId/edit",
  });

const renderEdit = () =>
  renderWithProviders(<EditModelPage />, {
    path: "/org/acme/models/view/support-router/edit",
    route: "/org/:orgId/models/view/:modelId/edit",
  });

beforeEach(() => {
  resetApi();
  api.model = query(makeModel({ description: "Before" })) as never;
});

describe("EditModelPage", () => {
  it("edits only the name and description, as for an LLM provider", () => {
    renderEdit();
    expect(screen.getByLabelText("Name")).toBeEnabled();
    expect(screen.getByLabelText(/Description/)).toHaveValue("Before");
    // The rest changes on the model's tabs.
    expect(screen.queryByLabelText("Identifier")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Version")).not.toBeInTheDocument();
    expect(screen.queryByText("Model policies (optional)")).not.toBeInTheDocument();
    expect(screen.queryByText(/Deploy after/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("saves the new name and description, keeping the rest", async () => {
    renderEdit();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Support Router EU" } });
    fireEvent.change(screen.getByLabelText(/Description/), { target: { value: "After" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
    const { params, body } = api.updateModel.mutateAsync.mock.calls[0][0];
    expect(params).toEqual({ orgName: "acme", modelId: "support-router" });
    expect(body.spec).toMatchObject({
      displayName: "Support Router EU",
      description: "After",
      modelName: "support-router",
    });
    expect(body.spec.targets).toEqual(makeModel().spec.targets);
    // A core write: the gateway settings are the AI Gateway's.
    expect(api.updateModelGateway.mutateAsync).not.toHaveBeenCalled();
  });

  it("shows a refetched name in a field the user hasn't edited, and saves what it shows", async () => {
    renderRefetching(makeModel({ displayName: "Renamed Router", description: "Before" }));
    fireEvent.click(screen.getByRole("button", { name: "refetch" }));
    expect(screen.getByLabelText("Name")).toHaveValue("Renamed Router");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Description/), { target: { value: "After" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec).toMatchObject({
      displayName: "Renamed Router",
      description: "After",
    });
  });

  it("keeps the user's edit when the model is refetched", () => {
    renderRefetching(makeModel({ displayName: "Theirs", description: "Before" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Mine" } });
    fireEvent.click(screen.getByRole("button", { name: "refetch" }));
    expect(screen.getByLabelText("Name")).toHaveValue("Mine");
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
  });

  it("needs a valid name", () => {
    renderEdit();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "  " } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("Enter a name.")).toBeInTheDocument();
    expect(api.updateModel.mutateAsync).not.toHaveBeenCalled();
  });
});
