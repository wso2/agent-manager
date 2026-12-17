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

import { useState } from "react";
import { Alert, Button, Card, CardContent, Stack, Typography } from "@wso2/oxygen-ui";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { modelErrorFromError } from "@agent-management-platform/api-client";
import {
  DeployRouteSwitch,
  getErrorMessage,
  isModelsOnly,
  isReservedModelContext,
  PROVIDER_ROUTE_IN_USE,
  RESERVED_CONTEXT_MESSAGE,
  templateRequiresApiVersion,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { TextInput } from "@agent-management-platform/views";
import type {
  LLMProviderExposure,
  LLMProviderGatewayConfig,
  LLMProviderWithGatewayConfig,
} from "@agent-management-platform/types";

const CONTEXT_PATTERN = /^\/([a-zA-Z0-9_\-/]*[^/])?$/;

/** A provider's own route needs a real context: not empty, not the root. */
const hasRouteContext = (context: string | undefined) =>
  !!context && context !== "/" && CONTEXT_PATTERN.test(context);

function toContextPath(name: string): string {
  const slug = name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return slug ? `/${slug}` : "";
}

/** Checks a context path for a provider's own route; null when it is fine. */
export function validateRouteContext(context: string): string | null {
  const v = context.trim();
  if (!v) return "Context path is required for a provider with its own route";
  if (v === "/" || !CONTEXT_PATTERN.test(v)) {
    return "Context must start with / and have no trailing slash (e.g. /my-provider)";
  }
  if (isReservedModelContext(v)) return RESERVED_CONTEXT_MESSAGE;
  return null;
}

export interface ProviderExposureSectionProps {
  providerData: LLMProviderWithGatewayConfig;
  onUpdate: (fields: LLMProviderGatewayConfig) => Promise<LLMProviderWithGatewayConfig>;
  isUpdating: boolean;
}

/**
 * Whether the provider has its own API route ("Deploy API route") or is Models only. Making it
 * Models only keeps where it is placed, so the route can be undeployed below; giving it a route
 * back asks for a context when it has none.
 */
export function ProviderExposureSection({
  providerData,
  onUpdate,
  isUpdating,
}: ProviderExposureSectionProps) {
  const { canWrite } = useResourceAccess("llm_provider_gateway");
  const locked = !canWrite || !!providerData.managed;
  const saved: LLMProviderExposure = providerData.exposure ?? "route";
  const [exposure, setExposure] = useState<LLMProviderExposure>(saved);
  const needsContext = exposure === "route" && !hasRouteContext(providerData.context);
  const initialContext = toContextPath(providerData.name ?? "");
  const [context, setContext] = useState(initialContext);
  const [contextError, setContextError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const dirty = exposure !== saved;
  // A saved change re-seeds this section (it is keyed by the saved exposure), clearing the guard.
  useUnsavedChangesGuard(!locked && dirty);
  // Azure OpenAI needs an api-version on every request a Model makes, as on create.
  const missingApiVersion =
    isModelsOnly(exposure) &&
    templateRequiresApiVersion(providerData.template) &&
    !providerData.upstream?.main?.apiVersion?.trim();

  const save = async () => {
    if (missingApiVersion) {
      setError(
        "Models call this provider with an API version, and it has none. Add one on the " +
          "Connection tab, then make it Models only.",
      );
      return;
    }
    if (needsContext) {
      const err = validateRouteContext(context);
      setContextError(err);
      if (err) return;
    }
    setError(null);
    try {
      await onUpdate({ exposure, ...(needsContext ? { context: context.trim() } : {}) });
    } catch (err) {
      const refused = modelErrorFromError(err);
      setError(
        refused?.code === PROVIDER_ROUTE_IN_USE
          ? "LLM proxies use this provider's route, so it can't become Models only. Remove it " +
              "from those proxies first, then try again."
          : getErrorMessage(err) || "Failed to save the provider's route setting.",
      );
    }
  };

  return (
    <Card variant="outlined">
      <CardContent>
        <Stack spacing={1.5}>
          <Typography variant="subtitle1">API route</Typography>
          <DeployRouteSwitch
            checked={!isModelsOnly(exposure)}
            onChange={(checked) => {
              setExposure(checked ? "route" : "none");
              setError(null);
            }}
            disabled={locked || isUpdating}
          />
          {dirty && needsContext && (
            <TextInput
              label="Context path"
              size="small"
              value={context}
              onChange={(e) => {
                setContext(e.target.value);
                if (contextError) setContextError(validateRouteContext(e.target.value));
              }}
              error={!!contextError}
              helperText={contextError ?? "The route's path on the gateway, e.g. /my-provider."}
            />
          )}
          {error && <Alert severity="error">{error}</Alert>}
          {dirty && !locked && (
            <Stack direction="row" spacing={1.5} justifyContent="flex-end">
              <Button
                variant="outlined"
                disabled={isUpdating}
                onClick={() => {
                  setExposure(saved);
                  setContext(initialContext);
                  setContextError(null);
                  setError(null);
                }}
              >
                Discard
              </Button>
              <Button variant="contained" disabled={isUpdating} onClick={() => void save()}>
                {isUpdating ? "Saving..." : "Save"}
              </Button>
            </Stack>
          )}
        </Stack>
      </CardContent>
    </Card>
  );
}
