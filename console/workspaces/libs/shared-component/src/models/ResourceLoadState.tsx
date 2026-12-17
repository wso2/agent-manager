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

import { Box, Button, CircularProgress } from "@wso2/oxygen-ui";
import { AlertTriangle, Lock } from "@wso2/oxygen-ui-icons-react";
import { Link } from "react-router-dom";
import { PageLayout, StateNotice } from "@agent-management-platform/views";
import { getErrorMessage } from "../utils/errorHelpers";

export interface ResourceLoadStateProps {
  title: string;
  backHref: string;
  backLabel: string;
  isLoading: boolean;
  error?: unknown;
  /** Set when the user may not use the page at all. */
  forbidden?: string;
}

/** The page while its resource loads, when it failed to load, or when the user can't use it. */
export function ResourceLoadState({
  title,
  backHref,
  backLabel,
  isLoading,
  error,
  forbidden,
}: ResourceLoadStateProps) {
  return (
    <PageLayout
      title={title}
      avatar={null}
      backHref={backHref}
      backLabel={backLabel}
      isLoading={isLoading}
    >
      {isLoading ? (
        <Box
          sx={{ minHeight: 376, display: "flex", alignItems: "center", justifyContent: "center" }}
        >
          <CircularProgress aria-label="Loading page" />
        </Box>
      ) : forbidden ? (
        <StateNotice
          contained
          icon={Lock}
          title={forbidden}
          description="Ask an administrator for access."
        />
      ) : (
        <StateNotice
          contained
          tone="error"
          icon={AlertTriangle}
          title={`${title} could not be loaded`}
          description={getErrorMessage(error) || "The request failed. Reload the page."}
          actions={
            <Button variant="outlined" component={Link} to={backHref}>
              {backLabel}
            </Button>
          }
        />
      )}
    </PageLayout>
  );
}
