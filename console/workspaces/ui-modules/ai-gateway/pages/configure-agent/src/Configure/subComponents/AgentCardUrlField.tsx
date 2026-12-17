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
import { CircularProgress, IconButton, InputAdornment, Tooltip } from "@wso2/oxygen-ui";
import { Copy, Edit, RefreshCw } from "@wso2/oxygen-ui-icons-react";
import { copyToClipboard, monospaceInputSx } from "@agent-management-platform/shared-component";
import { TextInput } from "@agent-management-platform/views";

interface AgentCardUrlFieldProps {
  url: string;
  /** Leaves the refetch icon out when absent. */
  onRefetch?: () => void;
  isRefetching?: boolean;
  /** Leaves the edit icon out when absent. */
  onEdit?: () => void;
}

/** The registered agent card URL, read only, with its actions inside the field. */
export function AgentCardUrlField({
  url, onRefetch, isRefetching = false, onEdit,
}: AgentCardUrlFieldProps) {
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const copy = () => void copyToClipboard(url).then((succeeded) => {
    setCopyFailed(!succeeded);
    if (!succeeded) return;
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  });

  return (
    <TextInput
      label="Agent card URL"
      size="small"
      fullWidth
      value={url}
      sx={monospaceInputSx}
      helperText={
        copyFailed && <span role="alert">Couldn&apos;t copy. Select the text to copy it yourself.</span>
      }
      slotProps={{
        input: {
          readOnly: true,
          endAdornment: (
            <InputAdornment position="end">
              <Tooltip title={copied ? "Copied!" : "Copy agent card URL"}>
                <IconButton size="small" aria-label="Copy agent card URL" onClick={copy}>
                  <Copy size={16} />
                </IconButton>
              </Tooltip>
              {onRefetch && (
                <Tooltip title="Refetch">
                  <span>
                    <IconButton
                      size="small"
                      aria-label="Refetch"
                      disabled={isRefetching}
                      onClick={onRefetch}
                    >
                      {isRefetching ? <CircularProgress size={16} /> : <RefreshCw size={16} />}
                    </IconButton>
                  </span>
                </Tooltip>
              )}
              {onEdit && (
                <Tooltip title="Edit URL">
                  <IconButton size="small" edge="end" aria-label="Edit URL" onClick={onEdit}>
                    <Edit size={16} />
                  </IconButton>
                </Tooltip>
              )}
            </InputAdornment>
          ),
        },
      }}
    />
  );
}
