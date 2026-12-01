/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { useMemo, type ReactNode } from "react";
import { authMode } from "@agent-management-platform/auth";
import { globalConfig } from "@agent-management-platform/types";
import {
  FeatureManagementProvider,
  type FeatureFlags,
} from "@agent-management-platform/feature-management";
import { FullPageLoader } from "@agent-management-platform/views";
import type { UseFeatureAccess } from "../../types/featureAccess";

const allowAll: UseFeatureAccess = () => ({ isLoading: false });

/**
 * Users, groups, roles, profiles and agent identities live in the identity
 * provider. With file sign-in there is none, so these stay off whatever the
 * config says: the API refuses them, and their pages would only show errors.
 */
const NEEDS_IDENTITY_PROVIDER: Partial<FeatureFlags> = {
  enableAgentIdentity: false,
  enableProfileManagement: false,
  enableUserManagement: false,
};

interface FeatureAccessBridgeProps {
  featureFlags?: Partial<FeatureFlags>;
  /** Must be the same function on every render, like any hook. */
  useAccess?: UseFeatureAccess;
  children: ReactNode;
}

/** Runs the app's access hook inside the auth providers and feeds feature management. */
export function FeatureAccessBridge({
  featureFlags,
  useAccess = allowAll,
  children,
}: FeatureAccessBridgeProps) {
  const { featureAccess, isLoading } = useAccess();
  // Props from the embedding app win over the runtime config.
  const resolvedFeatureFlags = useMemo(
    () => ({
      ...globalConfig.featureFlags,
      ...featureFlags,
      ...(authMode === "thunder" ? {} : NEEDS_IDENTITY_PROVIDER),
    }),
    [featureFlags],
  );
  // Hold the app until access is known: hasAccess allows unset keys, so rendering
  // now would flash (or auto-run) actions the user can't perform. Children therefore
  // never see a loading state, so isAccessLoading is left at its default (false).
  if (isLoading) return <FullPageLoader />;
  return (
    <FeatureManagementProvider
      featureFlags={resolvedFeatureFlags}
      featureAccess={featureAccess}
    >
      {children}
    </FeatureManagementProvider>
  );
}
