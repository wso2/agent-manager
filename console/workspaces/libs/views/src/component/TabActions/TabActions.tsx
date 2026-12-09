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

import { createContext, useContext, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

/**
 * Where a tabbed card's active tab puts its actions: the element next to the tabs.
 * `undefined` outside a provider, `null` until the element mounts.
 */
const TabActionsSlotContext = createContext<HTMLElement | null | undefined>(undefined);

export interface TabActionsProviderProps {
  /** The element next to the tabs, from a ref callback. */
  slot: HTMLElement | null;
  children: ReactNode;
}

/**
 * Lets the tabs' content put its create button next to the tabs (UX guidelines §1, the
 * tabbed-card exception), including content that a module contributes.
 */
export function TabActionsProvider({ slot, children }: TabActionsProviderProps) {
  return <TabActionsSlotContext.Provider value={slot}>{children}</TabActionsSlotContext.Provider>;
}

/** A tab's actions, rendered next to the tabs, or in place where there is no tabbed card. */
export function TabActions({ children }: { children: ReactNode }) {
  const slot = useContext(TabActionsSlotContext);
  if (slot === undefined) return <>{children}</>;
  return slot ? createPortal(children, slot) : null;
}
