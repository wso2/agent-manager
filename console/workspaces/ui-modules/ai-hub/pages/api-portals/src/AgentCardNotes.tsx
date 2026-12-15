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

import { Link } from "react-router-dom";
import { Button } from "@wso2/oxygen-ui";
import { FileQuestion } from "@wso2/oxygen-ui-icons-react";
import { buildConfigureTabHref, StateNotice } from "@agent-management-platform/views";
import type { AgentPublicationCardStatus } from "@agent-management-platform/types";
import { PublishNote } from "./subComponents/PublishNote";

/**
 * The environment whose card the AI Hub publishes: the server reads the agent's card in the
 * organization's default environment (the AI Gateway's agent catalog), whichever environment
 * the page is opened in.
 */
export const CARD_ENVIRONMENT = "default";

/** The agent's A2A settings in the environment its card is published from. */
export function a2aSettingsHref(orgId: string, projectId: string, agentId: string): string {
  return buildConfigureTabHref(orgId, projectId, agentId, "a2a", CARD_ENVIRONMENT);
}

/**
 * Why the agent can't be published now, above the portals or the listing: its Agent Card isn't
 * fetched yet, or nobody can read it (the gateway doesn't serve the agent and it has no card
 * URL). Nothing when the card is ready. A listing that holds a card stays usable meanwhile.
 */
export function AgentCardStatusNote({
  status,
  a2aSettingsTo,
}: {
  status: AgentPublicationCardStatus | undefined;
  a2aSettingsTo: string;
}) {
  if (status === "NOT_READY") {
    return (
      <PublishNote
        severity="warning"
        title="The Agent Card hasn't been fetched yet"
        action={{ label: "Go to A2A settings", to: a2aSettingsTo }}
      >
        A listing carries the agent&apos;s Agent Card. Wait a few minutes, or check the card URL
        of the default environment under Configure → A2A.
      </PublishNote>
    );
  }
  if (status === "FAILED") {
    // Fetching failed for good: nothing changes until the card URL or the agent is fixed.
    return (
      <PublishNote
        severity="warning"
        title="The Agent Card couldn't be fetched"
        action={{ label: "Go to A2A settings", to: a2aSettingsTo }}
      >
        Check the agent&apos;s card URL in its A2A settings (default environment), then refresh the
        card there.
      </PublishNote>
    );
  }
  if (status === "NOT_EXPOSED") {
    return (
      <PublishNote
        severity="warning"
        title="The agent's card can't be read"
        action={{ label: "Go to A2A settings", to: a2aSettingsTo }}
      >
        In the default environment the AI Gateway doesn&apos;t serve this agent and it has no card
        URL. Listings that already hold a card can still be opened, updated and unpublished.
      </PublishNote>
    );
  }
  return null;
}

/**
 * Instead of the portals: the agent's card can't be read and it isn't listed anywhere, so there
 * is nothing to show. A listing needs the card: the portal shows the agent from it.
 */
export function NoAgentCardNotice({ a2aSettingsTo }: { a2aSettingsTo: string }) {
  return (
    <StateNotice
      icon={FileQuestion}
      tone="warning"
      title="Register the agent's card URL first"
      description="A listing carries the agent's Agent Card. Add its card URL for the default environment under Configure → A2A, or route the agent through the AI Gateway there."
      actions={
        <Button variant="contained" component={Link} to={a2aSettingsTo}>
          Go to A2A settings
        </Button>
      }
    />
  );
}
