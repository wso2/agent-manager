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

import { useMemo } from "react";
import { Alert, AlertTitle, Box, Stack } from "@wso2/oxygen-ui";
import { useListModels } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  accessControlAllows,
  joinNames,
  providerRequestFor,
  targetsOnProvider,
  type ProviderRequest,
} from "@agent-management-platform/shared-component";
import type { LLMAccessControl } from "@agent-management-platform/types";

export interface ModelPathsNoticeProps {
  orgName: string;
  /** The provider's handle, which Model targets name. */
  providerHandle: string;
  template: string | undefined;
  /** The access control to check: the saved one, or the draft being edited. */
  accessControl: LLMAccessControl | undefined;
}

/**
 * Warns about the paths Models call through the provider's route that its access control turns
 * away: the gateway refuses to deploy those Models (PROVIDER_ROUTE_CLOSED or a failed deploy).
 */
export function ModelPathsNotice({
  orgName,
  providerHandle,
  template,
  accessControl,
}: ModelPathsNoticeProps) {
  const canReadModels = useFeatureAccess("model_read");
  const { data } = useListModels(
    { orgName },
    { provider: providerHandle, limit: 100 },
    { enabled: canReadModels && !!providerHandle },
  );

  const blocked = useMemo(() => {
    const out: { request: ProviderRequest; models: string[] }[] = [];
    for (const model of data?.list ?? []) {
      const name = model.spec.displayName || model.metadata.name;
      for (const target of targetsOnProvider(model, providerHandle)) {
        const request = providerRequestFor(template, target.name);
        if (!request || accessControlAllows(accessControl, request)) continue;
        const entry = out.find(
          (b) => b.request.path === request.path && b.request.method === request.method,
        );
        if (!entry) out.push({ request, models: [name] });
        else if (!entry.models.includes(name)) entry.models.push(name);
      }
    }
    return out;
  }, [accessControl, data, providerHandle, template]);

  if (blocked.length === 0) return null;
  return (
    <Stack spacing={1}>
      {blocked.map(({ request, models }) => (
        <Alert key={`${request.method} ${request.path}`} severity="warning">
          <AlertTitle>
            Access control blocks {request.method} {request.path}
          </AlertTitle>
          <Box component="span">
            Models can&apos;t be deployed through this route until it allows that path. Used by{" "}
            {joinNames(models)}.
          </Box>
        </Alert>
      ))}
    </Stack>
  );
}
