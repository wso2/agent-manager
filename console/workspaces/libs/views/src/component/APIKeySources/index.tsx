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

import { createContext, useContext } from "react";
import type { PluginAPIKeySourceContribution } from "@agent-management-platform/types";

/** An active api-key-source contribution, as the shell's plugin host resolved it. */
export interface APIKeySourceOption extends PluginAPIKeySourceContribution {
  /** Unique across plugins: "<plugin>:<contribution>". */
  key: string;
  pluginId: string;
}

export interface APIKeySourcesState {
  /** Active sources, sorted by `order`. */
  sources: APIKeySourceOption[];
  /** True while a source has not settled (its activation is still running). */
  isPending: boolean;
}

/**
 * The API key sources modules contribute to the organization's Credentials page (in
 * acp-core): active ones only, sorted by `order`. Each source's keys come from its own
 * `useSource` hook, which the page runs.
 */
const APIKeySourcesContext = createContext<APIKeySourcesState>({ sources: [], isPending: false });

export const APIKeySourcesProvider = APIKeySourcesContext.Provider;

/** Active API key sources, sorted; empty outside a plugin host (tests, stories). */
export function useAPIKeySources(): APIKeySourceOption[] {
  return useContext(APIKeySourcesContext).sources;
}

/** Whether more API key sources may still activate; false outside a plugin host. */
export function useAPIKeySourcesPending(): boolean {
  return useContext(APIKeySourcesContext).isPending;
}
