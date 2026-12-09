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
import { useDeleteIdp } from "@agent-management-platform/api-client";
import { useConfirmationDialog } from "@agent-management-platform/shared-component";
import type { Idp } from "@agent-management-platform/types";

/**
 * Asks before deleting an identity provider. A refusal (keys still use it) is shown by the
 * mutation's own error notification; `onDeleted` runs only after a delete.
 */
export function useConfirmDeleteIdp(orgName: string, onDeleted?: () => void) {
  const { addConfirmation } = useConfirmationDialog();
  const { mutate: deleteIdp } = useDeleteIdp();

  return (idp: Idp) =>
    addConfirmation({
      analytics: { entity: "identity-provider", action: "delete" },
      title: "Delete Identity Provider",
      description:
        `Are you sure you want to delete "${idp.displayName}"? Applications relying on it ` +
        "will no longer be able to obtain tokens. This action can't be undone.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        deleteIdp({ orgName, idpId: idp.id }, { onSuccess: () => onDeleted?.() }),
    });
}
