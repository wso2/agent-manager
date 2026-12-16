/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { type FormEvent, useEffect, useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Check } from "@wso2/oxygen-ui-icons-react";
import {
  extractServerErrorMessage,
  useGenerateOAuth2KeyToken,
  useGetOAuth2Key,
} from "@agent-management-platform/api-client";
import { TextInput } from "@agent-management-platform/views";
import type { OAuth2Key, OAuth2KeyTokenResponse } from "@agent-management-platform/types";
import { tokenBlockedReason } from "../form/keyProperties";
import { CopyField } from "./CopyField";

interface OAuth2KeyTokenDialogProps {
  orgName: string;
  /** The key to get a token with; the dialog is open while it is set. */
  oauth2Key: OAuth2Key | null;
  onClose: () => void;
}

/** Space-separated values, as the API Portal's token form takes them. */
const words = (value: string) => value.split(/\s+/).filter(Boolean);

/** A lifetime in the largest whole unit: 3600 is "1 hour", 90 is "90 seconds". */
export function lifetimeText(seconds: number): string {
  const units: Array<[number, string]> = [
    [86400, "day"],
    [3600, "hour"],
    [60, "minute"],
  ];
  const [size, unit] = units.find(([s]) => seconds % s === 0) ?? [1, "second"];
  const n = seconds / size;
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
}

/**
 * What the key manager granted, not what was asked for: it may grant less. A key manager may
 * leave the scopes out when it granted those requested (RFC 6749 §5.1), so that is said, not none.
 */
function scopesText(token: OAuth2KeyTokenResponse): string {
  if (!token.scopesReported) {
    return token.scopes.length
      ? `scopes: ${token.scopes.join(" ")} (as requested; not reported by the key manager)`
      : "scopes not reported by the key manager (its defaults)";
  }
  return token.scopes.length ? `scopes: ${token.scopes.join(" ")}` : "no scopes granted";
}

function tokenSummary(token: OAuth2KeyTokenResponse): string {
  return [
    token.tokenType,
    token.expiresIn ? `valid for ${lifetimeText(token.expiresIn)}` : undefined,
    scopesText(token),
  ]
    .filter(Boolean)
    .join(" · ");
}

/**
 * Gets an access token for a key with the client credentials grant, as the API Portal's "Get an
 * access token" dialog does. The consumer secret is asked for every time: it is never stored.
 * The issued token is shown once and kept nowhere.
 */
