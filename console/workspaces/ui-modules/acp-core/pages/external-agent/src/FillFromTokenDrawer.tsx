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
import { Alert, Box, Button, Stack, Typography } from "@wso2/oxygen-ui";
import { DrawerContent, DrawerHeader, DrawerWrapper, TextInput } from "@agent-management-platform/views";
import { IdCard } from "@wso2/oxygen-ui-icons-react";
import type { AgentExternalIdentity } from "@agent-management-platform/types";
import { decodeIdentityToken, IDENTITY_TOKEN_LIMIT } from "./identityToken";

export interface FillFromTokenDrawerProps {
  open: boolean;
  canApply: boolean;
  issuer: string;
  /** The claims the identity provider identifies an agent by; the token supplies their values. */
  claimNames: string[];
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

function TokenContents({
  issuer,
  claimNames,
  onClose,
  onApply,
  canApply,
}: FillFromTokenDrawerProps) {
  const [token, setToken] = useState("");
  const [claims, setClaims] = useState<AgentExternalIdentity["claims"]>([]);
  const [error, setError] = useState("");
  const clearResults = () => {
    setClaims([]);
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
        const missing = claimNames.filter((name) => !result.some((row) => row.claim === name));
        if (missing.length) {
          setError(`The token has no usable ${missing.join(", ")} claim. Enter the values manually.`);
        } else {
          setClaims(
            claimNames.flatMap((name) => result.filter((row) => row.claim === name).slice(0, 1)),
          );
        }
      } catch (cause) {
        setError(cause instanceof Error ? cause.message : "Could not decode this token.");
      }
    }, 1000);
    return () => window.clearTimeout(timer);
  }, [token, issuer, claimNames]);
  return (
    <>
      <DrawerHeader icon={<IdCard size={24} />} title="Fill from token" onClose={close} />
      <DrawerContent>
      <Stack spacing={2}>
        <Alert severity="info">
          Decoded locally in your browser. The signature is not verified. Only the identifying
          claims are copied; the token is never sent or stored.
        </Alert>
        <TextInput
          label="Token"
          id="identity-token"
          multiline
          minRows={4}
          value={token}
          placeholder="Paste a JWT to read its identifying claims"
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
              The token carries these values for this identity provider&apos;s claims.
            </Typography>
            {claims.map((row) => (
              <Box key={row.claim} sx={{ overflowWrap: "anywhere" }}>
                {row.claim}: {row.value}
              </Box>
            ))}
          </>
        )}
        <Stack direction="row" spacing={1} justifyContent="flex-end">
          <Button
            variant="contained"
            disabled={!canApply || claims.length === 0}
            onClick={() => {
              onApply(claims);
              close();
            }}
          >
            Use these values
          </Button>
        </Stack>
      </Stack>
      </DrawerContent>
    </>
  );
}
