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

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useListGateways } from "@agent-management-platform/api-client";
import {
  type Environment,
  type GatewayResponse,
  INPUT_LIMITS,
  inferredEgressGateway,
} from "@agent-management-platform/types";
import {
  Alert,
  Box,
  Button,
  Form,
  FormControl,
  Grid,
  Typography,
} from "@wso2/oxygen-ui";
import { TextInput } from "@agent-management-platform/views";
import {
  EnvironmentGatewaySelectorView,
  getErrorMessage,
  ResilienceTimeoutFields,
} from "@agent-management-platform/shared-component";

// EndpointDraft is a single endpoint captured in the form: where the proxy's MCP server is
// served and with which timeouts. Its `id` maps to the backend endpoint handle (unique within
// the parent proxy); a fresh draft carries a temporary client id that the save path replaces
// with a handle derived from `name`. The upstream, credential and tools are the MCP server's.
export interface EndpointDraft {
  id: string;
  // Human-readable endpoint name; the backend handle is derived from it when empty.
  name: string;
  // Route-level request/idle timeouts (e.g. "15s", "500ms") for this endpoint.
  resilienceTimeout: string;
  resilienceIdleTimeout: string;
  // Environment UUIDs (not names) this endpoint serves — stable across renames.
  environments: string[];
  // Egress gateway handle (metadata.name) chosen per environment UUID, for environments with 2+
  // egress-capable gateways (a single candidate is inferred server-side, so it's
  // omitted here). Once a binding is deployed, its entry is the deployed gateway
  // and is locked; entries for undeployed bindings are the user's in-form pick.
  gatewayByEnv?: Record<string, string>;
  // Gateways the endpoint is on that the form cannot show (no environment of theirs is
  // known); saved unchanged, since the user cannot have removed them.
  hiddenGateways?: string[];
}

const DURATION_PATTERN = /^\d+(\.\d+)?(ms|s|m|h)$/;

export interface EndpointFormFieldsProps {
  orgId: string;
  // Environments not yet claimed by another endpoint. One environment can be used once.
  // In edit mode this must also include the edited endpoint's own environments.
  availableEnvironments: Environment[];
  onAdd: (endpoint: Omit<EndpointDraft, "id">) => void;
  onCancel: () => void;
  // When provided, the form edits an existing endpoint: fields are pre-filled.
  initialDraft?: EndpointDraft;
  // Reports whether the form holds edits not yet applied with Add/Update.
  onDirtyChange?: (dirty: boolean) => void;
}

