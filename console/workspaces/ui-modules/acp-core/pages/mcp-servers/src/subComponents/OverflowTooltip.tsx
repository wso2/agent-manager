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

import { cloneElement, useState, type ReactElement } from "react";
import { Tooltip } from "@wso2/oxygen-ui";

/** Shows `title` in a tooltip only while the child's text is cut off. */
export function OverflowTooltip({
  title,
  children,
}: {
  title: string;
  children: ReactElement<{ onMouseEnter?: (e: React.MouseEvent<HTMLElement>) => void }>;
}) {
  const [overflowing, setOverflowing] = useState(false);
  return (
    <Tooltip title={overflowing ? title : ""}>
      {cloneElement(children, {
        onMouseEnter: (e: React.MouseEvent<HTMLElement>) => {
          const el = e.currentTarget;
          setOverflowing(el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight);
          children.props.onMouseEnter?.(e);
        },
      })}
    </Tooltip>
  );
}
