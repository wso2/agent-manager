/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
import { Collapse } from "@wso2/oxygen-ui";

const prefersReducedMotion = () =>
  typeof window !== "undefined" &&
  !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

interface AppearProps {
  /** Open with the collapse transition; false shows the content at once. */
  animate: boolean;
  /** Which way it opens: down (the default) or sideways. */
  orientation?: "vertical" | "horizontal";
  children: ReactNode;
}

/**
 * Opens its content with Oxygen's collapse transition when it first appears, so a new
 * message, chat or panel eases in rather than jumping into place. Content that was
 * already there (a reloaded conversation) is shown at once, and so is everything for
 * users who prefer reduced motion.
 */
export function Appear({ animate, orientation = "vertical", children }: AppearProps) {
  return (
    <Collapse
      in
      // Only read when it mounts, so the preference is checked then, with no listener
      // kept per message.
      appear={animate && !prefersReducedMotion()}
      orientation={orientation}
      timeout={220}
      sx={
        orientation === "horizontal"
          ? {
              flexShrink: 0,
              // A side panel keeps the full height of its row while it opens.
              "& .MuiCollapse-wrapper, & .MuiCollapse-wrapperInner": { height: "100%" },
            }
          : { width: "100%", flexShrink: 0 }
      }
    >
      {children}
    </Collapse>
  );
}
