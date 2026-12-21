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

import React from "react";
import { FormControl, MenuItem, Select, Stack, Typography } from "@wso2/oxygen-ui";
import type { Environment } from "@agent-management-platform/types";

export interface EnvironmentSelectProps {
  environments: Environment[];
  selectedEnvIndex: number;
  setSelectedEnvIndex: (index: number) => void;
  environmentSelectId: string;
  environmentSelectLabelId: string;
}

/** Picks the environment whose configuration the page shows and edits. */
export const EnvironmentSelect: React.FC<EnvironmentSelectProps> = ({
  environments,
  selectedEnvIndex,
  setSelectedEnvIndex,
  environmentSelectId,
  environmentSelectLabelId,
}) => (
    <Stack direction="row" spacing={2} alignItems="center" justifyContent="flex-end">
      <Typography
        id={environmentSelectLabelId}
        variant="body2"
        color="text.secondary"
      >
        Environment
      </Typography>
      <FormControl size="small" sx={{ minWidth: 260 }}>
        <Select
          id={environmentSelectId}
          labelId={environmentSelectLabelId}
          value={selectedEnvIndex}
          onChange={(event) => setSelectedEnvIndex(Number(event.target.value))}
        >
          {environments.map((env, idx) => (
            <MenuItem key={env.name} value={idx}>
              {env.displayName ?? env.name}
            </MenuItem>
          ))}
        </Select>
      </FormControl>
    </Stack>
);
