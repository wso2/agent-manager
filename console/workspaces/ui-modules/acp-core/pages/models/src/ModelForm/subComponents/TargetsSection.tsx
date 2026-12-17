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
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  Chip,
  CircularProgress,
  Divider,
  Form,
  Grid,
  IconButton,
  MenuItem,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Plus, ServerCog, Trash } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess, useResourceAccess } from "@agent-management-platform/feature-management";
import { StateNotice, TextInput } from "@agent-management-platform/views";
import type { LLMProviderResponse } from "@agent-management-platform/types";
import { useLLMProvidersModelsOnly } from "@agent-management-platform/api-client";
import { CreateProviderDrawer } from "./CreateProviderDrawer";
import {
  type ModelFormErrors,
  TARGET_NAME_MAX,
  type TargetFormValue,
  templateLabel,
} from "@agent-management-platform/shared-component";

export interface TargetsSectionProps {
  orgId: string;
  targets: TargetFormValue[];
  providers: LLMProviderResponse[];
  providersLoading: boolean;
  errors: ModelFormErrors;
  disabled?: boolean;
  onChange: (index: number, next: TargetFormValue) => void;
  onAdd: () => void;
  onRemove: (index: number) => void;
}

/**
 * The provider picker's last option: create one in a drawer instead of picking. The colon keeps
 * it apart from every provider handle, which are letters, digits, "-" and "_".
 */
const CREATE_PROVIDER = "action:create-provider";

function modelFieldCopy(template: string | undefined) {
  switch (template) {
    case "awsbedrock":
      return {
        label: "Model",
        placeholder: "e.g. us.anthropic.claude-haiku-4-5-20251001-v1:0",
        help: "Bedrock model ID or inference profile ID.",
      };
    case "azure-openai":
      return {
        label: "Deployment name",
        placeholder: "e.g. gpt-4o-mini",
        help: "The Azure OpenAI deployment that serves the model.",
      };
    default:
      return { label: "Model", placeholder: "e.g. gpt-4o-mini", help: undefined };
  }
}

