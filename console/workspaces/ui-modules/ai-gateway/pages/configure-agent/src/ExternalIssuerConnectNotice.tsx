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

import {
  Alert,
  Button,
  CircularProgress,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Info } from "@wso2/oxygen-ui-icons-react";
import { useListMCPProxyIssuers } from "@agent-management-platform/api-client";
import { StateNotice, TextInput } from "@agent-management-platform/views";
export function ExternalIssuerConnectNotice({
  orgName,
  proxyId,
  issuer,
}: {
  orgName: string | undefined;
  proxyId: string | undefined;
  issuer: string;
}) {
  const q = useListMCPProxyIssuers({ orgName, proxyId });
  const entry = q.data?.list.find((i) => i.spec.issuer === issuer);
  if (!proxyId) return null;
  if (q.isLoading) return <CircularProgress aria-label="Checking MCP issuer" />;
  if (q.error)
    return (
      <StateNotice
        icon={Info}
        tone="error"
        title="Could not check MCP issuer"
        description="Retry before connecting this agent."
        actions={<Button onClick={() => void q.refetch()}>Retry</Button>}
      />
    );
  if (!entry)
    return (
      <Alert severity="warning">
        Issuer not accepted: {issuer}. Ask the MCP owner to enable it.
      </Alert>
    );
  return (
    <Alert severity={entry.status?.trusted !== true ? "warning" : "info"}>
      <Stack spacing={1}>
        <Typography>Use this audience in your identity provider.</Typography>
        {entry.status?.effectiveAudiences?.map((a) => (
          <TextInput
            key={a.environment}
            label={`Audience (${a.environment})`}
            value={a.audience}
            copyable
            hideCharacterCount
            slotProps={{ input: { readOnly: true } }}
          />
        ))}
        <Typography>
          Tool claims are set by the MCP owner. Tools without rules accept any
          valid token for this audience.
        </Typography>
        {entry.status?.trusted !== true && (
          <Typography>Gateway trust could not be confirmed.</Typography>
        )}
      </Stack>
    </Alert>
  );
}
