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

import { useState } from "react";
import {
  Link,
  Navigate,
  generatePath,
  useLocation,
  useNavigate,
  useParams,
} from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Divider,
  Form,
  ListingTable,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Edit, IdCard } from "@wso2/oxygen-ui-icons-react";
import {
  useIdentityProviderFeatures,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import {
  extractServerErrorMessage,
  useListIdentityProviders,
  useRouteAgent,
  useUpdateAgent,
} from "@agent-management-platform/api-client";
import {
  PageLayout,
  StateNotice,
  returnToState,
  useReturnTo,
  useFormValidation,
} from "@agent-management-platform/views";
import {
  agentExternalIdentitySchema,
  OverviewPanels,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  absoluteRouteMap,
  PLUGIN_MOUNT_POINTS,
  type AgentExternalIdentity,
  type AgentResponse,
} from "@agent-management-platform/types";
import { z } from "zod";
import { AgentIdentitySection } from "./AgentIdentitySection";

const routes = absoluteRouteMap.children.org.children.projects.children.agents;
const schema = z.object({ identity: agentExternalIdentitySchema.optional() });
const snapshot = (identity?: AgentExternalIdentity | null) =>
  JSON.stringify(
    identity
      ? {
          source: identity.source,
          issuer: identity.issuer,
          claims: [...identity.claims]
            .map((row) => ({ ...row, value: row.value.trim() }))
            .sort((a, b) => a.claim.localeCompare(b.claim)),
        }
      : null,
  );

function IdentityProviderName({ issuer }: { issuer: string }) {
  const { orgId } = useParams();
  const { data } = useListIdentityProviders({ orgName: orgId });
  return (
    data?.list.find((provider) => provider.issuer === issuer)?.displayName ??
    "Trusted identity provider"
  );
}

function IdentityEditForm({
  agent,
  viewHref,
  refreshError,
  onRetry,
}: {
  agent: AgentResponse;
  viewHref: string;
  refreshError: boolean;
  onRetry: () => void;
}) {
  const { orgId, projectId } = useParams();
  const navigate = useNavigate();
  const returnTo = useReturnTo(viewHref);
  // An agent without an identity starts from an empty one: the section fills in the identity
  // provider's issuer and claims, and the user gives their values.
  const [identity, setIdentity] = useState<AgentExternalIdentity>(
    agent.identity ?? { source: "trusted_idp", issuer: "", claims: [] },
  );
  const [initial] = useState(() => snapshot(agent.identity));
  // What the draft started from decides how it is compared, not the latest agent read: a refresh
  // that finds an identity another session saved must not turn an untouched setup into a change.
  const [started] = useState(() => !!agent.identity);
  const dirty = started
    ? snapshot(identity) !== initial
    : identity.claims.some((row) => row.value.trim() !== "");
  const [ready, setReady] = useState(false);
  const { allowNavigation } = useUnsavedChangesGuard(dirty);
  const { mutate: save, isPending, error } = useUpdateAgent();
  const { errors, validateForm } = useFormValidation(schema);
  const submit = () => {
    if (identity.source !== "trusted_idp") return;
    if (
      !validateForm({ identity: { ...identity, source: "trusted_idp" } }) ||
      !ready
    )
      return;
    const parsed = agentExternalIdentitySchema.parse(identity);
    save(
      {
        params: { orgName: orgId, projName: projectId, agentName: agent.name },
        body: {
          displayName: agent.displayName,
          description: agent.description,
          labels: agent.labels,
          identity: parsed,
        },
      },
      {
        onSuccess: () => allowNavigation(() => navigate(viewHref)),
      },
    );
  };
  return (
    <PageLayout
      title={
        agent.identity ? "Edit agent identity" : "Configure agent identity"
      }
      backHref={returnTo}
      backLabel="Back to Agent ID"
      disableIcon
    >
      <Form.Stack spacing={3}>
        {refreshError && (
          <StateNotice
            compact
            icon={IdCard}
            title="Could not refresh agent identity"
            description="Your unsaved changes are still here. Retry to load the latest agent details."
            tone="error"
            actions={<Button variant="outlined" onClick={onRetry}>Retry</Button>}
          />
        )}
        <Alert severity="info">
          {agent.identity
            ? "Changes here do not revoke IdP tokens or remove issuers from MCP security."
            : "You set up the agent's identity once. It names the values this agent's tokens carry."}
        </Alert>
        <AgentIdentitySection
          value={identity}
          onChange={setIdentity}
          error={errors.identity}
          disabled={isPending}
          onValidityChange={setReady}
        />
        {error ? (
          <Alert severity="error">
            {extractServerErrorMessage(error) ??
              "Could not save agent identity. Check the configuration and try again."}
          </Alert>
        ) : null}
        <Stack direction="row" spacing={2}>
          <Button
            variant="outlined"
            disabled={isPending}
            onClick={() => allowNavigation(() => navigate(returnTo))}
          >
            Cancel
          </Button>
          <Button
            variant="contained"
            disabled={isPending || !ready || !dirty}
            onClick={submit}
          >
            {isPending ? "Saving…" : "Save changes"}
          </Button>
        </Stack>
      </Form.Stack>
    </PageLayout>
  );
}

export function ExternalIdentityPage({ edit = false }: { edit?: boolean }) {
  const params = useParams();
  const location = useLocation();
  const { canWrite } = useResourceAccess("agent");
  const { canView: canReadProviders } = useIdentityProviderFeatures();
  const { data: agent, isLoading, error, refetch } = useRouteAgent();
  const routeParams = {
    orgId: params.orgId ?? "",
    projectId: params.projectId ?? "",
    agentId: params.agentId ?? "",
  };
  const viewHref = generatePath(routes.children.agentId.path, routeParams);
  const editHref = generatePath(
    routes.children.agentId.children.edit.path,
    routeParams,
  );
  const overviewHref = generatePath(routes.path, routeParams);
  if (edit && !canWrite) return <Navigate to={viewHref} replace />;
  if (isLoading && !agent)
    return (
      <PageLayout title="Agent ID" isLoading>
        <Box sx={{ py: 6, textAlign: "center" }}>
          <CircularProgress aria-label="Loading agent identity" />
        </Box>
      </PageLayout>
    );
  if (!agent)
    return (
      <PageLayout title="Agent ID">
        <StateNotice
          icon={IdCard}
          title="Could not load agent identity"
          description="Try loading this agent again."
          tone="error"
          actions={
            <Button variant="outlined" onClick={() => void refetch()}>
              Retry
            </Button>
          }
        />
      </PageLayout>
    );
  if (agent.identity && agent.identity.source !== "trusted_idp")
    return <Navigate to={overviewHref} replace />;
  if (edit)
    return (
      <IdentityEditForm
        key={viewHref}
        agent={agent}
        viewHref={viewHref}
        refreshError={!!error}
        onRetry={() => void refetch()}
      />
    );
  const editAction = canWrite ? (
    <Button
      component={Link}
      to={editHref}
      state={returnToState(location)}
      variant={agent.identity ? "contained" : "outlined"}
      size="small"
      startIcon={agent.identity ? <Edit size={16} /> : undefined}
    >
      {agent.identity ? "Edit identity" : "Configure identity"}
    </Button>
  ) : undefined;
  return (
    <PageLayout title="Agent ID" actions={agent.identity ? editAction : undefined}>
      <Form.Section>
        <Stack component="section" aria-label="Agent identity" spacing={2}>
          {!agent.identity ? (
            <StateNotice
              icon={IdCard}
              title="No external identity configured"
              description="Give the values of the claims the identity provider configured for AgentID that identify this agent."
              compact
              contained={false}
              actions={editAction}
            />
          ) : (
            <>
              <Stack direction="row" alignItems="center" spacing={1.5}>
                <Box
                  sx={{
                    display: "flex",
                    p: 1,
                    borderRadius: 1,
                    bgcolor: "action.hover",
                    color: "primary.main",
                  }}
                >
                  <IdCard size={24} />
                </Box>
                <Typography variant="h6">Agent identity</Typography>
              </Stack>
              <Divider />
              <Box
                component="dl"
                sx={{
                  m: 0,
                  display: "grid",
                  gridTemplateColumns: {
                    xs: "1fr",
                    sm: "max-content minmax(0, 1fr)",
                  },
                  columnGap: 3,
                  rowGap: 1,
                }}
              >
                <Typography
                  component="dt"
                  variant="body2"
                  color="text.secondary"
                >
                  Provider
                </Typography>
                <Typography
                  component="dd"
                  variant="body2"
                  sx={{ m: 0, overflowWrap: "anywhere" }}
                >
                  {canReadProviders ? (
                    <IdentityProviderName issuer={agent.identity.issuer} />
                  ) : (
                    "Trusted identity provider"
                  )}
                </Typography>
                <Typography
                  component="dt"
                  variant="body2"
                  color="text.secondary"
                >
                  Issuer
                </Typography>
                <Typography
                  component="dd"
                  variant="body2"
                  sx={{
                    m: 0,
                    overflowWrap: "anywhere",
                    fontFamily: "monospace",
                  }}
                >
                  {agent.identity.issuer}
                </Typography>
              </Box>
              <Stack spacing={1}>
                <Typography variant="subtitle2">Identifying claims</Typography>
                <ListingTable.Container>
                  <ListingTable density="compact">
                    <ListingTable.Head>
                      <ListingTable.Row>
                        <ListingTable.Cell>Claim</ListingTable.Cell>
                        <ListingTable.Cell>Value</ListingTable.Cell>
                      </ListingTable.Row>
                    </ListingTable.Head>
                    <ListingTable.Body>
                      {agent.identity.claims.map((row) => (
                        <ListingTable.Row key={row.claim}>
                          <ListingTable.Cell
                            sx={{ fontFamily: "monospace", fontWeight: 600 }}
                          >
                            {row.claim}
                          </ListingTable.Cell>
                          <ListingTable.Cell
                            sx={{
                              fontFamily: "monospace",
                              overflowWrap: "anywhere",
                            }}
                          >
                            {row.value}
                          </ListingTable.Cell>
                        </ListingTable.Row>
                      ))}
                    </ListingTable.Body>
                  </ListingTable>
                </ListingTable.Container>
              </Stack>
            </>
          )}
        </Stack>
      </Form.Section>
      <Box sx={{ mt: 2 }}>
        <OverviewPanels mountPoint={PLUGIN_MOUNT_POINTS.agentIdentityAccess} props={{}} />
      </Box>
    </PageLayout>
  );
}

export function ExternalIdentityEditPage() {
  return <ExternalIdentityPage edit />;
}
