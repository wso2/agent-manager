/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { ScanSearch } from "@wso2/oxygen-ui-icons-react";
import type { PageMetadata } from "@agent-management-platform/types";
import { ShadowAgentDiscovery } from "./ShadowAgentDiscovery/ShadowAgentDiscovery";

export const metaData: PageMetadata = {
  title: "Shadow Agent Discovery",
  description: "Find the agents your organization runs on AI platforms outside Agent Manager",
  icon: ScanSearch,
  path: "/shadow-agent-discovery",
  component: ShadowAgentDiscovery,
  levels: {
    organization: ShadowAgentDiscovery,
  },
};

export { ShadowAgentDiscovery };
// Shared with the agent registry, which lists and opens the unmanaged agents.
export * from "./ShadowAgentDiscovery/shadowUi";
export { useShadowAccess } from "./ShadowAgentDiscovery/useShadowAccess";
export { ProviderLogo } from "./ShadowAgentDiscovery/providerLogos";

export default ShadowAgentDiscovery;
