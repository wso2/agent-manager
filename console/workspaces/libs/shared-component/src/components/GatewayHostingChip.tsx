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


import { Chip } from "@wso2/oxygen-ui";
import {
  gatewayHostingLabel,
  isManagedGateway,
  type GatewayHosting,
} from "@agent-management-platform/types";

interface GatewayHostingChipProps {
  gateway: { hosting?: GatewayHosting };
}

export function GatewayHostingChip({ gateway }: GatewayHostingChipProps) {
  return (
    <Chip
      label={gatewayHostingLabel(gateway)}
      size="small"
      variant="outlined"
      color={isManagedGateway(gateway) ? "default" : "info"}
    />
  );
}
