/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import { DrawerPanel } from "@wso2/oxygen-ui";
import type { ReactNode } from "react";

export interface DrawerContentProps {
  children: ReactNode;
  /**
   * The body stops scrolling and its child fills the height left below the
   * header, so content that scrolls its own regions (side-by-side columns)
   * can size itself with `height: 100%` instead of guessing the header height.
   */
  fill?: boolean;
}

/** Scrollable body of a {@link DrawerWrapper}. */
export function DrawerContent({ children, fill = false }: DrawerContentProps) {
  return (
    <DrawerPanel.Body
      sx={[
        { display: "flex", flexDirection: "column", gap: 2 },
        fill && { overflow: "hidden", "& > *": { flex: 1, minHeight: 0 } },
      ]}
    >
      {children}
    </DrawerPanel.Body>
  );
}
