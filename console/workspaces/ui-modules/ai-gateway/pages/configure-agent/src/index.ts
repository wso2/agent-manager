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
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { ConfigureComponent } from './Configure.Component';
import type { PageMetadata } from '@agent-management-platform/types';
import { Settings } from '@wso2/oxygen-ui-icons-react';

export const metaData: PageMetadata = {
  title: 'Configure',
  description: 'A page component for Configure Agent',
  icon: Settings,
  path: '/configure',
  component: ConfigureComponent,
};

export { ConfigureComponent } from './Configure.Component';
export { AddLLMProviderComponent, ProviderDisplay } from './AddLLMProvider.Component';
export { ViewLLMProviderComponent } from './ViewLLMProvider.Component';
export { ViewMCPServerComponent } from './ViewMCPServer.Component';
export { AgentSetupChecklist } from './overview/AgentSetupChecklist';
export { AgentApiKeyAction } from './overview/ViewApiKeyButton';
export { EnvAgentCardSummary } from './overview/EnvAgentCardSummary';
export { EnvConfigsSection } from './overview/EnvConfigsSection';
