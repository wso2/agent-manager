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

import { Chip, Tooltip } from "@wso2/oxygen-ui";
import type { ManagedStatus } from "@agent-management-platform/types";

// Short badge labels by managing module; others read "Managed by <module> · <source>".
const MANAGED_BADGE_LABELS: Record<string, string> = {
  "ai-gateway": "Gateway import",
};

// Who manages a resource, by managing module; others read "Managed by <module> from <source>."
const MANAGED_BY: Record<string, (source: string) => string> = {
  "ai-gateway": (source) => `Managed by the gateway "${source}".`,
};

/** Why a managed resource cannot be changed or deleted here, for tooltips and notes. */
export function managedLockReason(managed: ManagedStatus): string {
  const managedBy =
    MANAGED_BY[managed.manager]?.(managed.sourceLabel) ??
    `Managed by ${managed.managerDisplayName} from ${managed.sourceLabel}.`;
  return (
    `${managedBy} Change or remove it there.` +
    (managed.managerActive ? "" : ` ${managed.managerDisplayName} is off; it stays locked.`)
  );
}

/** The badge text for a managed resource. */
export function managedBadgeLabel(managed: ManagedStatus): string {
  return (
    MANAGED_BADGE_LABELS[managed.manager] ??
    `Managed by ${managed.managerDisplayName} · ${managed.sourceLabel}`
  );
}

interface ManagedBadgeProps {
  managed?: ManagedStatus;
}

/** "Gateway import" on a resource a module manages, with the reason on hover; nothing otherwise. */
export function ManagedBadge({ managed }: ManagedBadgeProps) {
  if (!managed) return null;
  return (
    <Tooltip title={managedLockReason(managed)}>
      <Chip size="small" variant="outlined" color="info" label={managedBadgeLabel(managed)} />
    </Tooltip>
  );
}