/** The provider models that serve this Model; the first is the default. */
export function TargetsSection({
  orgId,
  targets,
  providers,
  providersLoading,
  errors,
  disabled = false,
  onChange,
  onAdd,
  onRemove,
}: TargetsSectionProps) {
  const { canWrite: canCreateProvider } = useResourceAccess("llm_provider");
  const canReadProviderGateway = useFeatureAccess("llm_provider_gateway_read");
  // The target a provider is being created for; null while the drawer is closed.
  const [createFor, setCreateFor] = useState<number | null>(null);
  const byHandle = new Map(providers.map((p) => [p.id, p]));
  // A provider's exposure is one of its gateway settings, read for all providers at once.
  const { modelsOnly: modelsOnlyProviders } = useLLMProvidersModelsOnly(
    { orgName: orgId },
    { enabled: canReadProviderGateway },
  );
  const isModelsOnly = (p: LLMProviderResponse | undefined) => !!p && modelsOnlyProviders.has(p.id);

  return (
    <Form.Section>
      <Form.Header>Target providers</Form.Header>
      <Typography variant="body2" color="text.secondary">
        The provider models that serve this model.
      </Typography>
      {providersLoading ? (
        <Box
          sx={{ mt: 1, minHeight: 120, display: "flex", alignItems: "center", justifyContent: "center" }}
        >
          <CircularProgress size={28} aria-label="Loading LLM providers" />
        </Box>
      ) : providers.length === 0 ? (
        <StateNotice
          compact
          icon={ServerCog}
          title="No LLM providers yet"
          description="A target names a model on one of your LLM providers. Create a provider first."
          actions={
            canCreateProvider ? (
              <Button
                variant="outlined"
                startIcon={<Plus size={16} />}
                onClick={() => setCreateFor(0)}
                disabled={disabled}
              >
                Create LLM provider
              </Button>
            ) : undefined
          }
        />
      ) : (
        <Stack spacing={2} sx={{ mt: 1 }}>
          {targets.map((target, i) => {
            const provider = byHandle.get(target.provider);
            const copy = modelFieldCopy(provider?.template);
            const modelsOnly = isModelsOnly(provider);
            return (
              <Card key={target.key} variant="outlined">
                <CardContent>
                  <Stack spacing={2}>
                    <Stack
                      direction="row"
                      spacing={1}
                      alignItems="center"
                      flexWrap="wrap"
                      useFlexGap
                    >
                      <Typography variant="subtitle2">{`Target ${i + 1}`}</Typography>
                      {i === 0 && targets.length > 1 && (
                        <Tooltip title="Serves any request the routing policy doesn't place.">
                          <Chip size="small" variant="outlined" color="info" label="Default" />
                        </Tooltip>
                      )}
                      {provider && (
                        <Chip
                          size="small"
                          variant="outlined"
                          label={modelsOnly ? "Direct" : "Through provider's route"}
                        />
                      )}
                      <Box flexGrow={1} />
                      <Tooltip title="Remove target">
                        <span>
                          <IconButton
                            size="small"
                            aria-label={`Remove target ${i + 1}`}
                            onClick={() => onRemove(i)}
                            disabled={disabled || targets.length === 1}
                          >
                            <Trash size={16} />
                          </IconButton>
                        </span>
                      </Tooltip>
                    </Stack>
                    <Grid container spacing={2}>
                      <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                        <TextInput
                          select
                          id={`target-${target.key}-provider`}
                          label="LLM provider"
                          size="small"
                          value={target.provider}
                          slotProps={{
                            select: {
                              SelectDisplayProps: { "aria-label": "LLM provider" },
                              displayEmpty: true,
                              renderValue: (value) =>
                                value ? (
                                  String(value)
                                ) : (
                                  <Typography component="span" color="text.disabled">
                                    Select a provider
                                  </Typography>
                                ),
                            },
                          }}
                          onChange={(e) =>
                            canCreateProvider && e.target.value === CREATE_PROVIDER
                              ? setCreateFor(i)
                              : onChange(i, { ...target, provider: e.target.value })
                          }
                          disabled={disabled || providersLoading}
                          error={Boolean(errors[`targets.${i}.provider`])}
                          helperText={
                            errors[`targets.${i}.provider`] ??
                            (provider
                              ? modelsOnly
                                ? "No API route: deployed with this model."
                                : "Has an API route: must already be deployed on the gateway."
                              : undefined)
                          }
                        >
                          {providers.map((p) => (
                            <MenuItem key={p.id} value={p.id}>
                              {`${p.id} · ${templateLabel(p.template)} · ${
                                isModelsOnly(p) ? "no API route" : "API route"
                              }`}
                            </MenuItem>
                          ))}
                          {target.provider && !provider && (
                            <MenuItem value={target.provider}>{target.provider}</MenuItem>
                          )}
                          {canCreateProvider && <Divider />}
                          {canCreateProvider && (
                            <MenuItem value={CREATE_PROVIDER}>
                              <Stack direction="row" spacing={1} alignItems="center">
                                <Plus size={16} />
                                <span>Create LLM provider</span>
                              </Stack>
                            </MenuItem>
                          )}
                        </TextInput>
                      </Grid>
                      <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                        <TextInput
                          id={`target-${target.key}-name`}
                          label={copy.label}
                          size="small"
                          placeholder={copy.placeholder}
                          value={target.name}
                          maxLength={TARGET_NAME_MAX}
                          hideCharacterCount={target.name.length < TARGET_NAME_MAX - 20}
                          onChange={(e) => onChange(i, { ...target, name: e.target.value })}
                          disabled={disabled}
                          error={Boolean(errors[`targets.${i}.name`])}
                          helperText={
                            errors[`targets.${i}.name`] ??
                            copy.help ??
                            (target.provider
                              ? `The name ${target.provider} knows the model by.`
                              : undefined)
                          }
                        />
                      </Grid>
                    </Grid>
                    {provider && !modelsOnly && (
                      <Alert severity="info">
                        {`Requests go through ${provider.id}'s own route, so its rate limits and guardrails apply too.`}
                      </Alert>
                    )}
                  </Stack>
                </CardContent>
              </Card>
            );
          })}
          {errors.targets && (
            <Typography variant="caption" color="error">
              {errors.targets}
            </Typography>
          )}
          <Box>
            <Button
              variant="outlined"
              startIcon={<Plus size={16} />}
              onClick={onAdd}
              disabled={disabled}
            >
              Add target
            </Button>
          </Box>
        </Stack>
      )}
      <CreateProviderDrawer
        orgId={orgId}
        open={createFor !== null}
        onClose={() => setCreateFor(null)}
        onCreated={(handle) => {
          const index = createFor ?? 0;
          const target = targets[index];
          if (target) onChange(index, { ...target, provider: handle });
        }}
      />
    </Form.Section>
  );
}
