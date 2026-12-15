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

import { PageLayout, StateNotice } from "@agent-management-platform/views";
import { Network } from "@wso2/oxygen-ui-icons-react";
import { ProxiesTabs } from "./subComponents/ProxiesTabs";

export function LLMProxiesOrganization() {
  return (
    <PageLayout title="Proxies" disableIcon>
      <ProxiesTabs active="llm" />
      <StateNotice
        icon={Network}
        title="LLM proxies are coming soon"
        description="Serve LLM providers through the AI Gateway, with their own policies and keys."
      />
    </PageLayout>
  );
}

export default LLMProxiesOrganization;
