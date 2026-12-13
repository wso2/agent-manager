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

import { Chip, IconButton, Stack, Tooltip } from "@wso2/oxygen-ui";
import { RefreshCw } from "@wso2/oxygen-ui-icons-react";
import { useAPIPortalConnection } from "@agent-management-platform/api-client";

export interface ConnectionStatusProps {
  orgId?: string;
  portalHandle: string;
}

/**
 * The portal's live connection, checked when the page opens: one read-only call
 * to the portal with its key. The refresh button checks again.
 */
export function useConnectionStatus({ orgId, portalHandle }: ConnectionStatusProps) {
  return useAPIPortalConnection({ orgName: orgId, portalHandle });
}

export function ConnectionStatus(props: ConnectionStatusProps) {
  const check = useConnectionStatus(props);
  let badge: React.ReactNode;
  if (check.isLoading) {
    badge = <Chip size="small" variant="outlined" label="Checking…" />;
  } else if (check.isError) {
    // The check itself failed (the control plane, not the portal): no answer to show.
    badge = <Chip size="small" variant="outlined" color="warning" label="Couldn't check" />;
  } else if (check.data?.ok) {
    badge = <Chip size="small" variant="outlined" color="success" label="Connected" />;
  } else {
    badge = <Chip size="small" variant="outlined" color="error" label="Not connected" />;
  }
  return (
    <Stack direction="row" spacing={0.5} alignItems="center" sx={{ mt: 0.5 }}>
      {badge}
      <Tooltip title={check.isFetching ? "Checking…" : "Check again"}>
        <span>
          <IconButton
            size="small"
            aria-label="Check the connection again"
            onClick={() => check.refetch()}
            disabled={check.isFetching}
          >
            <RefreshCw size={14} />
          </IconButton>
        </span>
      </Tooltip>
    </Stack>
  );
}
