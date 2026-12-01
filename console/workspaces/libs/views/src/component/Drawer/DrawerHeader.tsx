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

import { DrawerPanel, IconButton } from "@wso2/oxygen-ui";
import { Maximize2, Minimize2 } from "@wso2/oxygen-ui-icons-react";
import type { ReactNode } from "react";

export interface DrawerHeaderProps {
  icon: ReactNode;
  title: string;
  onClose: () => void;
  /** Secondary detail shown right of the title, e.g. a timestamp. */
  meta?: ReactNode;
  isFullscreen?: boolean;
  onToggleFullscreen?: () => void;
}

/**
 * Header row for {@link DrawerWrapper}. The expand toggle stays a plain button
 * rather than `DrawerPanel.ExpandButton` because callers own the expanded
 * state through `fullscreen`/`onToggleFullscreen`, not the panel's context.
 */
export function DrawerHeader(
  { icon, title, onClose, meta, isFullscreen, onToggleFullscreen }: DrawerHeaderProps
) {
  return (
    <DrawerPanel.Header>
      <DrawerPanel.Title icon={icon}>{title}</DrawerPanel.Title>
      {meta}
      <DrawerPanel.Actions>
        {onToggleFullscreen && (
          <IconButton
            size="small"
            onClick={onToggleFullscreen}
            aria-label={isFullscreen ? "Exit fullscreen" : "Fullscreen"}
          >
            {isFullscreen ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
          </IconButton>
        )}
        <DrawerPanel.CloseButton onClick={onClose} />
      </DrawerPanel.Actions>
    </DrawerPanel.Header>
  );
}
