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

import React from "react";
import { Button, Stack, Typography } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import {
  LlmProviderAnimation,
  PageLayout,
  returnToState,
  SecondaryText,
} from "@agent-management-platform/views";
import { useListLLMProviders } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { LLMProviderTable } from "./subComponents/LLMProviderTable";
import {
  generatePath,
  Link,
  Navigate,
  Route,
  Routes,
  useLocation,
  useParams,
} from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { ViewLLMProvider } from "./subComponents/ViewLLMProvider";
import { EditLLMProvider } from "./subComponents/EditLLMProvider";

export const LLMProvidersOrganization: React.FC = () => {
  const { orgId } = useParams<{ orgId: string }>();
  const { canWrite } = useResourceAccess("llm_provider");
  const location = useLocation();

  // Same query as the table (deduped); the header CTA only shows once the list has items.
  const { data: providersList, isLoading, error } = useListLLMProviders({ orgName: orgId });
  const hasItems = (providersList?.providers?.length ?? 0) > 0;
  // An organization with no providers gets a page-wide invitation instead of an empty table.
  const isEmpty = !isLoading && !error && !!providersList && !hasItems;
  const addPath = generatePath(
    absoluteRouteMap.children.org.children.llmProviders.children.add.path,
    { orgId },
  );

  // One definition, used both as the page action and as the empty state's CTA.
  const createButton = (
    <Button
      variant="contained"
      color="primary"
      component={Link}
      to={addPath}
      state={returnToState(location)}
      startIcon={<Plus size={16} />}
    >
      Add service provider
    </Button>
  );

  return (
    <Routes>
      <Route
        index
        element={
          <PageLayout
            title="LLM Service Providers"
            description="Connect model providers once and share them with your teams."
            disableIcon
            actions={hasItems && canWrite ? createButton : undefined}
          >
            {isEmpty ? (
              <Stack alignItems="center" spacing={2} sx={{ pt: { xs: 2, md: 4 }, pb: 6 }}>
                <LlmProviderAnimation scale={0.65} />
                <Stack alignItems="center" spacing={1} sx={{ maxWidth: 560, textAlign: "center" }}>
                  <Typography variant="h5" component="h2" fontWeight={600}>
                    Add your first LLM service provider
                  </Typography>
                  <SecondaryText>
                    Add an LLM service provider for your agents to call.
                  </SecondaryText>
                </Stack>
                {canWrite && (
                  <Button
                    variant="contained"
                    size="small"
                    component={Link}
                    to={addPath}
                    state={returnToState(location)}
                    startIcon={<Plus size={16} />}
                    sx={{ mt: 1 }}
                  >
                    Add service provider
                  </Button>
                )}
              </Stack>
            ) : (
              <LLMProviderTable createAction={canWrite ? createButton : undefined} />
            )}
          </PageLayout>
        }
      />
      <Route path="view/:providerId" element={<ViewLLMProvider />} />
      {canWrite && (
        <Route path="view/:providerId/edit" element={<EditLLMProvider />} />
      )}
      <Route
        path="*"
        element={
          <Navigate
            to={generatePath(
              absoluteRouteMap.children.org.children.llmProviders.path,
              { orgId },
            )}
            replace
          />
        }
      />
    </Routes>
  );
};

export default LLMProvidersOrganization;
