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

// Test-only: a router and the providers to render the Credentials page in.

import type { ReactElement } from "react";
import { render, type RenderResult } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import { ConfirmationDialogProvider } from "@agent-management-platform/shared-component";
import { SnackBarProvider, UIModuleStatusProvider } from "@agent-management-platform/views";

/** Prints where the router ended up, so tests can assert navigation. */
const Destination = () => {
  const location = useLocation();
  return <div>{`at ${location.pathname}`}</div>;
};

export function renderAt(
  element: ReactElement,
  path: string,
  {
    access = {},
    gateway = "installed",
  }: {
    access?: Record<string, boolean>;
    /** The AI Gateway's install phase, which keeps LLM service providers' API keys. */
    gateway?: "installed" | "checking" | "not-installed";
  } = {},
): RenderResult {
  return render(
    <MemoryRouter
      initialEntries={[path]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <ThemeProvider theme={createTheme()}>
        <FeatureManagementProvider featureAccess={access}>
          <SnackBarProvider>
            <ConfirmationDialogProvider>
              <UIModuleStatusProvider value={{ "ai-gateway": gateway }}>
                <Routes>
                  <Route path="/org/:orgId/credentials/*" element={element} />
                  <Route path="*" element={<Destination />} />
                </Routes>
              </UIModuleStatusProvider>
            </ConfirmationDialogProvider>
          </SnackBarProvider>
        </FeatureManagementProvider>
      </ThemeProvider>
    </MemoryRouter>,
  );
}
