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
 * - "page-unavailable": the module is on, but the server leaves this page out. It lists
 *   only the pages the signed-in user may open, so the page is either turned off or not
 *   this user's to see: the text says both, and does not ask for a module to be enabled.
 * - "not-installed": the module's backend is not installed; its setup page has the steps.
 */
export type ModuleRequiredReason = "not-enabled" | "page-unavailable" | "not-installed";

/** The headline, shared by the dialog and the page. */
export const moduleRequiredTitle = (
  reason: ModuleRequiredReason,
  module: string,
  item: string | null,
) =>
  reason === "page-unavailable"
    ? `${item} is not available`
    : `${item} requires the ${module} module`;

/** The sentence under the title, shared by the dialog and the page. */
export const moduleRequiredText = (
  reason: ModuleRequiredReason,
  module: string,
  item: string | null,
) => {
  switch (reason) {
    case "not-installed":
      return (
        `The ${module} module is not installed for this deployment. An administrator can ` +
        `install it by following the module's setup steps, after which ${item} becomes available.`
      );
    case "page-unavailable":
      return (
        `The ${module} module is enabled, but ${item} is not available. It may be turned ` +
        `off for this deployment, or your account may not have access to it. Contact an ` +
        `administrator.`
      );
    default:
      return (
        `The ${module} module is not enabled for this deployment. An administrator can ` +
        `enable it in the server configuration, after which ${item} becomes available.`
      );
  }
};

/**
 * The label of the docs link, or null when the docs have nothing to offer: a module that
 * is not installed is set up from its setup page, and a page that is unavailable while
 * its module is on is not fixed by enabling the module.
 */
export const moduleDocsLabel = (reason: ModuleRequiredReason, module: string) =>
  reason === "not-enabled" ? `How to enable ${module}` : null;
