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

import { act, render, renderHook, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const calls = vi.hoisted(() => ({ create: vi.fn(), deploy: vi.fn() }));
vi.mock("@agent-management-platform/api-client", async (importOriginal) => ({
  modelErrorFromError: (
    await importOriginal<typeof import("@agent-management-platform/api-client")>()
  ).modelErrorFromError,
  useCreateModel: () => ({ mutateAsync: calls.create, isPending: false }),
  useUpdateModelGatewayConfig: () => ({ mutateAsync: calls.deploy, isPending: false }),
}));

import { ModelNotDeployedAlert, useCreateModelFlow } from "./useCreateModelFlow";

const body = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Model",
  metadata: { name: "chat" },
  spec: { displayName: "Chat", version: "v1.0", modelName: "chat", targets: [] },
};
const config = { policies: [], faultPolicies: [], gateways: ["edge"] };

describe("useCreateModelFlow", () => {
  beforeEach(() => {
    calls.create.mockReset().mockResolvedValue(body);
    calls.deploy.mockReset().mockResolvedValue(config);
  });

  it("creates the Model, then saves its gateway config", async () => {
    const { result } = renderHook(() => useCreateModelFlow("acme"));
    let outcome;
    await act(async () => {
      outcome = await result.current.submit(body, config);
    });
    expect(calls.create).toHaveBeenCalledWith({ params: { orgName: "acme" }, body });
    expect(calls.deploy).toHaveBeenCalledWith({
      params: { orgName: "acme", modelId: "chat" },
      body: config,
    });
    expect(outcome).toEqual({ model: body, deployed: true });
    expect(result.current.notDeployed).toBeNull();
  });

  it("makes one call when there are no gateway settings", async () => {
    const { result } = renderHook(() => useCreateModelFlow("acme"));
    await act(async () => {
      await result.current.submit(body, undefined);
    });
    expect(calls.deploy).not.toHaveBeenCalled();
  });

  it("throws a refused create, so the form can show why", async () => {
    calls.create.mockRejectedValue(new Error("taken"));
    const { result } = renderHook(() => useCreateModelFlow("acme"));
    await expect(result.current.submit(body, config)).rejects.toThrow("taken");
    expect(calls.deploy).not.toHaveBeenCalled();
  });

  it("keeps a created Model whose settings failed, and retries the same settings", async () => {
    calls.deploy.mockRejectedValueOnce(new Error("gateway down"));
    const { result } = renderHook(() => useCreateModelFlow("acme"));
    let outcome;
    await act(async () => {
      outcome = await result.current.submit(body, config);
    });
    expect(outcome).toEqual({ model: body, deployed: false });
    expect(result.current.notDeployed?.config).toEqual(config);

    await act(async () => {
      outcome = await result.current.retryDeploy();
    });
    expect(calls.create).toHaveBeenCalledTimes(1);
    expect(calls.deploy).toHaveBeenCalledTimes(2);
    expect(outcome).toEqual({ model: body, deployed: true });
    expect(result.current.notDeployed).toBeNull();
  });

  it("does not count a save with warnings as deployed, and keeps the warnings", async () => {
    calls.deploy.mockResolvedValueOnce({ ...config, warnings: ["edge"] });
    const { result } = renderHook(() => useCreateModelFlow("acme"));
    let outcome;
    await act(async () => {
      outcome = await result.current.submit(body, config);
    });
    expect(outcome).toEqual({ model: body, deployed: false });
    expect(result.current.notDeployed?.warnings).toEqual(["edge"]);
  });
});

describe("ModelNotDeployedAlert", () => {
  it("names the gateways a saved config could not be deployed to", () => {
    render(
      <ModelNotDeployedAlert
        notDeployed={{ model: body, config, error: undefined, warnings: ["edge", "eu"] }}
        onRetry={vi.fn()}
      />,
    );
    expect(screen.getByText(/these gateways could not be updated: edge, eu\./)).toBeTruthy();
  });

  it("says the Model exists and offers a retry", () => {
    const onRetry = vi.fn();
    render(
      <ModelNotDeployedAlert
        notDeployed={{ model: body, config, error: new Error("gateway down") }}
        onRetry={onRetry}
      />,
    );
    expect(
      screen.getByText(/Chat was created, but its gateway settings were not saved/),
    ).toBeTruthy();
    act(() => screen.getByRole("button", { name: "Retry" }).click());
    expect(onRetry).toHaveBeenCalled();
  });

  it("says which LLM providers to deploy to which gateway when the gateway lacks them", () => {
    const error = {
      code: "PREREQUISITE_NOT_DEPLOYED",
      message:
        "the gateway lacks something the model needs: providers openai-backup, openai-main are " +
        "not deployed on gateway default; deploy them first",
      additionalData: { gateway: "default", providers: ["openai-backup", "openai-main"] },
    };
    const { container } = render(
      <ModelNotDeployedAlert notDeployed={{ model: body, config, error }} onRetry={vi.fn()} />,
    );
    expect(container.textContent).toContain(
      "Model Chat was created successfully, but its gateway settings could not be saved. " +
        "Deploy the LLM providers (openai-backup, openai-main) to the default gateway and try again.",
    );
    expect(container.textContent).not.toContain("lacks something");
  });
});
