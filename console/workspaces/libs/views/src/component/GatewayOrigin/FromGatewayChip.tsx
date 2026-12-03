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

import React from 'react';
import { Chip, Tooltip } from '@wso2/oxygen-ui';
import { Waypoints } from '@wso2/oxygen-ui-icons-react';

/** Marks an artifact that was created on a gateway rather than in the console. */
export const FromGatewayChip: React.FC = () => (
  <Tooltip title="Created on a gateway, which manages its runtime settings.">
    <Chip
      label="From gateway"
      size="small"
      variant="outlined"
      icon={<Waypoints size={14} />}
      sx={{ flexShrink: 0 }}
    />
  </Tooltip>
);
