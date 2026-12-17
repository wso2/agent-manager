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
import { CommandBlock } from "@agent-management-platform/shared-component";
import type { MCPProxyIssuerDocument } from "@agent-management-platform/types";

export function MCPIdentityConnectionDetails({
  issuer,
  entry,
  environment,
  loading,
  error,
  onRetry,
}: {
  issuer: string;
  entry?: MCPProxyIssuerDocument;
  environment: string;
  loading: boolean;
  error: boolean;
  onRetry: () => void;
}) {
  if (loading)
    return <CircularProgress size={20} aria-label="Loading MCP claims" />;
  if (error)
    return (
      <Alert severity="error">
        Could not load OAuth requirements.{" "}
        <Button onClick={onRetry}>Retry</Button>
      </Alert>
    );
  const audience =
    entry?.status?.effectiveAudiences?.find(
      (row) => row.environment === environment,
    )?.audience ?? entry?.spec.audience;
  return (
    <Stack spacing={1.5}>
      {!entry ? (
        <Alert severity="warning">
          This MCP does not accept the agent’s issuer.
        </Alert>
      ) : (
        entry.status?.trusted !== true && (
          <Alert severity="warning">
            Gateway trust could not be confirmed.
          </Alert>
        )
      )}
      <Typography variant="body2" color="text.secondary">Issuer</Typography>
      <CommandBlock display={issuer} language="text" copyLabel="issuer" analyticsId="mcp-oauth-issuer" />
      {audience ? (
        <>
          <Typography variant="body2" color="text.secondary">Audience</Typography>
          <CommandBlock display={audience} language="text" copyLabel="audience" analyticsId="mcp-oauth-audience" />
        </>
      ) : (
        <Typography variant="body2" color="text.secondary">
          Audience unavailable
        </Typography>
      )}
    </Stack>
  );
}
