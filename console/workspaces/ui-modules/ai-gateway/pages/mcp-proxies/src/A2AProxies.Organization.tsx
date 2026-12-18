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
import { useParams } from "react-router-dom";
import { A2AProxyTable } from "./subComponents/A2AProxyTable";
import { ProxiesTabs } from "./subComponents/ProxiesTabs";

/** The A2A proxies tab: a project's proxies. The organization has no list of them yet. */
export function A2AProxiesOrganization() {
  const { projectId } = useParams<{ projectId?: string }>();
  return (
    <PageLayout title="Proxies" disableIcon>
      <ProxiesTabs active="a2a" />
      {projectId ? (
        <A2AProxyTable />
      ) : (
        <StateNotice
          icon={Network}
          title="A2A proxies are coming soon"
          description="Serve A2A agents through the AI Gateway, with their own policies and keys."
        />
      )}
    </PageLayout>
  );
}

export default A2AProxiesOrganization;
