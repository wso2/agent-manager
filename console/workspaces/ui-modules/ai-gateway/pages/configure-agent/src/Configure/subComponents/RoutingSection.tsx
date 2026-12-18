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
import {
  Alert,
  Autocomplete,
  Box,
  Button,
  FormControl,
  FormLabel,
  Form,
  Grid,
  IconButton,
  MenuItem,
  Select,
  Stack,
  Switch,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Plus, Trash } from "@wso2/oxygen-ui-icons-react";
import type {
  CatalogLLMProviderEntry,
  LLMRoutingConfig,
  LLMRoutingStrategy,
  LLMRoutingTarget,
} from "@agent-management-platform/types";
import { useGetLLMProvider } from "@agent-management-platform/api-client";
import { TextInput } from "@agent-management-platform/views";
import {
  canBeRoutingPrimary,
  canBeRoutingTarget,
  DEFAULT_SUSPEND_DURATION,
  MAX_ROUTING_TARGETS,
  routingProblem,
  routingShares,
} from "../../utils/routing";

export interface RoutingSectionProps {
  orgId?: string;
  /** The provider the agent calls: the routing's primary. */
  primary: CatalogLLMProviderEntry;
  /** Providers a target may name: deployed wherever the primary is. Includes the primary. */
  candidates: CatalogLLMProviderEntry[];
  /** Display names of templates, by template handle. */
  templateNames?: (template?: string) => string | undefined;
  /** Null when routing is off. */
  value: LLMRoutingConfig | null;
  onChange: (value: LLMRoutingConfig | null) => void;
  disabled?: boolean;
}

/**
 * Multi-provider routing for an agent's LLM configuration: the gateway spreads the agent's chat
 * completions across the targets in round robin or by weight, and skips a target that fails for a
 * while. Off by default; turning it on starts with one target on the primary provider.
 */
export function RoutingSection({
  orgId,
  primary,
  candidates,
  templateNames,
  value,
  onChange,
  disabled,
}: RoutingSectionProps) {
  const primaryOk = canBeRoutingPrimary(primary.template);
  const targetProviders = useMemo(
    () => candidates.filter((p) => canBeRoutingTarget(p.template)),
    [candidates],
  );
  const shares = value ? routingShares(value) : [];
  const problem = value ? routingProblem(value) : undefined;

  const setTargets = (targets: LLMRoutingTarget[]) => value && onChange({ ...value, targets });
  const updateTarget = (index: number, patch: Partial<LLMRoutingTarget>) =>
    value && setTargets(value.targets.map((t, i) => (i === index ? { ...t, ...patch } : t)));

  return (
    <Form.Section>
      <Stack direction="row" alignItems="center" justifyContent="space-between">
        <Form.Subheader>Multi-provider routing</Form.Subheader>
        <Switch
          size="small"
          checked={value !== null}
          // A primary that cannot lead a routing can still turn an existing one off.
          disabled={disabled || (!primaryOk && value === null)}
          slotProps={{ input: { "aria-label": "Route requests across multiple providers" } }}
          onChange={(_, on) =>
            onChange(
              on
                ? {
                    strategy: "roundRobin",
                    suspendDuration: DEFAULT_SUSPEND_DURATION,
                    targets: [{ providerName: primary.handle, model: "", weight: 1 }],
                  }
                : null,
            )
          }
        />
      </Stack>
      <Typography variant="body2" color="text.secondary" sx={{ mb: value ? 2 : 0 }}>
        Spread this agent&apos;s chat completions across models of several providers. 
      </Typography>

      {!primaryOk && (
        <Alert severity="info" sx={{ mt: 1 }}>
          The agent calls the primary provider with the OpenAI API, so routing needs an
          OpenAI-compatible primary provider.
          {canBeRoutingTarget(primary.template)
            ? " Choose one, and add this provider as a target."
            : " Routing does not support this provider."}
        </Alert>
      )}

      {value && (
        <Stack spacing={2}>
          <ToggleButtonGroup
            exclusive
            size="small"
            value={value.strategy}
            disabled={disabled}
            onChange={(_, strategy: LLMRoutingStrategy | null) =>
              strategy && onChange({ ...value, strategy })
            }
            aria-label="Routing strategy"
          >
            <ToggleButton value="roundRobin">Round robin</ToggleButton>
            <ToggleButton value="weighted">Weighted</ToggleButton>
          </ToggleButtonGroup>

          <Stack spacing={2}>
            {value.targets.map((target, index) => (
              <RoutingTargetRow
                // Rows have no id of their own; order is the routing's order.
                key={index}
                orgId={orgId}
                index={index}
                target={target}
                share={shares[index]}
                weighted={value.strategy === "weighted"}
                providers={targetProviders}
                templateNames={templateNames}
                disabled={disabled}
                canRemove={value.targets.length > 1}
                onChange={(patch) => updateTarget(index, patch)}
                onRemove={() => setTargets(value.targets.filter((_, i) => i !== index))}
              />
            ))}
          </Stack>

          <Box>
            <Button
              variant="outlined"
              size="small"
              startIcon={<Plus size={16} />}
              disabled={disabled || value.targets.length >= MAX_ROUTING_TARGETS}
              onClick={() =>
                setTargets([...value.targets, { providerName: primary.handle, model: "", weight: 1 }])
              }
            >
              Add target
            </Button>
          </Box>

          <TextInput
            label="Skip a failed model for (seconds)"
            type="number"
            size="small"
            sx={{ maxWidth: 280 }}
            disabled={disabled}
            value={value.suspendDuration ?? ""}
            helperText="0 never skips a failed model."
            slotProps={{ htmlInput: { min: 0, max: 86400 } }}
            onChange={(e) =>
              onChange({
                ...value,
                suspendDuration: e.target.value === "" ? undefined : Number(e.target.value),
              })
            }
          />

          {problem && <Alert severity="warning">{problem}</Alert>}
        </Stack>
      )}
    </Form.Section>
  );
}

