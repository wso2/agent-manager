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

import { DrawerPanel } from "@wso2/oxygen-ui";
import type { ReactNode } from "react";

export interface DrawerContentProps {
  children: ReactNode;
}

/** Scrollable body of a {@link DrawerWrapper}. */
export function DrawerContent({ children }: DrawerContentProps) {
  return (
    <DrawerPanel.Body
      sx={{ display: "flex", flexDirection: "column", gap: 2 }}
    >
      {children}
    </DrawerPanel.Body>
  );
}
