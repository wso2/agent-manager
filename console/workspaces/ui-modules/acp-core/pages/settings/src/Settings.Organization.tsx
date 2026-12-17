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
import { Navigate, Route, Routes } from "react-router-dom";
import { IdentitiesOrganization } from "@agent-management-platform/identities";
import { LLMProviderTemplates } from "./LLMProviderTemplates/LLMProviderTemplates";
import { SettingsLayout } from "./SettingsLayout";
import { useCanReadLLMProviderTemplates, useIdentityVisibility } from "./settingsRoutes";

export const SettingsOrganization: React.FC = () => {
  const identities = useIdentityVisibility();
  const canReadTemplates = useCanReadLLMProviderTemplates();
  const canReadIdentities = identities.users || identities.groups || identities.roles;
  // Someone who may read only the templates opens on them rather than on a page they can't read.
  const start = canReadTemplates && !canReadIdentities ? "llm-provider-templates" : "identities/users";
  return (
    <SettingsLayout>
      <Routes>
        <Route index element={<Navigate to={start} replace />} />
        {canReadIdentities && <Route path="identities/*" element={<IdentitiesOrganization />} />}
        {canReadTemplates && (
          <Route path="llm-provider-templates/*" element={<LLMProviderTemplates />} />
        )}
        <Route path="*" element={<Navigate to={start} replace />} />
      </Routes>
    </SettingsLayout>
  );
};

export default SettingsOrganization;
