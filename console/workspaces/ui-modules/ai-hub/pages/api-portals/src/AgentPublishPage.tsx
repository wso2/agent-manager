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

import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import { Stack } from "@wso2/oxygen-ui";
import { ServerCrash, Store } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { getErrorMessage } from "@agent-management-platform/shared-component";
import {
  ModuleRequiredPage,
  PageLayout,
  returnToState,
  StateNotice,
  useIsUIModuleInstalled,
} from "@agent-management-platform/views";
import { useGetAgent, useListAgentPublications } from "@agent-management-platform/api-client";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { PortalsPublishCard } from "./PortalsPublishCard";
import { a2aSettingsHref, AgentCardStatusNote, NoAgentCardNotice } from "./AgentCardNotes";
import { LoadingBox } from "./subComponents/LoadingBox";

/**
 * An external A2A agent's Publish tab: the same portals card as an MCP proxy's (status per
 * portal, Configure & publish, View in portal). Publishing needs the agent's Agent Card, through
 * the gateway when it serves the agent, else from the agent's card URL. Until the card can be
 * read a note says why and Publish is off; existing listings can still be opened.
 */
export function AgentPublishPage() {
  const { orgId, projectId, agentId } = useParams();
  // Remount per agent so per-agent state doesn't leak: an agent is named by its organization,
  // project and name, and two projects can each have an agent of the same name.
  return <AgentPublishContent key={JSON.stringify([orgId, projectId, agentId])} />;
}

function AgentPublishContent() {
  const { orgId = "", projectId = "", agentId = "", envId = "" } = useParams();
  // Publishing names a portal and works on its draft, so it needs both in view (as for MCP).
  const canReadPortals = useFeatureAccess("api_portal_read");
  const canReadDraft = useFeatureAccess("api_portal_draft_read");
  const canDraft = useFeatureAccess("api_portal_draft_update");
  const mayPublish = useFeatureAccess("api_portal_agent_publish");
  const navigate = useNavigate();
  const location = useLocation();
  // The agent's card status comes from the AI Gateway module (501 while it is off).
  const gatewayOff = useIsUIModuleInstalled("ai-gateway") === false;
  const agentQuery = useGetAgent({ orgName: orgId, projName: projectId, agentName: agentId });
  const agent = agentQuery.data;
  // Same test as the agent's Credentials tab: only external agents get an A2A proxy.
  const external = agent?.provisioning?.type === "external";
  const listingsQuery = useListAgentPublications({
    orgName: orgId,
    projectName: projectId,
    agentName: external ? agentId : "",
  });
  const listings = listingsQuery.data;
  // The buttons follow the permissions; a hub with no listing yet also needs the card.
  const canPublish = (canDraft || mayPublish) && canReadDraft && canReadPortals;
  const cardReady = listings?.cardStatus === "READY";

  const listingNode =
    absoluteRouteMap.children.org.children.projects.children.agents.children.environment
      .children.publish.children.portal;
  const openListing = (portalHandle: string) =>
    navigate(generatePath(listingNode.path, { orgId, projectId, agentId, envId, portalHandle }), {
      state: returnToState(location),
    });
  const a2aSettingsTo = a2aSettingsHref(orgId, projectId, agentId);

  if (gatewayOff) return <ModuleRequiredPage title="Publish" module="AI Gateway" />;

  const isLoading = agentQuery.isLoading || (external && listingsQuery.isLoading);
  // Nothing to show at all: the agent can't be read, or isn't one that is published.
  const pageNotice: Omit<React.ComponentProps<typeof StateNotice>, "contained" | "compact"> | null =
    agentQuery.isError
      ? {
          icon: ServerCrash,
          tone: "error",
          title: "Couldn't load the agent",
          description: agentLoadFailure(agentQuery.error),
        }
      : agent && !external
        ? {
            icon: Store,
            title: "Only external A2A agents can be published",
            description: "Publishing lists an external A2A agent on your AI Hubs.",
          }
        : null;
  // No card anyone can read, and no listing to open: the notice instead of the portals. Not
  // after a failed refetch, though: then the portals card shows the error and Try again.
  const blocked =
    !listingsQuery.error && listings?.cardStatus === "NOT_EXPOSED" && listings.list.length === 0;

  return (
    <PageLayout title="Publish" disableIcon>
      {isLoading ? (
        <LoadingBox label="Loading the agent's listings" height={200} />
      ) : pageNotice ? (
        <StateNotice {...pageNotice} />
      ) : blocked ? (
        <NoAgentCardNotice a2aSettingsTo={a2aSettingsTo} />
      ) : (
        <Stack spacing={3}>
          <AgentCardStatusNote status={listings?.cardStatus} a2aSettingsTo={a2aSettingsTo} />
          <PortalsPublishCard
            orgName={orgId}
            itemNoun="agent"
            listings={listings?.list}
            listingsLoading={listingsQuery.isLoading}
            listingsError={listingsQuery.error}
            onRetryListings={() => void listingsQuery.refetch()}
            canPublish={canPublish}
            canStartListing={cardReady}
            canReadPortals={canReadPortals}
            onOpenListing={openListing}
          />
        </Stack>
      )}
    </PageLayout>
  );
}

/** Why the agent couldn't be read: waiting only helps when the failure isn't access or absence. */
function agentLoadFailure(error: unknown): string {
  const status = (error as { status?: unknown } | null)?.status;
  if (status === 403) return "You don't have access to this agent.";
  if (status === 404) return "This agent no longer exists.";
  return `${getErrorMessage(error)} Wait a few minutes and try again.`;
}

export default AgentPublishPage;
