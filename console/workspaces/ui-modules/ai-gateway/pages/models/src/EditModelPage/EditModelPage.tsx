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

import { useParams } from "react-router-dom";
import { useGetModel } from "@agent-management-platform/api-client";
import { useModelsAccess } from "../hooks/useModelsData";
import { modelPath } from "../utils/paths";
import { ResourceLoadState } from "../subComponents/ResourceLoadState";
import { ModelDetailsForm } from "./ModelDetailsForm";

export function EditModelPage() {
  const { orgId = "", modelId = "" } = useParams<{ orgId: string; modelId: string }>();
  const { canWrite } = useModelsAccess();
  const { data, isLoading, error } = useGetModel({ orgName: orgId, modelId });
  if (!canWrite || isLoading || !data) {
    return (
      <ResourceLoadState
        title="Edit model"
        backHref={modelPath(orgId, modelId)}
        backLabel="Back to model"
        isLoading={canWrite && isLoading}
        error={error}
        forbidden={canWrite ? undefined : "You can't edit models"}
      />
    );
  }
  // Name and description only, as for an LLM provider; the rest changes on the Model's tabs.
  // Keyed so a different Model starts a fresh form.
  return <ModelDetailsForm key={data.metadata.name} orgId={orgId} model={data} />;
}

export default EditModelPage;
