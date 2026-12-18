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

import { IconButton, Tooltip } from "@wso2/oxygen-ui";
import { CloudOff, RefreshCw, Upload } from "@wso2/oxygen-ui-icons-react";
import { ROW_ACTION_LABELS, type RowAction } from "@agent-management-platform/shared-component";

const ICONS: Record<RowAction, typeof Upload> = {
  deploy: Upload,
  redeploy: RefreshCw,
  undeploy: CloudOff,
};

export interface PlacementActionButtonProps {
  action: RowAction;
  gatewayName: string;
  disabled?: boolean;
  onClick: () => void;
}

/** A deploy, deploy-again or undeploy row action: an icon button named by its label. */
export function PlacementActionButton({
  action,
  gatewayName,
  disabled = false,
  onClick,
}: PlacementActionButtonProps) {
  const Icon = ICONS[action];
  const label = ROW_ACTION_LABELS[action];
  const preposition = action === "undeploy" ? "from" : "to";
  return (
    <Tooltip title={`${label} ${preposition} ${gatewayName}`}>
      {/* A span keeps the tooltip working while the button is disabled. */}
      <span>
        <IconButton
          size="small"
          color={action === "undeploy" ? "error" : "primary"}
          aria-label={label}
          disabled={disabled}
          onClick={onClick}
        >
          <Icon size={16} />
        </IconButton>
      </span>
    </Tooltip>
  );
}