export function OAuth2KeyTokenDialog({ orgName, oauth2Key, onClose }: OAuth2KeyTokenDialogProps) {
  // Read for the client's properties, so a client that cannot get a token says so up front.
  const detail = useGetOAuth2Key({ orgName, keyName: oauth2Key?.name });
  const generate = useGenerateOAuth2KeyToken();
  const [secret, setSecret] = useState("");
  const [scopes, setScopes] = useState("");
  const [resources, setResources] = useState("");
  const [formError, setFormError] = useState<string | null>(null);
  const [token, setToken] = useState<OAuth2KeyTokenResponse | null>(null);
  // Separate from the token so the result keeps its content while it fades out.
  const [tokenOpen, setTokenOpen] = useState(false);
  // The request whose answer may still be shown. Closing the dialog or opening another key retires
  // it, so a token that arrives afterwards is neither shown nor allowed to clear the new form.
  const activeRequest = useRef(0);
  useEffect(() => {
    activeRequest.current += 1;
  }, [oauth2Key?.name]);

  const reset = () => {
    setSecret("");
    setScopes("");
    setResources("");
    setFormError(null);
    generate.reset();
  };
  const cancel = () => {
    activeRequest.current += 1;
    reset();
    onClose();
  };
  const done = () => {
    setTokenOpen(false);
    onClose();
  };

  const blocked = tokenBlockedReason(detail.data?.properties);
  // Until the client is read, whether it can get a token at all is unknown: a secret typed for a
  // public client would only be refused. A read that fails leaves the server to decide.
  const checking = detail.isLoading;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!oauth2Key || generate.isPending || checking || blocked) return;
    if (!secret) {
      setFormError("Enter the consumer secret for this key.");
      return;
    }
    setFormError(null);
    const request = ++activeRequest.current;
    try {
      const issued = await generate.mutateAsync({
        params: { orgName, keyName: oauth2Key.name },
        body: {
          consumerSecret: secret,
          ...(words(scopes).length ? { scopes: words(scopes) } : {}),
          // Sent as a list: RFC 8707 takes each as its own resource parameter.
          ...(words(resources).length ? { resources: words(resources) } : {}),
        },
      });
      if (request !== activeRequest.current) return;
      reset();
      setToken(issued);
      setTokenOpen(true);
    } catch (failure) {
      if (request !== activeRequest.current) return;
      // Kept here, and the mutation let go: it holds the consumer secret that was sent.
      setFormError(extractServerErrorMessage(failure) ?? "Could not get a token.");
      generate.reset();
    }
  };

  return (
    <>
      <Dialog open={!!oauth2Key && !tokenOpen} onClose={cancel} maxWidth="sm" fullWidth>
        <Box component="form" onSubmit={submit} noValidate>
          <DialogTitle>Get an Access Token</DialogTitle>
          <DialogContent>
            <Stack spacing={2.5}>
              <Box>
                <Typography variant="body2" color="text.secondary">
                  Consumer Key
                </Typography>
                <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
                  {oauth2Key?.consumerKey}
                </Typography>
              </Box>
              {checking ? (
                <Box display="flex" justifyContent="center" alignItems="center" minHeight={120}>
                  <CircularProgress aria-label="Checking the OAuth2 client" />
                </Box>
              ) : blocked ? (
                <Alert severity="info">{blocked}</Alert>
              ) : (
                <>
                  <TextInput
                    id="oauth2-key-token-secret"
                    label="Consumer Secret"
                    size="small"
                    placeholder="Enter the key's consumer secret"
                    type="password"
                    showPasswordToggle
                    autoComplete="off"
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    disabled={generate.isPending}
                    helperText="The client's secret. The platform does not keep it, so it is needed each time."
                  />
                  <TextInput
                    id="oauth2-key-token-scopes"
                    label="Scopes (optional)"
                    size="small"
                    placeholder="e.g. read write"
                    value={scopes}
                    onChange={(e) => setScopes(e.target.value)}
                    disabled={generate.isPending}
                    helperText="Space-separated. The key manager decides what this client may actually have."
                  />
                  <TextInput
                    id="oauth2-key-token-resources"
                    label="Resource Indicators (optional)"
                    size="small"
                    placeholder="e.g. https://api.example.com/orders"
                    value={resources}
                    onChange={(e) => setResources(e.target.value)}
                    disabled={generate.isPending}
                    helperText="Space-separated absolute URIs. Names the APIs this token is for; the key manager decides whether to restrict it to them."
                  />
                </>
              )}
              {formError && !blocked && <Alert severity="error">{formError}</Alert>}
            </Stack>
          </DialogContent>
          <DialogActions>
            <Button variant="outlined" onClick={cancel}>
              Cancel
            </Button>
            {!blocked && (
              <Button type="submit" variant="contained" disabled={generate.isPending || checking}>
                {generate.isPending ? "Getting token…" : "Get token"}
              </Button>
            )}
          </DialogActions>
        </Box>
      </Dialog>

      <Dialog
        open={tokenOpen}
        onClose={done}
        // Gone once closed: the token is a live credential and is kept nowhere.
        slotProps={{ transition: { onExited: () => setToken(null) } }}
        maxWidth="sm"
        fullWidth
      >
        {token && (
          <>
            <DialogTitle>
              <Stack direction="row" spacing={1} alignItems="center">
                <Check size={20} />
                <span>Access Token Issued</span>
              </Stack>
            </DialogTitle>
            <DialogContent>
              <Stack spacing={2}>
                <Typography variant="body2" color="text.secondary">
                  {tokenSummary(token)}
                </Typography>
                <CopyField label="Access Token" value={token.accessToken} />
                <Alert severity="warning">
                  This token is a live credential. It is not stored anywhere in the platform —
                  close this and it is gone.
                </Alert>
              </Stack>
            </DialogContent>
          </>
        )}
        <DialogActions>
          <Button variant="contained" onClick={done}>
            Done
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}
