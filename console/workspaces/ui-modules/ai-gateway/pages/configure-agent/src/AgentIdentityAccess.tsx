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

import { useParams } from "react-router-dom";
import {
  Alert,
  Button,
  CircularProgress,
  Form,
  Stack,
  Chip,
  ListingTable,
  Typography,
} from "@wso2/oxygen-ui";
import { Info } from "@wso2/oxygen-ui-icons-react";
import { StateNotice } from "@agent-management-platform/views";
import {
  useRouteAgent,
  useListAllAgentMCPConfigs,
  useListMCPProxyIssuers,
} from "@agent-management-platform/api-client";
export function AgentIdentityAccess() {
  const { orgId, projectId, agentId } = useParams();
  const { data: agent } = useRouteAgent();
  const q = useListAllAgentMCPConfigs({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  if (agent?.identity?.source !== "trusted_idp") return null;
  const proxies = [
    ...new Set(
      (q.data?.configs ?? []).flatMap((c) =>
        Object.values(c.envMappings ?? {})
          .map(
            (m) =>
              m.configuration?.proxyName ??
              m.configuration?.proxyId ??
              m.configuration?.mcpProxyName ??
              m.configuration?.mcpProxyId ??
              m.configuration?.proxyUuid,
          )
          .filter((x): x is string => !!x),
      ),
    ),
  ];
  return (
    <Form.Section>
      <Stack spacing={2}>
        <Typography variant="h6">MCP access requirements</Typography>
        {q.isLoading ? (
          <CircularProgress aria-label="Loading connected MCPs" />
        ) : q.error ? (
          <StateNotice
            icon={Info}
            tone="error"
            title="Could not load connected MCPs"
            description="Retry to check access requirements."
            actions={<Button onClick={() => void q.refetch()}>Retry</Button>}
          />
        ) : !proxies.length ? (
          <Typography>No MCPs connected.</Typography>
        ) : (
          proxies.map((proxyId) => (
            <ProxyAccess
              key={proxyId}
              proxyId={proxyId}
              orgName={orgId}
              issuer={agent.identity!.issuer}
            />
          ))
        )}
      </Stack>
    </Form.Section>
  );
}
function ProxyAccess({
  proxyId,
  orgName,
  issuer,
}: {
  proxyId: string;
  orgName: string | undefined;
  issuer: string;
}) {
  const q = useListMCPProxyIssuers({ orgName, proxyId });
  const entry = q.data?.list.find((i) => i.spec.issuer === issuer);
  return (
    <Stack spacing={1}>
      <Typography variant="subtitle1" sx={{ overflowWrap: "anywhere" }}>
        {proxyId}
      </Typography>
      {q.isLoading ? (
        <CircularProgress aria-label="Loading MCP access" />
      ) : q.error ? (
        <StateNotice
          icon={Info}
          tone="error"
          title="Could not load MCP access"
          description="Ask the MCP owner or retry."
          actions={<Button onClick={() => void q.refetch()}>Retry</Button>}
        />
      ) : !entry ? (
        <Alert severity="warning">
          This MCP does not accept the agent’s issuer. Ask its owner to
          configure it.
        </Alert>
      ) : (
        <>
          {entry.status?.trusted !== true && (
            <Alert severity="warning">
              Gateway trust could not be confirmed.
            </Alert>
          )}
          <ListingTable.Container>
            <ListingTable density="compact" sx={{ width: "100%", tableLayout: "fixed" }}>
              <ListingTable.Head>
                <ListingTable.Row>
                  <ListingTable.Cell sx={{ width: "50%" }}>Tool</ListingTable.Cell>
                  <ListingTable.Cell sx={{ width: "50%" }}>Required claims</ListingTable.Cell>
                </ListingTable.Row>
              </ListingTable.Head>
              <ListingTable.Body>
                {(entry.status?.tools ?? []).map((tool) => {
                  const claims =
                    entry.spec.tools?.find((t) => t.name === tool.name)
                      ?.claims ?? [];
                  return (
                    <ListingTable.Row key={tool.name}>
                      <ListingTable.Cell sx={{ overflowWrap: "anywhere" }}>
                        {tool.name}
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Stack
                          direction="row"
                          spacing={0.5}
                          useFlexGap
                          sx={{ flexWrap: "wrap" }}
                        >
                          {claims.length ? (
                            claims.map((c) => (
                              <Chip
                                key={c.claim}
                                size="small"
                                label={`${c.claim}: ${c.values.join(" or ")}`}
                              />
                            ))
                          ) : (
                            <Typography variant="body2" color="text.secondary">
                              Valid token
                            </Typography>
                          )}
                        </Stack>
                      </ListingTable.Cell>
                    </ListingTable.Row>
                  );
                })}
              </ListingTable.Body>
            </ListingTable>
          </ListingTable.Container>
        </>
      )}
    </Stack>
  );
}
