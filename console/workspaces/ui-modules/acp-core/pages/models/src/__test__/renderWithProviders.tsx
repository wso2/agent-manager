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

import type { ReactElement } from "react";
import { render, type RenderResult } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import { ConfirmationDialogProvider } from "@agent-management-platform/shared-component";
import type {
  GatewayResponse,
  LLMProviderResponse,
  ModelDocument,
  ModelEndpointDocument,
} from "@agent-management-platform/types";

/** Prints where the router ended up, so tests can assert navigation. */
export const Destination = () => {
  const location = useLocation();
  return <div>{`at ${location.pathname}`}</div>;
};

export interface RenderOptions {
  path?: string;
  route?: string;
  access?: Record<string, boolean>;
}

export const renderWithProviders = (
  element: ReactElement,
  { path = "/org/acme/models", route = "/org/:orgId/models", access = {} }: RenderOptions = {},
): RenderResult =>
  render(
    <MemoryRouter
      initialEntries={[path]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <ThemeProvider theme={createTheme()}>
        <FeatureManagementProvider featureAccess={access}>
          <ConfirmationDialogProvider>
            <Routes>
              <Route path={route} element={element} />
              <Route path="*" element={<Destination />} />
            </Routes>
          </ConfirmationDialogProvider>
        </FeatureManagementProvider>
      </ThemeProvider>
    </MemoryRouter>,
  );

export const makeModel = (
  overrides: Partial<ModelDocument["spec"]> = {},
  status?: ModelDocument["status"],
): ModelDocument => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Model",
  metadata: { name: "support-router", creationTimestamp: "2026-11-30T10:00:00Z" },
  spec: {
    displayName: "Support Router",
    version: "v1.0",
    modelName: "support-router",
    endpoints: ["openai"],
    targets: [{ provider: "openai-prod", name: "gpt-4o-mini" }],
    ...overrides,
  },
  status,
});

export const makeEndpoint = (
  name: string,
  overrides: Partial<ModelEndpointDocument["spec"]> = {},
  status?: ModelEndpointDocument["status"],
): ModelEndpointDocument => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "ModelEndpoint",
  metadata: { name },
  spec: {
    displayName: name,
    version: "v1.0",
    context: `/${name}/v1`,
    inboundFormat: "openai",
    ...overrides,
  },
  status: status ?? (name === "openai" ? { builtIn: true, modelCount: 1 } : { modelCount: 0 }),
});

export const makeGateway = (uuid = "gw-1", name = "default"): GatewayResponse =>
  ({
    uuid,
    name,
    displayName: name,
    organizationName: "acme",
    gatewayType: "EGRESS",
    vhost: "",
    isCritical: false,
    status: "ACTIVE",
    hosting: "MANAGED",
    environments: [{ id: "env-1", name: "default" }],
    createdAt: "",
    updatedAt: "",
  }) as GatewayResponse;

export const makeProvider = (
  id: string,
  exposure: "none" | "route" = "none",
): LLMProviderResponse =>
  ({
    uuid: `${id}-uuid`,
    id,
    name: id,
    version: "v1.0",
    context: "/x",
    template: "openai",
    upstream: { main: { url: "https://api" } },
    // Not on the core's provider: the mocked useLLMProvidersModelsOnly reads it from here.
    exposure,
  }) as LLMProviderResponse;
