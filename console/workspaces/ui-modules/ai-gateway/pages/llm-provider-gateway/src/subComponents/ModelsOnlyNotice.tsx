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

import { Alert, AlertTitle, Button } from "@wso2/oxygen-ui";

export interface ModelsOnlyNoticeProps {
  /** What this tab would configure, e.g. "Access control". */
  setting: string;
  /** Opens the Deployment tab, where the route is turned back on. */
  onGoToDeployment?: () => void;
}

/**
 * A Models-only provider has no API route, so a tab that configures the route has nothing to do.
 */
export function ModelsOnlyNotice({ setting, onGoToDeployment }: ModelsOnlyNoticeProps) {
  return (
    <Alert
      severity="info"
      action={
        onGoToDeployment ? (
          <Button color="inherit" size="small" onClick={onGoToDeployment}>
            Open deployment
          </Button>
        ) : undefined
      }
    >
      <AlertTitle>Models only</AlertTitle>
      This provider has no API route, so {setting} doesn&apos;t apply: models call the vendor
      directly with its credential. Add rate limits and guardrails on the model, or turn on
      Deploy API route on the Deployment tab.
    </Alert>
  );
}
