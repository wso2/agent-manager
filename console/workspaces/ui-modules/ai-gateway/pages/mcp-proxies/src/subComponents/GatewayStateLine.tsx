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

import { isGatewayActive } from "@agent-management-platform/api-client";
import type { GatewayResponse } from "@agent-management-platform/types";
import { Box, Stack, Typography } from "@wso2/oxygen-ui";

/** A gateway's connection state as a coloured dot, followed by `detail`. */
export function GatewayStateLine({
  gateway,
  detail,
}: {
  gateway: GatewayResponse;
  detail?: string;
}) {
  const active = isGatewayActive(gateway);
  return (
    <Stack direction="row" alignItems="center" spacing={0.75} sx={{ mt: 0.5 }}>
      <Box
        aria-hidden
        sx={{
          width: 8,
          height: 8,
          flexShrink: 0,
          borderRadius: "50%",
          bgcolor: active ? "success.main" : "text.disabled",
        }}
      />
      <Typography variant="caption" color="text.secondary" noWrap title={detail}>
        {active ? "Active" : "Inactive"}
        {detail ? ` · ${detail}` : ""}
      </Typography>
    </Stack>
  );
}
