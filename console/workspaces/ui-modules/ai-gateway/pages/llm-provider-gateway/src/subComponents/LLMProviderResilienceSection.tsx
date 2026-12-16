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

import { useEffect, useState } from "react";
import { Button, Stack } from "@wso2/oxygen-ui";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { ResilienceTimeoutFields } from "@agent-management-platform/shared-component";
import type {
  LLMProviderGatewayConfig,
  LLMProviderWithGatewayConfig,
} from "@agent-management-platform/types";

const DURATION_PATTERN = /^\d+(ms|s|m|h)$/;
const DURATION_ERROR = "Enter a duration like 5s, 500ms, or 1m";
const durationError = (value: string) =>
  value.trim() === "" || DURATION_PATTERN.test(value.trim()) ? null : DURATION_ERROR;

export type LLMProviderResilienceSectionProps = {
  providerData: LLMProviderWithGatewayConfig | undefined;
  onUpdate: (fields: LLMProviderGatewayConfig) => Promise<LLMProviderWithGatewayConfig>;
  isUpdating: boolean;
};

/** The gateway's request and idle timeouts for the provider's route. */
export function LLMProviderResilienceSection({
  providerData,
  onUpdate,
  isUpdating,
}: LLMProviderResilienceSectionProps) {
  const access = useResourceAccess("llm_provider_gateway");
  // A provider an AI Gateway manages is read only here.
  const canWrite = access.canWrite && !providerData?.managed;
  const savedTimeout = providerData?.resilience?.timeout ?? "";
  const savedIdle = providerData?.resilience?.idleTimeout ?? "";
  const [timeout, setTimeoutValue] = useState(savedTimeout);
  const [idleTimeout, setIdleTimeout] = useState(savedIdle);

  useEffect(() => {
    setTimeoutValue(savedTimeout);
    setIdleTimeout(savedIdle);
  }, [savedTimeout, savedIdle]);

  const timeoutError = durationError(timeout);
  const idleError = durationError(idleTimeout);
  const dirty = timeout.trim() !== savedTimeout || idleTimeout.trim() !== savedIdle;

  const save = () => {
    const t = timeout.trim();
    const i = idleTimeout.trim();
    void onUpdate({
      resilience: t || i ? { timeout: t || undefined, idleTimeout: i || undefined } : undefined,
    }).catch(() => undefined);
  };

  return (
    <Stack spacing={1.5}>
      <ResilienceTimeoutFields
        disabled={!canWrite}
        requestTimeout={timeout}
        onRequestTimeoutChange={setTimeoutValue}
        requestTimeoutError={timeoutError}
        idleTimeout={idleTimeout}
        onIdleTimeoutChange={setIdleTimeout}
        idleTimeoutError={idleError}
      />
      {canWrite && (
        <Stack direction="row" justifyContent="flex-end">
          <Button
            variant="outlined"
            onClick={save}
            disabled={!dirty || isUpdating || !!timeoutError || !!idleError}
          >
            Save timeouts
          </Button>
        </Stack>
      )}
    </Stack>
  );
}
