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

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// Models and model endpoints are core: the hooks run with no AI Gateway module installed.
const ui = vi.hoisted(() => ({ pushSnackBar: vi.fn() }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
  useIsUIModuleInstalled: () => false,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {},
  markSessionExpired: vi.fn(),
  useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/models", async (importOriginal) => ({
  // The document helpers stay real; only the requests are mocked.
  ...(await importOriginal<object>()),
  createModel: vi.fn(),
  deleteModel: vi.fn(),
  detachModel: vi.fn(),
  getModel: vi.fn(),
  listModels: vi.fn(),
  updateModel: vi.fn(),
}));
vi.mock("../apis/model-endpoints", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  createModelEndpoint: vi.fn(),
  deleteModelEndpoint: vi.fn(),
  getModelEndpoint: vi.fn(),
  listModelEndpoints: vi.fn(),
  updateModelEndpoint: vi.fn(),
}));

import * as modelsApi from "../apis/models";
import * as endpointsApi from "../apis/model-endpoints";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import { cleanupHooks, runMutation } from "../../test-utils/query-hooks";
import { MODEL_DIALOG_REFUSAL_CODES, modelErrorFromError } from "../../shared/model-errors";
import {
  useCreateModel,
  useDeleteModel,
  useDetachModel,
  useGetModel,
  useListModels,
  useUpdateModel,
} from "./models";
import {
  useCreateModelEndpoint,
  useDeleteModelEndpoint,
  useGetModelEndpoint,
  useListModelEndpoints,
  useUpdateModelEndpoint,
} from "./model-endpoints";

const m = vi.mocked(modelsApi);
const e = vi.mocked(endpointsApi);
const org = { orgName: "o" };
const model = { orgName: "o", modelId: "chat" };
const endpoint = { orgName: "o", endpointId: "partners" };
const byProvider = { provider: "openai-prod" };

describeQueryHooks("Model queries", [
  {
    name: "useListModels",
    use: () => useListModels(org, byProvider),
    api: m.listModels,
    args: [org, byProvider],
    key: ["models", org, byProvider],
    idle: [
      () => useListModels({ orgName: "" }),
      () => useListModels(org, undefined, { enabled: false }),
    ],
    gated: false,
  },
  {
    name: "useGetModel",
    use: () => useGetModel(model),
    api: m.getModel,
    args: [model],
    key: ["models", "detail", model],
    idle: [() => useGetModel({ ...model, modelId: undefined })],
    gated: false,
  },
  {
    name: "useListModelEndpoints",
    use: () => useListModelEndpoints(org),
    api: e.listModelEndpoints,
    args: [org, undefined],
    key: ["model-endpoints", org, undefined],
    idle: [() => useListModelEndpoints({ orgName: undefined })],
    gated: false,
  },
  {
    name: "useGetModelEndpoint",
    use: () => useGetModelEndpoint(endpoint),
    api: e.getModelEndpoint,
    args: [endpoint],
    key: ["model-endpoints", "detail", endpoint],
    idle: [() => useGetModelEndpoint({ ...endpoint, endpointId: "" })],
    gated: false,
  },
]);

const SEEDED = {
  models: ["models", org],
  model: ["models", "detail", model],
  endpoints: ["model-endpoints", org],
  modelGateway: ["model-gateway-config", model],
  endpointGateway: ["model-endpoint-gateway-config", endpoint],
} as const;

const body = modelsApi.modelDocument("chat", {
  displayName: "Chat",
  version: "v1.0",
  modelName: "chat",
  targets: [{ provider: "p", name: "gpt" }],
});
const endpointBody = endpointsApi.modelEndpointDocument("partners", {
  displayName: "Partners",
  version: "v1.0",
  context: "/partners/v1",
});

describeMutationHooks("Model mutations", SEEDED, [
  {
    name: "useCreateModel",
    use: () => useCreateModel(),
    api: m.createModel,
    variables: { params: org, body },
    args: [org, body],
    invalidates: ["models", "model", "endpoints", "modelGateway"],
  },
  {
    name: "useUpdateModel",
    use: () => useUpdateModel(),
    api: m.updateModel,
    variables: { params: model, body },
    args: [model, body, undefined],
    invalidates: ["models", "model", "endpoints", "modelGateway"],
  },
  {
    name: "useUpdateModel with force",
    use: () => useUpdateModel(),
    api: m.updateModel,
    variables: { params: model, body, force: true },
    args: [model, body, { force: true }],
    invalidates: ["models", "model", "endpoints", "modelGateway"],
  },
  {
    name: "useDeleteModel",
    use: () => useDeleteModel(),
    api: m.deleteModel,
    variables: model,
    args: [model],
    invalidates: ["models", "model", "endpoints", "modelGateway"],
  },
  {
    name: "useDetachModel",
    use: () => useDetachModel(),
    api: m.detachModel,
    variables: model,
    args: [model],
    invalidates: ["models", "model", "endpoints", "modelGateway"],
  },
  {
    name: "useCreateModelEndpoint",
    use: () => useCreateModelEndpoint(),
    api: e.createModelEndpoint,
    variables: { params: org, body: endpointBody },
    args: [org, endpointBody],
    invalidates: ["endpoints", "models", "model", "endpointGateway"],
  },
  {
    name: "useUpdateModelEndpoint",
    use: () => useUpdateModelEndpoint(),
    api: e.updateModelEndpoint,
    variables: { params: endpoint, body: endpointBody },
    args: [endpoint, endpointBody, undefined],
    invalidates: ["endpoints", "models", "model", "endpointGateway"],
  },
  {
    name: "useDeleteModelEndpoint",
    use: () => useDeleteModelEndpoint(),
    api: e.deleteModelEndpoint,
    variables: endpoint,
    args: [endpoint],
    invalidates: ["endpoints", "models", "model", "endpointGateway"],
  },
]);

describe("Model refusals", () => {
  beforeEach(() => ui.pushSnackBar.mockReset());
  afterEach(() => {
    cleanupHooks();
    ui.pushSnackBar.mockReset();
  });

  const refusal = (code: string) =>
    Object.assign(new Error("Refused"), {
      status: 409,
      body: { message: "Refused", code, additionalData: {} },
    });

  it("hands the caller the refusal body and skips the snackbar for quiet codes", async () => {
    m.updateModel.mockReset().mockRejectedValue(refusal("MODEL_IN_USE"));
    const { error } = await runMutation(
      () => useUpdateModel({ quietCodes: MODEL_DIALOG_REFUSAL_CODES }),
      { params: model, body },
    );
    expect(modelErrorFromError(error)?.code).toBe("MODEL_IN_USE");
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
  });

  it("still shows other failures", async () => {
    m.updateModel.mockReset().mockRejectedValue(refusal("MANAGED_FIELD_LOCKED"));
    await runMutation(() => useUpdateModel({ quietCodes: MODEL_DIALOG_REFUSAL_CODES }), {
      params: model,
      body,
    });
    expect(ui.pushSnackBar).toHaveBeenCalledWith({ message: "Refused", type: "error" });
  });

  it("shows every failure by default", async () => {
    e.deleteModelEndpoint.mockReset().mockRejectedValue(refusal("MODEL_ENDPOINT_IN_USE"));
    await runMutation(() => useDeleteModelEndpoint(), endpoint);
    expect(ui.pushSnackBar).toHaveBeenCalledTimes(1);
  });

  it("can turn the snackbar off entirely", async () => {
    m.deleteModel.mockReset().mockRejectedValue(new Error("boom"));
    await runMutation(() => useDeleteModel({ showError: false }), model);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
  });
});
