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
import { useParams } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Collapse,
  FormControlLabel,
  Grid,
  IconButton,
  MenuItem,
  Stack,
  Switch,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Info, Plus, Trash2 } from "@wso2/oxygen-ui-icons-react";
import {
  StateNotice,
  TextInput,
  useIsUIModuleInstalled,
} from "@agent-management-platform/views";
import { useListIdentityProviders } from "@agent-management-platform/api-client";
import { isAgentIdentityIssuer } from "@agent-management-platform/shared-component";
import {
  AGENT_IDENTITY_LIMITS,
  type AgentExternalIdentity,
} from "@agent-management-platform/types";
import { FillFromTokenDrawer } from "./FillFromTokenDrawer";
import { validIdentityClaims } from "./identityToken";

export interface AgentIdentitySectionProps {
  value?: AgentExternalIdentity;
  onChange: (value: AgentExternalIdentity | undefined) => void;
  error?: string;
  disabled?: boolean;
  /** An identity, once set, cannot be removed from an agent. */
  locked?: boolean;
  onValidityChange?: (valid: boolean) => void;
}

export function AgentIdentitySection({
  value,
  onChange,
  error,
  disabled = false,
  locked = false,
  onValidityChange,
}: AgentIdentitySectionProps) {
  const { orgId } = useParams();
  const installed = useIsUIModuleInstalled("ai-gateway");
  const {
    data,
    isLoading,
    isFetching,
    error: providerError,
    refetch,
  } = useListIdentityProviders({ orgName: orgId }, { enabled: !!value });
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [claimsTouched, setClaimsTouched] = useState(false);
  // The org's identity providers whose issuer an agent identity can use, one per issuer.
  const providers = (data?.list ?? []).filter(
    (provider, index, all) =>
      !!provider.issuer &&
      isAgentIdentityIssuer(provider.issuer) &&
      all.findIndex((other) => other.issuer === provider.issuer) === index,
  );
  const loading = installed === undefined || isLoading || isFetching;
  const trusted =
    !!value?.issuer &&
    providers.some((provider) => provider.issuer === value.issuer);
  const available = installed === true && !loading && !providerError;
  const valid =
    !value ||
    (available &&
      trusted &&
      value.source === "trusted_idp" &&
      isAgentIdentityIssuer(value.issuer) &&
      validIdentityClaims(value.claims));
  useEffect(() => {
    onValidityChange?.(valid);
  }, [valid, onValidityChange]);
  const update = (patch: Partial<AgentExternalIdentity>) => {
    if (value) onChange({ ...value, ...patch });
  };
  const retry = (
    <Button
      variant="outlined"
      disabled={disabled || loading}
      onClick={() => {
        void refetch();
      }}
    >
      Retry
    </Button>
  );
  return (
    <Stack spacing={2}>
      <FormControlLabel
        label="Agent identity (optional)"
        control={
          <Switch
            checked={!!value}
            disabled={disabled || locked}
            onChange={(_, checked) => {
              setDrawerOpen(false);
              setClaimsTouched(false);
              onChange(
                checked
                  ? {
                      source: "trusted_idp",
                      issuer: "",
                      claims: [{ claim: "sub", value: "" }],
                    }
                  : undefined,
              );
            }}
          />
        }
      />
      <Collapse in={!!value} unmountOnExit>
        {value && (
          <Stack spacing={2} sx={{ pt: 1 }}>
            <Stack spacing={2}>
              <Grid container>
                <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  select
                  label="Identity mode"
                  id="agent-identity-mode"
                  slotProps={{
                    select: {
                      SelectDisplayProps: {
                        "aria-label": "Identity mode",
                        "aria-labelledby": undefined,
                      },
                    },
                  }}
                  value={value.source}
                  disabled={disabled}
                  onChange={() => update({ source: "trusted_idp" })}
                >
                  <MenuItem value="trusted_idp">
                    Trusted identity provider
                  </MenuItem>
                  <MenuItem value="acp_managed" disabled>
                    ACP managed (coming soon with AgentID module)
                  </MenuItem>
                  <MenuItem value="identity_only" disabled>
                    Identity only (coming soon with AgentID module)
                  </MenuItem>
                </TextInput>
                {value.source !== "trusted_idp" && (
                  <Alert severity="warning">
                    This identity mode needs the AgentID module. Choose a
                    trusted identity provider to continue.
                  </Alert>
                )}
                </Grid>
              </Grid>
              {value.source === "trusted_idp" && <Grid container><Grid size={{ xs: 12, md: 6, xl: 4 }}>
                {installed === false ? (
                  <StateNotice
                    compact
                    icon={Info}
                    title="Identity providers unavailable"
                    description="AI Gateway is needed to select a trusted identity provider."
                  />
                ) : loading ? (
                  <Stack alignItems="center" sx={{ py: 2 }}>
                    <CircularProgress
                      size={24}
                      aria-label="Loading identity providers"
                    />
                  </Stack>
                ) : providerError ? (
                  <StateNotice
                    compact
                    icon={Info}
                    tone="error"
                    title="Could not load identity providers"
                    description="Retry to check which providers are trusted."
                    actions={retry}
                  />
                ) : providers.length === 0 ? (
                  <StateNotice
                    compact
                    icon={Info}
                    title="No trusted identity providers"
                    description="Ask your gateway administrator to register an identity provider, then retry."
                    actions={retry}
                  />
                ) : (
                  <TextInput
                    select
                    label="Identity provider"
                    id="agent-identity-provider"
                    slotProps={{
                      select: {
                        SelectDisplayProps: {
                          "aria-label": "Identity provider",
                          "aria-labelledby": undefined,
                        },
                      },
                    }}
                    value={trusted ? value.issuer : ""}
                    disabled={disabled}
                    onChange={(event) => {
                      setDrawerOpen(false);
                      update({ issuer: event.target.value });
                    }}
                  >
                    <MenuItem value="" disabled>
                      Select an identity provider
                    </MenuItem>
                    {providers.map((provider) => (
                      <MenuItem key={provider.issuer} value={provider.issuer}>
                        {provider.displayName}
                      </MenuItem>
                    ))}
                  </TextInput>
                )}
              </Grid></Grid>}
            </Stack>
            {value.source === "trusted_idp" && value.issuer && (
              <Typography variant="body2" sx={{ overflowWrap: "anywhere" }}>
                Issuer: {value.issuer}
              </Typography>
            )}
            {value.source === "trusted_idp" && available && providers.length > 0 && value.issuer && !trusted && (
              <StateNotice
                compact
                icon={Info}
                tone="warning"
                title="Selected provider is no longer available"
                description="Choose a currently trusted provider or retry. The saved issuer has not been changed."
                actions={retry}
              />
            )}
            <Stack
              role="group"
              aria-label="Identifying claims"
              direction="row"
              alignItems="center"
              justifyContent="space-between"
              spacing={1}
            >
              <Typography variant="subtitle2">Identifying claims</Typography>
              <Stack direction="row" alignItems="center" spacing={0.5}>
                <Button
                  size="small"
                  variant="outlined"
                  disabled={
                    disabled ||
                    !available ||
                    !trusted ||
                    value.source !== "trusted_idp"
                  }
                  onClick={() => setDrawerOpen(true)}
                >
                  Fill from token
                </Button>
                <Tooltip title="Add claim">
                  <span>
                    <IconButton
                      size="small"
                      color="primary"
                      sx={{ border: 1, borderColor: "divider" }}
                      aria-label="Add claim"
                      disabled={
                        disabled ||
                        value.claims.length >= AGENT_IDENTITY_LIMITS.claims
                      }
                      onClick={() =>
                        update({
                          claims: [...value.claims, { claim: "", value: "" }],
                        })
                      }
                    >
                      <Plus size={18} />
                    </IconButton>
                  </span>
                </Tooltip>
              </Stack>
            </Stack>
            {!trusted && <Typography variant="body2" color="text.secondary">Select a trusted identity provider before setting identifying claims.</Typography>}
            <Stack spacing={1}>
              {value.claims.map((row, index) => (
                <Grid key={index} container spacing={1} alignItems="flex-end">
                  {(["claim", "value"] as const).map((field) => (
                    <Grid
                      key={field}
                      size={
                        field === "claim"
                          ? { xs: 12, md: 4 }
                          : { xs: 10, md: 7 }
                      }
                    >
                    <TextInput
                      label={`${field === "claim" ? "Claim" : "Value"} ${index + 1}`}
                      size="small"
                      sx={{ minWidth: 0, width: "100%" }}
                      value={row[field]}
                      placeholder={
                        field === "claim"
                          ? "e.g. sub"
                          : "e.g. agent-service-account"
                      }
                      maxLength={
                        field === "claim"
                          ? AGENT_IDENTITY_LIMITS.claimName
                          : undefined
                      }
                      hideCharacterCount
                      disabled={disabled}
                      onBlur={() => setClaimsTouched(true)}
                      onChange={(event) => {
                        if (
                          field === "value" &&
                          [...event.target.value.trim()].length >
                            AGENT_IDENTITY_LIMITS.value
                        )
                          return;
                        update({
                          claims: value.claims.map((item, i) =>
                            i === index
                              ? { ...item, [field]: event.target.value }
                              : item,
                          ),
                        });
                      }}
                    />
                    </Grid>
                  ))}
                  <Grid size={{ xs: 2, md: 1 }}>
                  {/* Same height as a small input (40px), so the icon centres on the input. */}
                  <Box
                    sx={{
                      height: 40,
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "flex-end",
                    }}
                  >
                    <Tooltip title={`Remove claim ${index + 1}`}>
                      <span>
                        <IconButton
                          size="small"
                          disabled={disabled}
                          aria-label={`Remove claim ${index + 1}`}
                          onClick={() => {
                            setClaimsTouched(true);
                            update({
                              claims: value.claims.filter(
                                (_, i) => i !== index,
                              ),
                            });
                          }}
                        >
                          <Trash2 size={16} />
                        </IconButton>
                      </span>
                    </Tooltip>
                  </Box>
                  </Grid>
                </Grid>
              ))}
            </Stack>
            {claimsTouched && !validIdentityClaims(value.claims) && (
              <Typography role="alert" color="error" variant="body2">
                Use 1–{AGENT_IDENTITY_LIMITS.claims} unique identifying claims
                with nonempty values. Access and time claims are not
                identifiers.
              </Typography>
            )}
            {error && <Alert severity="error">{error}</Alert>}
            <FillFromTokenDrawer
              open={drawerOpen && !disabled && available && trusted}
              issuer={value.issuer}
              onClose={() => setDrawerOpen(false)}
              onApply={(claims) => update({ claims })}
            />
          </Stack>
        )}
      </Collapse>
    </Stack>
  );
}
