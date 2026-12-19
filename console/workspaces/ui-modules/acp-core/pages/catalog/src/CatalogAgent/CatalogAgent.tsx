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

import { Box, Button, CircularProgress, Stack, Typography } from "@wso2/oxygen-ui";
import { Bot, ExternalLink } from "@wso2/oxygen-ui-icons-react";
import { markdownToPlainText, PageLayout, StateNotice, useReturnTo } from "@agent-management-platform/views";
import { useGetCatalogAgent } from "@agent-management-platform/api-client";
import {
  AgentPageColumns,
  ClampedText,
  LabelChips,
  Property,
  PropertiesSidebar,
  SectionCard,
  SidebarHeading,
  TimeAgo,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap, type CatalogAgent as CatalogAgentEntry } from "@agent-management-platform/types";
import { Link, generatePath, useParams } from "react-router-dom";

const catalogRoute = absoluteRouteMap.children.org.children.catalog;

/** The creator's name, or Unknown when the agent records none. */
function CreatedBy({ agent }: { agent: CatalogAgentEntry }) {
  if (!agent.createdBy) {
    return (
      <Typography variant="body2" color="text.secondary" component="span">
        Unknown
      </Typography>
    );
  }
  return <>{agent.createdBy.displayName ?? agent.createdBy.id}</>;
}

/** What the agent is: its description. */
function AboutCard({ agent }: { agent: CatalogAgentEntry }) {
  // Checked after converting: a description of only marks, such as "---", has no text.
  const description = markdownToPlainText(agent.description ?? "");
  return (
    <SectionCard title="About">
      {description ? (
        <ClampedText text={description} />
      ) : (
        <Typography variant="body2" color="text.secondary">
          No description
        </Typography>
      )}
    </SectionCard>
  );
}

/** The identity the agent carries from a trusted identity provider, if it has one. */
function IdentityCard({ agent }: { agent: CatalogAgentEntry }) {
  const identity = agent.identity;
  return (
    <SectionCard title="Identity" hint="The identity the agent's tokens carry from a trusted identity provider.">
      {identity ? (
        <Stack spacing={1.25}>
          <Property label="Issuer">{identity.issuer}</Property>
          {identity.claims.map((c) => (
            <Property key={c.claim} label={c.claim}>
              {c.value}
            </Property>
          ))}
        </Stack>
      ) : (
        <Typography variant="body2" color="text.secondary">
          No trusted identity
        </Typography>
      )}
    </SectionCard>
  );
}

/** What does not change per environment: project, created when and by whom, labels. */
function Sidebar({ agent }: { agent: CatalogAgentEntry }) {
  const labels = agent.labels ?? {};
  return (
    <PropertiesSidebar>
      <Box>
        <SidebarHeading title="Details" />
        <Stack spacing={1.25}>
          <Property label="Project">{agent.project.displayName || agent.project.name}</Property>
          <Property label="Created">
            <TimeAgo iso={agent.createdAt} />
          </Property>
          <Property label="Created by">
            <CreatedBy agent={agent} />
          </Property>
          <Property label="Last updated">
            <TimeAgo iso={agent.updatedAt} />
          </Property>
        </Stack>
      </Box>
      <Box>
        <SidebarHeading title="Labels" />
        {Object.keys(labels).length > 0 ? (
          <LabelChips labels={labels} />
        ) : (
          <Typography variant="body2" color="text.secondary">
            None
          </Typography>
        )}
      </Box>
    </PropertiesSidebar>
  );
}

/** An agent as the Catalog shows it, with a link on to its page in its project. */
export function CatalogAgent() {
  const {
    orgId = "",
    catalogProjectId = "",
    catalogAgentId = "",
  } = useParams<{ orgId: string; catalogProjectId: string; catalogAgentId: string }>();
  const { data: agent, isLoading, error } = useGetCatalogAgent({
    orgName: orgId,
    projName: catalogProjectId,
    agentName: catalogAgentId,
  });

  // The list as it was when this page was opened; the plain list on a direct visit.
  const backHref = useReturnTo(generatePath(catalogRoute.path, { orgId }));
  const pageProps = { backHref, backLabel: "Back to catalog", disableIcon: true };

  if (isLoading) {
    return (
      <PageLayout title={catalogAgentId} {...pageProps}>
        <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 320 }}>
          <CircularProgress aria-label="Loading agent" />
        </Box>
      </PageLayout>
    );
  }

  if (error || !agent) {
    return (
      <PageLayout title="Agent not found" {...pageProps}>
        <StateNotice
          icon={Bot}
          tone={error ? "error" : "info"}
          title={error ? "Couldn't load the agent" : "Agent not found"}
          description={
            error
              ? "The catalog could not load this agent. Try again later."
              : `There is no agent "${catalogAgentId}" in project "${catalogProjectId}".`
          }
          actions={
            <Button variant="contained" component={Link} to={backHref}>
              Go to catalog
            </Button>
          }
        />
      </PageLayout>
    );
  }

  const projectAgentPath = generatePath(
    absoluteRouteMap.children.org.children.projects.children.agents.path,
    { orgId, projectId: agent.project.name, agentId: agent.name },
  );

  return (
    <PageLayout
      title={agent.displayName}
      description={`Agent in ${agent.project.displayName || agent.project.name}`}
      {...pageProps}
      actions={
        <Button
          variant="contained"
          component={Link}
          to={projectAgentPath}
          startIcon={<ExternalLink size={16} />}
        >
          Open in project
        </Button>
      }
    >
      <AgentPageColumns
        main={
          <>
            <AboutCard agent={agent} />
            <IdentityCard agent={agent} />
          </>
        }
        sidebar={<Sidebar agent={agent} />}
      />
    </PageLayout>
  );
}

export default CatalogAgent;
