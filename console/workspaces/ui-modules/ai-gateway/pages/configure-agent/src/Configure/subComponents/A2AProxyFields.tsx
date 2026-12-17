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

import { useId, type ReactNode } from "react";
import { Box, Button, Grid, Stack, Switch, Typography } from "@wso2/oxygen-ui";
import { Network } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import { A2ASectionHeader } from "./A2ASectionHeader";
import { type A2AProxyDraft, UPSTREAM_HEADER_MAX, UPSTREAM_VALUE_MAX_BYTES } from "./a2aProxyDraft";

interface RoutingHeaderProps {
  enabled: boolean;
  /** Leaves the switch out when absent. */
  onToggle?: (enabled: boolean) => void;
  disabled?: boolean;
  status?: ReactNode;
  actions?: ReactNode;
}

/** The "Route through gateway" section's header, with its switch. */
export function RoutingHeader({
  enabled, onToggle, disabled, status, actions,
}: RoutingHeaderProps) {
  const id = useId();
  return (
    <A2ASectionHeader
      icon={<Network size={20} />}
      selected={enabled}
      title="Route through gateway"
      htmlFor={onToggle && id}
      description="Callers reach the agent through the AI Gateway, with its API keys, CORS and observability."
      status={status}
      actions={
        <>
          {actions}
          {onToggle && (
            <Switch
              id={id}
              checked={enabled}
              disabled={disabled}
              onChange={(_, on) => onToggle(on)}
            />
          )}
        </>
      }
    />
  );
}

interface A2AProxyFieldsProps {
  draft: A2AProxyDraft;
  onChange: (draft: A2AProxyDraft) => void;
  /** True when the server stores a secret for the saved header. */
  hasStoredSecret: boolean;
  error: string | null;
  disabled?: boolean;
}

/** The optional header the gateway sends the agent; its value is write-only. */
export function A2AProxyFields({
  draft, onChange, hasStoredSecret, error, disabled,
}: A2AProxyFieldsProps) {
  const set = (patch: Partial<A2AProxyDraft>) => onChange({ ...draft, ...patch });
  return (
    <Stack spacing={1.5}>
      <Box>
        <Typography variant="subtitle2">Agent credential (optional)</Typography>
        <Typography variant="caption" color="text.secondary">
          A header the gateway adds to each request, if the agent itself requires one.
        </Typography>
      </Box>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            size="small"
            fullWidth
            label="Upstream header"
            placeholder="e.g. X-API-Key"
            value={draft.header}
            disabled={disabled}
            onChange={(e) => set({ header: e.target.value })}
            maxLength={UPSTREAM_HEADER_MAX}
            hideCharacterCount
          />
        </Grid>
        {draft.secret === "replace" && (
          <Grid size={{ xs: 12, md: 6, xl: 8 }}>
            <TextInput
              size="small"
              fullWidth
              type="password"
              showPasswordToggle
              autoComplete="new-password"
              label="Header value"
              placeholder="e.g. Bearer <token>"
              value={draft.value}
              disabled={disabled}
              onChange={(e) => set({ value: e.target.value })}
              // Chars never exceed bytes, so this cap never blocks a valid value.
              maxLength={UPSTREAM_VALUE_MAX_BYTES}
              hideCharacterCount
            />
          </Grid>
        )}
      </Grid>
      {hasStoredSecret && (
        <Stack direction="row" alignItems="center" spacing={1} useFlexGap flexWrap="wrap">
          {draft.secret === "keep" && (
            <>
              <Typography variant="body2" color="text.secondary">A value is stored.</Typography>
              <Button size="small" disabled={disabled} onClick={() => set({ secret: "replace", value: "" })}>Replace</Button>
              <Button size="small" color="error" disabled={disabled} onClick={() => set({ secret: "clear" })}>Clear</Button>
            </>
          )}
          {draft.secret === "clear" && (
            <>
              <Typography variant="body2" color="text.secondary">The stored value is removed when you save.</Typography>
              <Button size="small" disabled={disabled} onClick={() => set({ secret: "keep" })}>Undo</Button>
            </>
          )}
          {draft.secret === "replace" && (
            <Button size="small" disabled={disabled} onClick={() => set({ secret: "keep", value: "" })}>
              Keep stored value
            </Button>
          )}
        </Stack>
      )}
      {error && <Typography variant="caption" color="error">{error}</Typography>}
    </Stack>
  );
}
