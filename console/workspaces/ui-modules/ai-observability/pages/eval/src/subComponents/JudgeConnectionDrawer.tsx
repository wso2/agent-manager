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
import { getErrorMessage } from "@agent-management-platform/shared-component";
import {
  useJudgeConnection,
  useSetJudgeConnection,
} from "@agent-management-platform/api-client";

interface JudgeConnectionDrawerProps {
  open: boolean;
  onClose: () => void;
}

/** Sets the AI Gateway proxy that every LLM judge in the organization calls. */
export function JudgeConnectionDrawer({ open, onClose }: JudgeConnectionDrawerProps) {
  const { data: current, isLoading, error: loadError } = useJudgeConnection(open);
  const { mutate: save, isPending, error: saveError, reset } = useSetJudgeConnection();
  const [baseUrl, setBaseUrl] = useState("");
  const [model, setModel] = useState("");
  // Write-only: never filled from the server; empty keeps the stored key.
  const [apiKey, setApiKey] = useState("");

  useEffect(() => {
    if (!open) return;
    setBaseUrl(current?.baseUrl ?? "");
    setModel(current?.model ?? "");
    setApiKey("");
    reset();
  }, [open, current, reset]);

  const needsKey = !current?.hasApiKey;
  const canSave =
    !!baseUrl.trim() && !!model.trim() && (!needsKey || !!apiKey.trim()) && !isPending;

  const handleSave = () => {
    save(
      { baseUrl: baseUrl.trim(), model: model.trim(), apiKey: apiKey.trim() || undefined },
      { onSuccess: onClose },
    );
  };

  return (
    <DrawerWrapper open={open} onClose={onClose} maxWidth={520}>
      <DrawerHeader title="Judge connection" onClose={onClose} icon={<Plug size={24} />} />
      <DrawerContent>
        <Form.Stack spacing={3}>
          <Typography variant="body2" color="text.secondary">
            Every LLM judge in the organization calls this AI Gateway proxy.
          </Typography>
          {!!loadError && <Alert severity="error">{getErrorMessage(loadError)}</Alert>}
          {!!saveError && <Alert severity="error">{getErrorMessage(saveError)}</Alert>}
          <TextInput
            label="Address"
            id="judgeBaseUrl"
            placeholder="http://default-default.gateway.localhost:19080/<proxy context>"
            value={baseUrl}
            disabled={isLoading}
            onChange={(event) => setBaseUrl(event.target.value)}
            helperText={
              "The AI Gateway proxy URL, for example " +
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
            helperText="The model the proxy sends judge prompts to"
          />
          <TextInput
            label="API key"
            id="judgeApiKey"
            type="password"
            autoComplete="new-password"
            value={apiKey}
            disabled={isLoading}
            onChange={(event) => setApiKey(event.target.value)}
            helperText={
              current?.hasApiKey
                ? "A key is stored. Leave empty to keep it; a new address needs a new key."
                : "The proxy's API key"
            }
          />
          {current && (
            <Typography variant="caption" color="text.secondary">
              Last set by {current.updatedBy} on {new Date(current.updatedAt).toLocaleString()}
            </Typography>
          )}
          <Stack direction="row" spacing={1}>
            <Button variant="contained" onClick={handleSave} disabled={!canSave}>
              Save
            </Button>
            <Button variant="text" onClick={onClose}>
              Cancel
            </Button>
          </Stack>
        </Form.Stack>
      </DrawerContent>
    </DrawerWrapper>
  );
}

export default JudgeConnectionDrawer;
