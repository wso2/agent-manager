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

import { createContext, useContext, type ComponentType, type ReactNode } from 'react';

export interface AgentFrameValue {
  /** Exact paths of the agent's tab pages; only these show the agent header. */
  tabPaths: string[];
  /** Breadcrumb, agent header and tab bar. `actions` are the page's own header actions. */
  Header: ComponentType<{ actions?: ReactNode }>;
}

const AgentFrameContext = createContext<AgentFrameValue | null>(null);

/**
 * Supplies the agent header and tab bar. A page that uses PageLayout and sits
 * on one of `tabPaths` shows it in place of its own title header, so the
 * agent's pages read as tabs of one page.
 */
export const AgentFrameProvider = AgentFrameContext.Provider;

export function useAgentFrame(): AgentFrameValue | null {
  return useContext(AgentFrameContext);
}