export function EndpointFormFields({
  orgId,
  availableEnvironments,
  onAdd,
  onCancel,
  initialDraft,
  onDirtyChange,
}: EndpointFormFieldsProps) {
  const isEditing = Boolean(initialDraft);

  const [name, setName] = useState(initialDraft?.name ?? "");
  // Gateway handles currently selected — the single source of truth handed to/from
  // EnvironmentGatewaySelectorView. Environment assignment and the per-environment
  // gateway map (below) are both derived from this.
  const [gatewayIds, setGatewayIds] = useState<string[]>([]);
  // Gateway selection the form started from: empty for a new endpoint, and set
  // once the seed effect below resolves an edited endpoint's gateways.
  const [initialGatewayIds, setInitialGatewayIds] = useState<string[] | null>(
    initialDraft ? null : [],
  );
  // Gateway handles the endpoint is already deployed to — read once from initialDraft
  // (GET only echoes gatewayId for a binding that's actually deployed), so this
  // never changes for the life of the form and locks those rows.
  const lockedGatewayIds = useMemo(
    () => Object.values(initialDraft?.gatewayByEnv ?? {}),
    [initialDraft],
  );
  const [resilienceTimeout, setResilienceTimeout] = useState(
    initialDraft?.resilienceTimeout ?? "",
  );
  const [resilienceIdleTimeout, setResilienceIdleTimeout] = useState(
    initialDraft?.resilienceIdleTimeout ?? "",
  );
  const [resilienceTimeoutError, setResilienceTimeoutError] = useState<string | null>(
    null,
  );
  const [resilienceIdleTimeoutError, setResilienceIdleTimeoutError] = useState<
    string | null
  >(null);

  const {
    data: gatewaysData,
    isLoading: isLoadingGateways,
    error: gatewaysFetchError,
  } = useListGateways({ orgName: orgId });
  const gateways = useMemo(
    () => gatewaysData?.gateways ?? [],
    [gatewaysData],
  );

  const gatewayByHandle = useMemo(
    () => new Map(gateways.map((gw) => [gw.name, gw])),
    [gateways],
  );
  const envIdOfGateway = useCallback(
    (handle: string) => gatewayByHandle.get(handle)?.environments?.[0]?.id,
    [gatewayByHandle],
  );

  // Egress-capable gateways (EGRESS or BOTH), grouped by the environment UUIDs
  // they're attached to.
  const egressGatewaysByEnv = useMemo(() => {
    const map: Record<string, GatewayResponse[]> = {};
    gateways.forEach((gateway) => {
      if (gateway.gatewayType !== "EGRESS" && gateway.gatewayType !== "BOTH") {
        return;
      }
      (gateway.environments ?? []).forEach((env) => {
        if (!env.id) return;
        (map[env.id] ??= []).push(gateway);
      });
    });
    return map;
  }, [gateways]);

  // initialDraft.gatewayByEnv reflects what was actually persisted. An environment
  // saved without an explicit gateway is on the one the server inferred — filling it
  // in here keeps the load-time change comparison (below) honest about real edits.
  const normalizedInitialGatewayByEnv = useMemo(() => {
    if (!initialDraft) return {};
    const base: Record<string, string> = { ...(initialDraft.gatewayByEnv ?? {}) };
    initialDraft.environments.forEach((envId) => {
      if (base[envId]) return;
      const inferred = inferredEgressGateway(egressGatewaysByEnv[envId] ?? []);
      if (inferred) base[envId] = inferred.name;
    });
    return base;
  }, [initialDraft, egressGatewaysByEnv]);

  // Seed the selector's value once gateways have loaded (needed to resolve the
  // normalization above). Guarded to run once so a later gateway refetch never
  // clobbers the user's in-progress picks.
  const seededRef = useRef(false);
  useEffect(() => {
    if (seededRef.current || !initialDraft || !gatewaysData) return;
    seededRef.current = true;
    setGatewayIds(Object.values(normalizedInitialGatewayByEnv));
    setInitialGatewayIds(Object.values(normalizedInitialGatewayByEnv));
  }, [gatewaysData, initialDraft, normalizedInitialGatewayByEnv]);

  const isDirty =
    name !== (initialDraft?.name ?? "") ||
    resilienceTimeout !== (initialDraft?.resilienceTimeout ?? "") ||
    resilienceIdleTimeout !== (initialDraft?.resilienceIdleTimeout ?? "") ||
    (initialGatewayIds !== null &&
      [...gatewayIds].sort().join() !== [...initialGatewayIds].sort().join());
  useEffect(() => {
    onDirtyChange?.(isDirty);
  }, [isDirty, onDirtyChange]);
  // Unmounting (Add/Update/Cancel) ends the in-progress edit.
  useEffect(() => () => onDirtyChange?.(false), [onDirtyChange]);

  const selectedEnvIds = useMemo(
    () =>
      Array.from(
        new Set(
          gatewayIds
            .map(envIdOfGateway)
            .filter((id): id is string => Boolean(id)),
        ),
      ),
    [gatewayIds, envIdOfGateway],
  );

  // Per-environment gateway actually sent on save, derived straight from the
  // selector's value — it always resolves and emits the real gateway, including
  // the unambiguous single-candidate case (the server accepts it explicitly too).
  const effectiveGatewayByEnv = useMemo(() => {
    const map: Record<string, string> = {};
    gatewayIds.forEach((handle) => {
      const envId = envIdOfGateway(handle);
      if (envId) map[envId] = handle;
    });
    return map;
  }, [gatewayIds, envIdOfGateway]);

  // An edited endpoint may be on gateways the form cannot show (hiddenGateways); they are saved
  // unchanged, so they count as its placement and its other fields stay editable.
  const hasPlacement =
    selectedEnvIds.length > 0 || (initialDraft?.hiddenGateways?.length ?? 0) > 0;
  // In edit mode, Save stays disabled until the user actually changes something; a
  // brand-new endpoint (no initialDraft) is always a change.
  const hasChanges =
    !initialDraft ||
    name.trim() !== initialDraft.name ||
    resilienceTimeout.trim() !== (initialDraft.resilienceTimeout ?? "") ||
    resilienceIdleTimeout.trim() !== (initialDraft.resilienceIdleTimeout ?? "") ||
    !sameIdSet(selectedEnvIds, initialDraft.environments) ||
    !sameGatewayMap(effectiveGatewayByEnv, normalizedInitialGatewayByEnv);

  // False while any checked ambiguous environment lacks a resolved gateway —
  // reported by EnvironmentGatewaySelectorView itself.
  const [isGatewaySelectionValid, setIsGatewaySelectionValid] = useState(true);
  // True once the selector auto-resolved a single unambiguous environment —
  // nothing to configure, so the whole section (including its title) hides.
  const [isSingleGatewayChoice, setIsSingleGatewayChoice] = useState(false);

  const canSave =
    hasPlacement &&
    hasChanges &&
    isGatewaySelectionValid &&
    !resilienceTimeoutError &&
    !resilienceIdleTimeoutError;

  const handleAdd = useCallback(() => {
    if (!hasPlacement) return;
    onAdd({
      name: name.trim(),
      resilienceTimeout: resilienceTimeout.trim(),
      resilienceIdleTimeout: resilienceIdleTimeout.trim(),
      environments: selectedEnvIds,
      gatewayByEnv: effectiveGatewayByEnv,
      hiddenGateways: initialDraft?.hiddenGateways,
    });
  }, [
    effectiveGatewayByEnv,
    resilienceTimeout,
    resilienceIdleTimeout,
    hasPlacement,
    initialDraft,
    name,
    onAdd,
    selectedEnvIds,
  ]);

  return (
    <Form.Stack spacing={2.5}>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 12, xl: 8 }}>
          <TextInput
            label="Endpoint Name (optional)"
            maxLength={INPUT_LIMITS.NAME}
            hideCharacterCount={(name?.length ?? 0) < INPUT_LIMITS.NAME}
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder="Primary"
            helperText="A handle is derived from the name when left blank."
          />
        </Grid>
      </Grid>

      <ResilienceTimeoutFields
        requestTimeout={resilienceTimeout}
        onRequestTimeoutChange={(value) => {
          setResilienceTimeout(value);
          setResilienceTimeoutError(
            value.trim() && !DURATION_PATTERN.test(value.trim())
              ? "Enter a duration like 5s, 500ms, or 1m"
              : null,
          );
        }}
        requestTimeoutError={resilienceTimeoutError}
        idleTimeout={resilienceIdleTimeout}
        onIdleTimeoutChange={(value) => {
          setResilienceIdleTimeout(value);
          setResilienceIdleTimeoutError(
            value.trim() && !DURATION_PATTERN.test(value.trim())
              ? "Enter a duration like 5s, 500ms, or 1m"
              : null,
          );
        }}
        idleTimeoutError={resilienceIdleTimeoutError}
      />

      {isSingleGatewayChoice ? (
        <EnvironmentGatewaySelectorView
          environments={availableEnvironments}
          gateways={gateways}
          value={gatewayIds}
          onChange={setGatewayIds}
          lockedGatewayIds={lockedGatewayIds}
          onValidityChange={setIsGatewaySelectionValid}
          onSingleChoiceChange={setIsSingleGatewayChoice}
        />
      ) : (
        <FormControl fullWidth>
          <Form.Subheader>Deployment Configuration</Form.Subheader>
          {!isLoadingGateways && gatewaysFetchError ? (
            <Alert severity="error" sx={{ mt: 0.5 }}>
              {getErrorMessage(gatewaysFetchError)}
            </Alert>
          ) : availableEnvironments.length > 0 ? (
            <>
              <Box sx={{ mt: 0.5 }}>
                <EnvironmentGatewaySelectorView
                  environments={availableEnvironments}
                  gateways={gateways}
                  value={gatewayIds}
                  onChange={setGatewayIds}
                  lockedGatewayIds={lockedGatewayIds}
                  onValidityChange={setIsGatewaySelectionValid}
                  onSingleChoiceChange={setIsSingleGatewayChoice}
                />
              </Box>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ mt: 0.5 }}
              >
                An environment can be assigned to only one endpoint.
              </Typography>
            </>
          ) : (
            <Typography
              variant="body2"
              color="text.secondary"
              sx={{ mt: 0.5 }}
            >
              All environments are already assigned
            </Typography>
          )}
        </FormControl>
      )}

      <Box display="flex" justifyContent="flex-end" gap={1}>
        <Button variant="outlined" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="contained" onClick={handleAdd} disabled={!canSave}>
          {isEditing ? "Update endpoint" : "Add endpoint"}
        </Button>
      </Box>
    </Form.Stack>
  );
}

// Order-insensitive equality for the selected environment IDs.
function sameIdSet(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const setB = new Set(b);
  return a.every((id) => setB.has(id));
}

// Whether the per-environment gateway selection matches the stored one.
function sameGatewayMap(
  a: Record<string, string>,
  b: Record<string, string>,
): boolean {
  const aKeys = Object.keys(a);
  const bKeys = Object.keys(b);
  if (aKeys.length !== bKeys.length) return false;
  return aKeys.every((key) => a[key] === b[key]);
}
