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
import { ModelForm } from "../ModelForm/ModelForm";
import { useModelsAccess } from "../hooks/useModelsData";
import { modelsPath } from "../utils/paths";
import { ResourceLoadState } from "../subComponents/ResourceLoadState";

export function AddModelPage() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { canWrite } = useModelsAccess();
  if (!canWrite) {
    return (
      <ResourceLoadState
        title="Add model"
        backHref={modelsPath(orgId)}
        backLabel="Back to models"
        isLoading={false}
        forbidden="You can't add models"
      />
    );
  }
  return <ModelForm orgId={orgId} />;
}

export default AddModelPage;
