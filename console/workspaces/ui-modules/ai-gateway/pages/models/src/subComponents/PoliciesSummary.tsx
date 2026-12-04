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

import { Box, Stack, Typography } from "@wso2/oxygen-ui";
import type { GatewayPolicy } from "@agent-management-platform/types";
import { policyLabel } from "../utils/policies";

export interface PoliciesSummaryProps {
  title: string;
  policies: GatewayPolicy[] | undefined;
}

/** A read-only list of gateway policies: name, version and parameters as set. */
export function PoliciesSummary({ title, policies }: PoliciesSummaryProps) {
  return (
    <Stack spacing={1}>
      <Typography variant="subtitle2" component="h3">
        {title}
      </Typography>
      {!policies?.length ? (
        <Typography variant="body2" color="text.secondary">
          None
        </Typography>
      ) : (
        policies.map((p, i) => (
          <Box key={`${p.name}-${i}`}>
            <Typography variant="body2">{`${policyLabel(p)} · ${p.version}`}</Typography>
            {p.params && Object.keys(p.params).length > 0 && (
              <Typography
                variant="caption"
                color="text.secondary"
                component="code"
                sx={{ display: "block", overflowWrap: "anywhere" }}
              >
                {JSON.stringify(p.params)}
              </Typography>
            )}
          </Box>
        ))
      )}
    </Stack>
  );
}
