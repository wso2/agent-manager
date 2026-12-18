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
import { Link, generatePath, useLocation, useParams } from "react-router-dom";
import { Alert, Button, CircularProgress, Grid, Stack, Typography } from "@wso2/oxygen-ui";
import { Info } from "@wso2/oxygen-ui-icons-react";
import { StateNotice, TextInput, returnToState } from "@agent-management-platform/views";
import { useIdentityProviderFeatures } from "@agent-management-platform/feature-management";
import { useListIdentityProviders } from "@agent-management-platform/api-client";
import { isAgentIdentityIssuer } from "@agent-management-platform/shared-component";
import {
  AGENT_IDENTITY_LIMITS,
  absoluteRouteMap,
  type AgentExternalIdentity,
} from "@agent-management-platform/types";
import { validIdentityClaims } from "./identityToken";

export interface AgentIdentitySectionProps {
  value: AgentExternalIdentity;
  onChange: (value: AgentExternalIdentity) => void;
  error?: string;
  disabled?: boolean;
  onValidityChange?: (valid: boolean) => void;
}

/**
 * Sets an agent's identity up: the identity provider the organization configured for AgentID, and
 * the value each of its claims has in this agent's tokens. The issuer and the claim names are the
 * identity provider's, so only the values are asked for.
 */
export function AgentIdentitySection({
  value,
  onChange,
  error,
  disabled = false,
  onValidityChange,
}: AgentIdentitySectionProps) {
  const { orgId } = useParams();
  const location = useLocation();
  const { canCreate } = useIdentityProviderFeatures();
  const {
    data,
    isLoading,
    isFetching,
    error: providerError,
    refetch,
  } = useListIdentityProviders({ orgName: orgId });
  const [claimsTouched, setClaimsTouched] = useState(false);
  // One identity provider is configured for AgentID. Several can only be left from before that
  // rule: the one the agent already has, else the first.
  const providers = (data?.list ?? []).filter(
    (candidate) =>
      !!candidate.issuer &&
      !!candidate.agentId?.enabled &&
      isAgentIdentityIssuer(candidate.issuer),
  );
  // An existing identity must not silently switch issuer when its provider is disabled.
  const provider = providers.find((candidate) => candidate.issuer === value.issuer) ??
    (value.issuer ? undefined : providers[0]);
  const loading = isLoading || isFetching;
  const claimNames = provider?.agentId?.claims ?? [];
  const current =
    !!provider &&
    value.issuer === provider.issuer &&
    value.claims.length === claimNames.length &&
    claimNames.every((name, index) => value.claims[index]?.claim === name);
  const available = !loading && !providerError;
  const valid =
    available && current && value.source === "trusted_idp" && validIdentityClaims(value.claims);
  useEffect(() => {
    onValidityChange?.(valid);
  }, [valid, onValidityChange]);
  // The identity is the identity provider's issuer and claims. The values already typed are kept
  // for the claims it shares only while the issuer is the one they were typed for: another
  // issuer's values are not the agent's there, and are asked for again.
  useEffect(() => {
    if (!available || !provider?.issuer || current) return;
    onChange({
      ...value,
      issuer: provider.issuer,
      claims: claimNames.map((claim) => ({
        claim,
        value:
          value.issuer === provider.issuer
            ? (value.claims.find((row) => row.claim === claim)?.value ?? "")
            : "",
      })),
    });
  });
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
  // Only the first load replaces the section: a refresh keeps it (and a token typed in its drawer).
  if (isLoading)
    return (
      <Stack alignItems="center" sx={{ py: 2 }}>
        <CircularProgress size={24} aria-label="Loading identity providers" />
      </Stack>
    );
  if (providerError)
    return (
      <StateNotice
        compact
        icon={Info}
        tone="error"
        title="Could not load identity providers"
        description="Retry to check which identity provider is configured for AgentID."
        actions={retry}
      />
    );
  if (!provider && value.issuer)
    return (
      <Stack spacing={2}>
        <Alert severity="warning">
          This agent&apos;s identity provider is no longer enabled for Agent ID.
          Its stored identity is shown below; choose another provider before
          saving.
        </Alert>
        <Typography sx={{ overflowWrap: "anywhere" }}>Issuer: {value.issuer}</Typography>
        {value.claims.map((row) => (
          <Typography key={row.claim} sx={{ overflowWrap: "anywhere" }}>
            {row.claim}: {row.value}
          </Typography>
        ))}
        {!!providers.length && (
          <Button variant="outlined" disabled={disabled} onClick={() => onChange({
            ...value,
            issuer: providers[0].issuer!,
            claims: (providers[0].agentId?.claims ?? []).map((claim) => ({ claim, value: "" })),
          })}>
            Use enabled provider
          </Button>
        )}
      </Stack>
    );
  if (!provider)
    return (
      <StateNotice
        compact
        icon={Info}
        title="No identity provider is configured for AgentID"
        description={
          canCreate
            ? "Add an identity provider and tick “Use this identity provider for agent identity”, then come back."
            : "Ask an administrator to configure one in the identity provider's settings."
        }
        actions={
          canCreate ? (
            <Button
              component={Link}
              variant="contained"
              to={generatePath(absoluteRouteMap.children.org.children.idps.children.add.path, {
                orgId: orgId ?? "",
              })}
              state={returnToState(location)}
            >
              Add identity provider
            </Button>
          ) : undefined
        }
      />
    );
  return (
    <Stack spacing={2}>
      <Stack spacing={0.5}>
        <Typography variant="subtitle2">Identity provider</Typography>
        <Typography variant="body2">{provider.displayName}</Typography>
        <Typography variant="body2" sx={{ overflowWrap: "anywhere", fontFamily: "monospace" }}>
          Issuer: {provider.issuer}
        </Typography>
      </Stack>
      <Typography variant="subtitle2">Identifying claims</Typography>
      <Typography variant="body2" color="text.secondary">
        This identity provider identifies an agent by these claims. Enter the value each one has in
        the agent&apos;s tokens. No other agent can have the same values.
      </Typography>
      <Grid container spacing={1}>
        {current &&
          value.claims.map((row) => (
            <Grid key={row.claim} size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label={row.claim}
                size="small"
                sx={{ minWidth: 0, width: "100%" }}
                value={row.value}
                placeholder="e.g. agent-service-account"
                hideCharacterCount
                disabled={disabled}
                onBlur={() => setClaimsTouched(true)}
                onChange={(event) => {
                  const next = event.target.value;
                  if ([...next.trim()].length > AGENT_IDENTITY_LIMITS.value) return;
                  onChange({
                    ...value,
                    claims: value.claims.map((item) =>
                      item.claim === row.claim ? { ...item, value: next } : item,
                    ),
                  });
                }}
              />
            </Grid>
          ))}
      </Grid>
      {claimsTouched && current && !validIdentityClaims(value.claims) && (
        <Typography role="alert" color="error" variant="body2">
          Enter a value for every claim.
        </Typography>
      )}
      {error && <Alert severity="error">{error}</Alert>}
    </Stack>
  );
}
