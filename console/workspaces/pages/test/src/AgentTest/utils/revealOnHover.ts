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

/**
 * Styles for a container whose `selector` child (a row's delete button, a message's
 * copy button) shows only while the container is hovered or holds focus. By CSS alone,
 * so moving the pointer renders nothing. A touch screen has no hover, so there the
 * child always shows. `resting` is its opacity otherwise: 1 keeps it shown, as for a
 * selected row.
 */
export const revealOnHover = (selector: string, resting: 0 | 1 = 0) =>
  ({
    [`& ${selector}`]: { opacity: resting, transition: "opacity 120ms ease" },
    [`&:hover ${selector}, &:focus-within ${selector}`]: { opacity: 1 },
    "@media (hover: none)": { [`& ${selector}`]: { opacity: 1 } },
  }) as const;
