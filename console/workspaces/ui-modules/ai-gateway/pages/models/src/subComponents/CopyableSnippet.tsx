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
import { Box, IconButton, Stack, Tooltip } from "@wso2/oxygen-ui";
import { Check, Copy } from "@wso2/oxygen-ui-icons-react";
import { copyToClipboard } from "@agent-management-platform/shared-component";

export interface CopyableSnippetProps {
  text: string;
  /** Accessible name of the copy button, e.g. "Copy command". */
  copyLabel?: string;
}

/**
 * A code box whose scroll area and copy button are separate elements, so the
 * button neither scrolls away nor covers the text.
 */
export function CopyableSnippet({ text, copyLabel = "Copy" }: CopyableSnippetProps) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    if (await copyToClipboard(text)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  };
  return (
    <Stack
      direction="row"
      spacing={1}
      alignItems="flex-start"
      sx={{ border: 1, borderColor: "divider", borderRadius: 1, bgcolor: "action.hover", p: 1 }}
    >
      <Box
        component="pre"
        sx={{
          m: 0,
          p: 1,
          flex: 1,
          minWidth: 0,
          overflowX: "auto",
          fontFamily: "monospace",
          fontSize: "0.8125rem",
          lineHeight: 1.6,
          color: "text.primary",
        }}
      >
        {text}
      </Box>
      <Tooltip title={copied ? "Copied" : copyLabel}>
        <IconButton size="small" aria-label={copyLabel} onClick={() => void copy()}>
          {copied ? <Check size={16} /> : <Copy size={16} />}
        </IconButton>
      </Tooltip>
    </Stack>
  );
}
