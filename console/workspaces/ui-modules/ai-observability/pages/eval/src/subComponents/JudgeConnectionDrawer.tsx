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
import { Alert, Button, Form, Stack, Typography } from "@wso2/oxygen-ui";
import { Plug } from "@wso2/oxygen-ui-icons-react";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  TextInput,
} from "@agent-management-platform/views";
import {
  formatRelativeTime,
  getErrorMessage,
} from "@agent-management-platform/shared-component";
import {
  useJudgeConnection,
  useSetJudgeConnection,
} from "@agent-management-platform/api-client";
import { useParams } from "react-router-dom";

/** The Evaluators page query param that opens the judge connection drawer. */
export const JUDGE_CONNECTION_PARAM = "judgeConnection";

/** Whether two addresses differ in scheme, host or port; false when either does not parse. */
function originChanged(stored: string, typed: string): boolean {
  try {
    return new URL(stored).origin !== new URL(typed.trim()).origin;
  } catch {
    return false;
  }
}

interface JudgeConnectionDrawerProps {
  open: boolean;
  onClose: () => void;
}

/** Sets the LLM provider or AI Gateway proxy that every LLM judge in the organization calls. */
export function JudgeConnectionDrawer({ open, onClose }: JudgeConnectionDrawerProps) {
  const { orgId } = useParams<{ orgId: string }>();
  const { data: current, isLoading, error: loadError } = useJudgeConnection(orgId, open);
  const { mutate: save, isPending, error: saveError, reset } = useSetJudgeConnection();
  const [baseUrl, setBaseUrl] = useState("");
  const [model, setModel] = useState("");
  const [apiKeyHeader, setApiKeyHeader] = useState("");
  // Write-only: never filled from the server; empty keeps the stored key.
  const [apiKey, setApiKey] = useState("");

  useEffect(() => {
    if (!open) return;
    setBaseUrl(current?.baseUrl ?? "");
    setModel(current?.model ?? "");
    setApiKeyHeader(current?.apiKeyHeader ?? "");
    setApiKey("");
    reset();
  }, [open, current, reset]);

  const newHost = !!current?.hasApiKey && originChanged(current.baseUrl, baseUrl);
  const needsKey = !current?.hasApiKey || newHost;
  const canSave =
    !!baseUrl.trim() && !!model.trim() && (!needsKey || !!apiKey.trim()) && !isPending;

  const handleSave = () => {
    save(
      {
        baseUrl: baseUrl.trim(),
        model: model.trim(),
        apiKeyHeader: apiKeyHeader.trim() || undefined,
        apiKey: apiKey.trim() || undefined,
      },
      { onSuccess: onClose },
    );
  };

  return (
    <DrawerWrapper open={open} onClose={onClose} maxWidth={520}>
      <DrawerHeader title="Judge connection" onClose={onClose} icon={<Plug size={24} />} />
      <DrawerContent>
        <Form.Stack spacing={3}>
          <Typography variant="body2" color="text.secondary">
            Every LLM judge in the organization calls this address: an LLM provider&apos;s own, or
            an AI Gateway proxy.
          </Typography>
          {!!loadError && <Alert severity="error">{getErrorMessage(loadError)}</Alert>}
          {!!saveError && <Alert severity="error">{getErrorMessage(saveError)}</Alert>}
          <TextInput
            label="Address"
            id="judgeBaseUrl"
            placeholder="https://api.openai.com/v1"
            value={baseUrl}
            disabled={isLoading}
            onChange={(event) => setBaseUrl(event.target.value)}
            helperText={
              "An LLM provider's address, such as https://api.openai.com/v1 or " +
              "https://api.anthropic.com, or an AI Gateway proxy URL, such as " +
              "http://default-default.gateway.localhost:19080/<proxy context>"
            }
          />
          <TextInput
            label="Model"
            id="judgeModel"
            placeholder="gpt-4o-mini"
            value={model}
            disabled={isLoading}
            onChange={(event) => setModel(event.target.value)}
            helperText="The model that answers judge prompts"
          />
          <TextInput
            label="API key header (optional)"
            id="judgeApiKeyHeader"
            placeholder="api-key"
            value={apiKeyHeader}
            disabled={isLoading}
            onChange={(event) => setApiKeyHeader(event.target.value)}
            helperText={
              "Authorization for OpenAI, x-api-key for Anthropic. Empty for an AI Gateway " +
              "proxy: api-key, or the Header Name it shows beside the proxy's Endpoint URL."
            }
          />
          <TextInput
            label={needsKey ? "API key" : "API key (optional)"}
            id="judgeApiKey"
            type="password"
            autoComplete="new-password"
            placeholder={needsKey ? "The provider's or the proxy's API key" : "Leave empty to keep the stored key"}
            value={apiKey}
            disabled={isLoading}
            onChange={(event) => setApiKey(event.target.value)}
            helperText={
              newHost
                ? "The address's scheme, host or port changed, so enter the key for the new address"
                : current?.hasApiKey
                  ? "A key is stored. A new host, port or scheme needs a new key."
                  : "Sent with every judge call; it is never shown again"
            }
          />
          {current && (
            <Typography variant="caption" color="text.secondary">
              Last set by {current.updatedBy} {formatRelativeTime(current.updatedAt)}
            </Typography>
          )}
          <Stack direction="row" spacing={1} justifyContent="flex-start">
            <Button variant="outlined" onClick={onClose} disabled={isPending}>
              Cancel
            </Button>
            <Button variant="contained" onClick={handleSave} disabled={!canSave}>
              Save
            </Button>
          </Stack>
        </Form.Stack>
      </DrawerContent>
    </DrawerWrapper>
  );
}

export default JudgeConnectionDrawer;
