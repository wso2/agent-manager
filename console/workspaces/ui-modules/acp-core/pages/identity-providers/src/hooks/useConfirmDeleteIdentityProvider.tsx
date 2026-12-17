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

import { Trash } from "@wso2/oxygen-ui-icons-react";
import { useDeleteIdentityProvider } from "@agent-management-platform/api-client";
import { useConfirmationDialog } from "@agent-management-platform/shared-component";
import type { IdentityProvider } from "@agent-management-platform/types";

/**
 * Asks before deleting an identity provider. A refusal (keys still use it) is shown by the
 * mutation's own error notification; `onDeleted` runs only after a delete.
 */
export function useConfirmDeleteIdentityProvider(orgName: string, onDeleted?: () => void) {
  const { addConfirmation } = useConfirmationDialog();
  const { mutate: deleteIdentityProvider } = useDeleteIdentityProvider();

  return (idp: IdentityProvider) =>
    addConfirmation({
      analytics: { entity: "identity-provider", action: "delete" },
      title: "Delete Identity Provider",
      description:
        `This removes "${idp.displayName}" from the platform, with its stored credential. Its ` +
        "OAuth2 clients must be deleted first." +
        (idp.agentId?.enabled
          ? " It is configured for AgentID, so it cannot be deleted while agents have an identity from it."
          : "") +
        " This can't be undone.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        deleteIdentityProvider(
          { orgName, identityProviderId: idp.id },
          { onSuccess: () => onDeleted?.() },
        ),
    });
}
