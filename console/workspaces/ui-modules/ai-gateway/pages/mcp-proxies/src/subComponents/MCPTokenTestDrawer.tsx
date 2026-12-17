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
  MenuItem,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { DrawerContent, DrawerHeader, DrawerWrapper, TextInput } from "@agent-management-platform/views";
import { CircleCheck, CircleX, ShieldCheck } from "@wso2/oxygen-ui-icons-react";
import type { MCPProxyIssuerDocument } from "@agent-management-platform/types";
import {
  decodeMCPToken,
  evaluateMCPToken,
  MCP_TOKEN_LIMIT,
} from "./mcpTokenRules";
export interface MCPTokenTestDrawerProps {
  open: boolean;
  onClose: () => void;
  issuer: MCPProxyIssuerDocument;
  tools: string[];
  audiences: string[];
  issuerOptions?: MCPProxyIssuerDocument[];
}
export function MCPTokenTestDrawer(p: MCPTokenTestDrawerProps) {
  return (
    <DrawerWrapper open={p.open} onClose={p.onClose} minWidth={540}>
      {p.open && <Contents key={p.issuer.metadata.name} {...p} />}
    </DrawerWrapper>
  );
}
function Contents({
  issuer: initialIssuer,
  issuerOptions = [],
  tools,
  audiences,
  onClose,
}: MCPTokenTestDrawerProps) {
  const [selectedIssuer, setSelectedIssuer] = useState(
    initialIssuer.metadata.name,
  );
  const issuer =
    issuerOptions.find((entry) => entry.metadata.name === selectedIssuer) ??
    initialIssuer;
  const availableAudiences = issuerOptions.length
    ? (issuer.status?.effectiveAudiences?.map((a) => a.audience) ?? audiences)
    : audiences;
  const [token, setToken] = useState("");
  const [audience, setAudience] = useState(availableAudiences[0] ?? "");
  const [permissionClaim, setPermissionClaim] = useState("");
  const [error, setError] = useState("");
  const [rows, setRows] = useState<ReturnType<typeof evaluateMCPToken>>([]);
  const clear = () => {
    setRows([]);
    setError("");
  };
  return (
    <>
      <DrawerHeader icon={<ShieldCheck size={24} />} title="Test a token" onClose={onClose} />
      <DrawerContent>
      <Stack spacing={2}>
        <Alert severity="info">
          Signature not checked; tokens are not sent to AMP. This checks decoded
          claims only. The gateway makes the final access decision.
        </Alert>
        {issuerOptions.length > 1 && (
          <TextInput
            select
            id="mcp-token-issuer"
            label="Token issuer"
            value={selectedIssuer}
            slotProps={{
              select: {
                SelectDisplayProps: {
                  "aria-label": "Token issuer",
                  "aria-labelledby": undefined,
                },
              },
            }}
            onChange={(e) => {
              const next = issuerOptions.find(
                (entry) => entry.metadata.name === e.target.value,
              );
              setSelectedIssuer(e.target.value);
              setAudience(
                next?.status?.effectiveAudiences?.[0]?.audience ??
                  next?.spec.audience ??
                  "",
              );
              setPermissionClaim("");
              setToken("");
              clear();
            }}
          >
            {issuerOptions.map((entry) => (
              <MenuItem key={entry.metadata.name} value={entry.metadata.name}>
                {entry.spec.issuer}
              </MenuItem>
            ))}
          </TextInput>
        )}
        <Typography sx={{ overflowWrap: "anywhere" }}>
          Issuer: {issuer.spec.issuer}
        </Typography>
        <TextInput
          select
          id="mcp-test-audience"
          label="MCP audience"
          value={audience}
          slotProps={{
            select: {
              SelectDisplayProps: {
                "aria-label": "MCP audience",
                "aria-labelledby": undefined,
              },
            },
          }}
          onChange={(e) => {
            setAudience(e.target.value);
            clear();
          }}
        >
          {availableAudiences.map((a) => (
            <MenuItem key={a} value={a}>
              {a}
            </MenuItem>
          ))}
        </TextInput>
        <TextInput
          id="mcp-test-token"
          label="Token"
          placeholder="Paste a JWT"
          multiline
          minRows={4}
          maxRows={6}
          value={token}
          maxLength={MCP_TOKEN_LIMIT}
          hideCharacterCount
          autoComplete="off"
          onChange={(e) => {
            setToken(e.target.value);
            clear();
          }}
        />
        <TextInput
          id="mcp-test-permission-claim"
          label="Permission claim override (optional)"
          placeholder="e.g. scp"
          maxLength={128}
          hideCharacterCount
          value={permissionClaim}
          helperText="Use only if this gateway extracts permissions from a custom token claim. Otherwise scope and scp are checked."
          onChange={(e) => {
            setPermissionClaim(e.target.value);
            clear();
          }}
        />
        <Button
          variant="contained"
          disabled={!token}
          onClick={() => {
            clear();
            try {
              setRows(
                evaluateMCPToken(
                  decodeMCPToken(token),
                  issuer,
                  tools,
                  audience ? [audience] : [],
                  permissionClaim.trim(),
                ),
              );
            } catch (e) {
              setError(
                e instanceof Error ? e.message : "Could not decode token",
              );
            }
          }}
        >
          Check claims
        </Button>
        {error && <Alert severity="error">{error}</Alert>}
        {rows.length > 0 && (
          <Alert
            severity={rows.every((row) => row.matches) ? "success" : "warning"}
            variant="outlined"
            sx={{ color: "text.primary", bgcolor: "background.paper" }}
          >
            {rows.filter((row) => row.matches).length} of {rows.length} tools
            match this token&apos;s claims. This is a local claim check; the gateway
            still verifies the token.
          </Alert>
        )}
        {rows.map((row) => (
          <Box key={row.name} sx={{ borderTop: "1px solid", borderColor: "divider", pt: 1.5 }}>
            <Stack direction="row" spacing={1} alignItems="flex-start">
              <Box component="span" sx={{ display: "inline-flex", flexShrink: 0, mt: 0.25, color: row.matches ? "success.main" : "error.main" }}>
                {row.matches ? (
                  <CircleCheck size={20} aria-hidden="true" />
                ) : (
                  <CircleX size={20} aria-hidden="true" />
                )}
              </Box>
              <Typography sx={{ overflowWrap: "anywhere", color: "text.primary", fontWeight: 600 }}>
                {row.name}: {row.matches ? "Claim check passed" : "Claim check failed"}
              </Typography>
            </Stack>
            <Typography variant="body2" sx={{ ml: 3.5 }}>{row.reason}</Typography>
          </Box>
        ))}
      </Stack>
      </DrawerContent>
    </>
  );
}
