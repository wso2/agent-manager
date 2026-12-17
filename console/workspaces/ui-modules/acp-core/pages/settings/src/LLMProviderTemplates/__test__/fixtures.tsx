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
import { render } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import type { LLMProviderTemplateResponse } from "@agent-management-platform/types";

// Prints where the page sent the browser.
const Destination = () => <div>{`at ${useLocation().pathname}`}</div>;

/** Renders `element` at `routePath`, starting from `url`; any other URL shows "at <path>". */
export const renderRoute = (url: string, routePath: string, element: ReactElement) =>
  render(
    <MemoryRouter
      initialEntries={[url]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route path={routePath} element={element} />
        <Route path="*" element={<Destination />} />
      </Routes>
    </MemoryRouter>,
  );

export const customTemplate = (
  overrides: Partial<LLMProviderTemplateResponse> = {},
): LLMProviderTemplateResponse => ({
  uuid: "6f1c0f4e-1c1b-4a43-9a4e-0d6f8f2b7a10",
  id: "acme-llm",
  name: "Acme Inference",
  description: "Acme's inference API",
  metadata: {
    endpointUrl: "https://api.acme.example/v1",
    auth: { type: "api-key", header: "x-api-key", valuePrefix: "" },
  },
  createdAt: "2026-12-01T10:00:00Z",
  updatedAt: "2026-12-02T10:00:00Z",
  ...overrides,
});

export const builtInTemplate = (): LLMProviderTemplateResponse => ({
  uuid: "",
  id: "openai",
  name: "OpenAI",
  metadata: {
    endpointUrl: "https://api.openai.com/v1",
    auth: { type: "api-key", header: "Authorization", valuePrefix: "Bearer " },
  },
  createdAt: "",
  updatedAt: "",
});

export const managedStatus = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "prod-eu",
  editableFields: ["description"],
};
