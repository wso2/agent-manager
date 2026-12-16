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
import {
  Alert,
  Box,
  Button,
  Checkbox,
  FormControlLabel,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { DrawerContent, DrawerHeader, DrawerWrapper, TextInput } from "@agent-management-platform/views";
import { IdCard } from "@wso2/oxygen-ui-icons-react";
import {
  AGENT_IDENTITY_LIMITS,
  type AgentExternalIdentity,
} from "@agent-management-platform/types";
import {
  decodeIdentityToken,
  IDENTITY_TOKEN_LIMIT,
  SUGGESTED_IDENTITY_CLAIMS,
} from "./identityToken";

export interface FillFromTokenDrawerProps {
  open: boolean;
  canApply: boolean;
  issuer: string;
  onClose: () => void;
  onApply: (claims: AgentExternalIdentity["claims"]) => void;
}

// Unmounting the contents also clears sensitive state when the parent closes the drawer.
export function FillFromTokenDrawer(props: FillFromTokenDrawerProps) {
  return (
    <DrawerWrapper open={props.open} onClose={props.onClose} minWidth={520}>
      {props.open && <TokenContents key={props.issuer} {...props} />}
    </DrawerWrapper>
  );
}

function TokenContents({ issuer, onClose, onApply, canApply }: FillFromTokenDrawerProps) {
  const [token, setToken] = useState("");
  const [claims, setClaims] = useState<AgentExternalIdentity["claims"]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [error, setError] = useState("");
  const clearResults = () => {
    setClaims([]);
    setSelected([]);
    setError("");
  };
  const close = () => {
    setToken("");
    clearResults();
    onClose();
  };
  useEffect(() => {
    if (!token.trim()) return;
    const timer = window.setTimeout(() => {
      try {
        const result = decodeIdentityToken(token, issuer);
        setClaims(result);
        if (!result.length)
          setError("No eligible string claims were found. Enter identifying claims manually.");
      } catch (cause) {
        setError(cause instanceof Error ? cause.message : "Could not decode this token.");
      }
    }, 1000);
    return () => window.clearTimeout(timer);
  }, [token, issuer]);
  return (
    <>
      <DrawerHeader icon={<IdCard size={24} />} title="Fill from token" onClose={close} />
      <DrawerContent>
      <Stack spacing={2}>
        <Alert severity="info">
          Decoded locally in your browser. The signature is not verified. Only selected identifying
          claims are copied; the token is never sent or stored.
        </Alert>
        <TextInput
          label="Token"
          id="identity-token"
          multiline
          minRows={4}
          value={token}
          placeholder="Paste a JWT to inspect its identifying claims"
          maxLength={IDENTITY_TOKEN_LIMIT}
          hideCharacterCount
          autoComplete="off"
          onChange={(event) => {
            setToken(event.target.value);
            clearResults();
          }}
        />
        {error && <Alert severity="error">{error}</Alert>}
        {claims.length > 0 && (
          <>
            <Typography>
              Select 1–{AGENT_IDENTITY_LIMITS.claims} claims. All selected claims must match to
              identify this agent.
            </Typography>
            {claims.map((row) => (
              <FormControlLabel
                key={row.claim}
                control={
                  <Checkbox
                    checked={selected.includes(row.claim)}
                    disabled={
                      selected.length >= AGENT_IDENTITY_LIMITS.claims &&
                      !selected.includes(row.claim)
                    }
                    onChange={(_, checked) =>
                      setSelected(
                        checked
                          ? [...selected, row.claim]
                          : selected.filter((name) => name !== row.claim),
                      )
                    }
                  />
                }
                label={
                  <Box sx={{ overflowWrap: "anywhere" }}>
                    {row.claim}: {row.value}
                    {SUGGESTED_IDENTITY_CLAIMS.includes(row.claim) ? " (suggested)" : ""}
                  </Box>
                }
              />
            ))}
          </>
        )}
        <Stack direction="row" spacing={1} justifyContent="flex-end">
          <Button
            variant="contained"
            disabled={
              !canApply || !selected.length || selected.length > AGENT_IDENTITY_LIMITS.claims
            }
            onClick={() => {
              onApply(claims.filter((row) => selected.includes(row.claim)));
              close();
            }}
          >
            Use selected claims
          </Button>
        </Stack>
      </Stack>
      </DrawerContent>
    </>
  );
}
