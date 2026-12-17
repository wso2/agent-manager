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

import type { ReactNode } from "react";
import { Skeleton } from "@wso2/oxygen-ui";
import { Lock } from "@wso2/oxygen-ui-icons-react";
import { useParams } from "react-router-dom";
import { PageLayout, StateNotice } from "@agent-management-platform/views";
import { unmanagedAgentsPath } from "../ShadowAIDiscovery/shadowUi";
import { useShadowAccess } from "../ShadowAIDiscovery/useShadowAccess";
import { FindingDetail } from "./FindingDetail";
import { OnboardFinding } from "./OnboardFinding";

/**
 * Shows the page only to callers with the permission it needs (organization admins, by
 * default): reading an agent needs read; onboarding it needs update, and agent create for the
 * external agent it makes. The services check the same.
 */
function ShadowAccessGate({ onboard, children }: { onboard?: boolean; children: ReactNode }) {
  const access = useShadowAccess();
  if (!access.resolved) {
    return (
      <PageLayout title="Agent" disableIcon>
        <Skeleton variant="rounded" height={240} />
      </PageLayout>
    );
  }
  if (!(onboard ? access.canOnboard : access.canRead)) {
    return (
      <PageLayout title="Agent" disableIcon>
        <StateNotice
          icon={Lock}
          title="You don't have access to this agent"
          description="Unmanaged agents are found by Agent Discovery, which is available to organization administrators."
        />
      </PageLayout>
    );
  }
  return children;
}

/** An unmanaged agent's page: what its platform reports, the evidence, and onboarding. */
export function UnmanagedAgentPage() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const access = useShadowAccess();
  return (
    <ShadowAccessGate>
      <FindingDetail
        orgName={orgId}
        canOnboard={access.canOnboard}
        canDelete={access.canDelete}
        listPath={unmanagedAgentsPath(orgId)}
      />
    </ShadowAccessGate>
  );
}

/** Onboarding an unmanaged agent as an external agent. */
export function UnmanagedAgentOnboardPage() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  return (
    <ShadowAccessGate onboard>
      <OnboardFinding orgName={orgId} listPath={unmanagedAgentsPath(orgId)} />
    </ShadowAccessGate>
  );
}