interface RoutingTargetRowProps {
  orgId?: string;
  index: number;
  target: LLMRoutingTarget;
  share?: number;
  weighted: boolean;
  providers: CatalogLLMProviderEntry[];
  templateNames?: (template?: string) => string | undefined;
  disabled?: boolean;
  canRemove: boolean;
  onChange: (patch: Partial<LLMRoutingTarget>) => void;
  onRemove: () => void;
}

/** One target: a provider, one of its models (or any model typed in), and its weight. */
function RoutingTargetRow({
  orgId,
  index,
  target,
  share,
  weighted,
  providers,
  templateNames,
  disabled,
  canRemove,
  onChange,
  onRemove,
}: RoutingTargetRowProps) {
  const provider = providers.find((p) => p.handle === target.providerName);
  const { data: details } = useGetLLMProvider({ orgName: orgId, providerId: provider?.handle });
  const modelOptions = useMemo(
    () =>
      Array.from(
        new Set(
          (details?.modelProviders ?? []).flatMap((mp) => (mp.models ?? []).map((m) => m.id)),
        ),
      ),
    [details],
  );
  const label = `Target ${index + 1}`;
  const id = `routing-target-${index}`;

  const actions = (
    <Stack
      direction="row"
      alignItems="center"
      justifyContent="flex-end"
      spacing={1}
      sx={{ height: 40 }}
    >
      <Typography variant="body2" color="text.secondary" sx={{ minWidth: 40, textAlign: "right" }}>
        {share !== undefined ? `${share}%` : ""}
      </Typography>
      <Tooltip title="Remove target" placement="top">
        <span>
          <IconButton
            size="small"
            aria-label={`Remove ${label.toLowerCase()}`}
            disabled={disabled || !canRemove}
            onClick={onRemove}
          >
            <Trash size={16} />
          </IconButton>
        </span>
      </Tooltip>
    </Stack>
  );

  // Two fields a row: a weight goes on a row of its own, with the target's share.
  return (
    <Grid container spacing={1} alignItems="flex-end">
      <Grid size={{ xs: 12, md: weighted ? 6 : 5 }}>
        <FormControl size="small" fullWidth>
          <FormLabel htmlFor={`${id}-provider`}>Provider</FormLabel>
          <Select
            value={target.providerName}
            disabled={disabled}
            inputProps={{ id: `${id}-provider`, "aria-label": `${label} provider` }}
            onChange={(e) => onChange({ providerName: e.target.value as string, model: "" })}
          >
            {providers.map((p) => (
              <MenuItem key={p.uuid} value={p.handle}>
                {p.name}
                {templateNames?.(p.template) ? ` (${templateNames(p.template)})` : ""}
              </MenuItem>
            ))}
          </Select>
        </FormControl>
      </Grid>
      <Grid size={{ xs: 12, md: weighted ? 6 : 5 }}>
        <FormControl size="small" fullWidth>
          <FormLabel htmlFor={`${id}-model`}>Model</FormLabel>
          <Autocomplete
            freeSolo
            size="small"
            id={`${id}-model`}
            options={modelOptions}
            disabled={disabled}
            inputValue={target.model}
            onInputChange={(_, model) => onChange({ model })}
            renderInput={(params) => (
              <TextField
                {...params}
                placeholder="e.g. gpt-4o-mini"
                aria-label={`${label} model`}
              />
            )}
          />
        </FormControl>
      </Grid>
      {weighted && (
        <Grid size={{ xs: 6, md: 3 }}>
          <FormControl size="small" fullWidth>
            <FormLabel htmlFor={`${id}-weight`}>Weight</FormLabel>
            <TextField
              type="number"
              size="small"
              placeholder="e.g. 1"
              disabled={disabled}
              value={target.weight ?? 1}
              slotProps={{
                htmlInput: { id: `${id}-weight`, min: 1, max: 1000, "aria-label": `${label} weight` },
              }}
              onChange={(e) =>
                onChange({ weight: e.target.value === "" ? undefined : Number(e.target.value) })
              }
            />
          </FormControl>
        </Grid>
      )}
      <Grid size={weighted ? { xs: 6, md: 9 } : { xs: 12, md: 2 }}>{actions}</Grid>
    </Grid>
  );
}
