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

import type { UIModuleManifest } from "@agent-management-platform/types";
import { acpCoreModule } from "@agent-management-platform/ui-module-acp-core";
import { aiGatewayModule } from "@agent-management-platform/ui-module-ai-gateway";
import { aiObservabilityModule } from "@agent-management-platform/ui-module-ai-observability";
import { agentIdentityModule } from "@agent-management-platform/ui-module-agent-identity";
import { aihubModule } from "@agent-management-platform/ui-module-ai-hub";
import { shadowAIDiscoveryModule } from "@agent-management-platform/ui-module-shadow-ai-discovery";

/**
 * UI modules that ship with the console, in the order the Module manager lists
 * them. Each lives in workspaces/ui-modules/<id>. The server says which of its modules
 * are on (`modules` in GET /api/v1/config); extra modules can be passed to CoreUI.
 */
export const builtinModules: UIModuleManifest[] = [
  acpCoreModule,
  aiGatewayModule,
  aiObservabilityModule,
  agentIdentityModule,
  aihubModule,
  shadowAIDiscoveryModule,
];
