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

import { Button } from "@wso2/oxygen-ui";
import { ExternalLink, Lock } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink } from "react-router-dom";
import { globalConfig } from "@agent-management-platform/types";
import {
  moduleDocsLabel,
  moduleRequiredText,
  moduleRequiredTitle,
  type ModuleRequiredReason,
} from "./copy";
import { NoDataFound } from "../NoDataFound";
import { PageLayout } from "../PageLayout";

export interface ModuleRequiredPageProps {
  /** The page the user opened, e.g. "Logs". */
  title: string;
  /** The module it needs, by display name, e.g. "AI Observability". */
  module: string;
  /** Docs page on enabling the module, appended to docsUrl; the docs home if unset. */
  docsPath?: string;
  /** Why the module's pages are missing. Defaults to "not-enabled". */
  reason?: ModuleRequiredReason;
  /** The module's setup page (an in-app path), offered in place of the docs link. */
  setupHref?: string;
}

/**
 * Shown in place of a page whose module isn't turned on, for someone who opens its URL
 * directly (a bookmark, a shared link). Says the same as ModuleRequiredDialog, which the
 * page's locked menu item opens.
 */
export function ModuleRequiredPage({
  title,
  module,
  docsPath,
  reason = "not-enabled",
  setupHref,
}: ModuleRequiredPageProps) {
  const docsLabel = moduleDocsLabel(reason, module, title);
  const docsHref = globalConfig?.docsUrl && docsLabel
    ? `${globalConfig.docsUrl.replace(/\/+$/, "")}${docsPath ?? "/"}`
    : undefined;
  return (
    <PageLayout title={title} avatar={null}>
      <NoDataFound
        iconElement={Lock}
        message={moduleRequiredTitle(reason, module, title)}
        subtitle={moduleRequiredText(reason, module, title)}
        action={
          setupHref ? (
            <Button component={RouterLink} to={setupHref} variant="outlined">
              Set up {module}
            </Button>
          ) : docsHref && (
            <Button
              component="a"
              href={docsHref}
              target="_blank"
              rel="noopener noreferrer"
              variant="outlined"
              endIcon={<ExternalLink size={16} />}
            >
              {docsLabel}
            </Button>
          )
        }
      />
    </PageLayout>
  );
}
