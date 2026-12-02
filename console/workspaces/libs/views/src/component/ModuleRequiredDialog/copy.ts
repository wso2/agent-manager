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

/**
 * Why a module's pages are not available:
 * - "not-enabled": the server does not serve them; an administrator turns the module on
 *   in the server's configuration.
 * - "not-installed": the module's backend is not installed; its setup page has the steps.
 */
export type ModuleRequiredReason = "not-enabled" | "not-installed";

/** The sentence under the title, shared by the dialog and the page. */
export const moduleRequiredText = (
  reason: ModuleRequiredReason,
  module: string,
  item: string | null,
) =>
  reason === "not-installed"
    ? `The ${module} module is not installed for this deployment. An administrator can ` +
      `install it by following the module's setup steps, after which ${item} becomes available.`
    : `The ${module} module is not enabled for this deployment. An administrator can ` +
      `enable it in the server configuration, after which ${item} becomes available.`;
