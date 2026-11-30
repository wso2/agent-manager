/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import { Chip, Tooltip } from "@wso2/oxygen-ui";

export interface DiscoveredChipProps {
  /** The gateway the resource was created on, when known. */
  gatewayName?: string;
}

/**
 * Marks a resource that a gateway created itself and AMP discovered, so its
 * runtime settings are managed on that gateway.
 */
export function DiscoveredChip({ gatewayName }: DiscoveredChipProps) {
  const tooltip = gatewayName
    ? `Created on gateway ${gatewayName}. Its runtime settings are managed there.`
    : "Created on a gateway.";
  return (
    <Tooltip title={tooltip}>
      <Chip label="Discovered" size="small" variant="outlined" color="info" />
    </Tooltip>
  );
}
