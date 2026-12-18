/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import React from "react";
import { Navigate, Route, Routes, generatePath, useParams } from "react-router-dom";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { TemplateCreate } from "./subComponents/TemplateCreate";
import { TemplateDetail } from "./subComponents/TemplateDetail";
import { TemplateList } from "./subComponents/TemplateList";

export const LLMProviderTemplates: React.FC = () => {
  const { orgId } = useParams<{ orgId: string }>();
  const { canWrite } = useResourceAccess("llm_provider_template");
  const listPath = generatePath(
    absoluteRouteMap.children.org.children.settings.children.llmProviderTemplates.path,
    { orgId },
  );

  return (
    <Routes>
      <Route index element={<TemplateList />} />
      {/* Declared before ":templateId" so "create" isn't read as a handle. */}
      <Route
        path="create"
        element={canWrite ? <TemplateCreate /> : <Navigate to={listPath} replace />}
      />
      <Route path=":templateId" element={<TemplateDetail />} />
      <Route path="*" element={<Navigate to={listPath} replace />} />
    </Routes>
  );
};

export default LLMProviderTemplates;
