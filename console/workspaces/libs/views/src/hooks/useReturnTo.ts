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

import { useLocation, type Location } from "react-router-dom";

export interface ReturnToState {
    from?: string;
    /**
     * Set by an opener that exists to switch to a resource (the top bar's project
     * switcher): once created, the create page opens the new resource instead of
     * returning to `from`. Cancel and Back still return to `from`.
     */
    openCreated?: boolean;
}

/** Whether the page that opened this create page asked for the new resource to be opened. */
export const useOpenCreated = (): boolean =>
    (useLocation().state as ReturnToState | null)?.openCreated === true;

/** Router state for links into a create/edit page so it can return to the current page. */
export const returnToState = (location: Location): ReturnToState => ({
    from: `${location.pathname}${location.search}`,
});

/**
 * Where a create/edit page's Back/Cancel should go: the page that opened it
 * (`location.state.from`), else `fallback` on a direct visit.
 */
export const useReturnTo = (fallback: string): string => {
    const location = useLocation();
    const from = (location.state as ReturnToState | null)?.from;
    // Only same-app absolute paths; ignore anything that could leave the console.
    const isSafe = typeof from === "string" && from.startsWith("/")
        && !from.startsWith("//") && !from.includes("\\");
    return isSafe
        ? from
        : fallback;
};
