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
import { Box, Button, Typography } from "@wso2/oxygen-ui";
import { Check, Copy } from "@wso2/oxygen-ui-icons-react";
import { ConsoleAction, useTrack } from "@agent-management-platform/api-client";
import { copyToClipboard } from "../utils/clipboard";

const COPY_FEEDBACK_MS = 1500;

export interface CommandBlockProps {
  /** What is shown. May carry a placeholder where a secret goes; see `copyValue`. */
  display: string;
  /** What is copied, such as the command with the real token in. Defaults to `display`. */
  copyValue?: string;
  /** Names the block in its copy button's accessible name: "Copy {copyLabel}". */
  copyLabel: string;
  /** The label over the block. */
  language?: string;
  /**
   * A stable analytics label for copies, such as "setup-install". It must be a constant:
   * it becomes the snippet_type dimension. Copies are tracked only when it is set, and
   * never with what was copied.
   */
  analyticsId?: string;
  /** Shows the Copy button (the default). Hide it while the text cannot be run yet. */
  showCopyButton?: boolean;
}

/**
 * A command (or value) to copy, in setup instructions: a header with its language and
 * a Copy button over the text. Themed for light and dark.
 */
export function CommandBlock({
  display,
  copyValue,
  copyLabel,
  language = "bash",
  analyticsId,
  showCopyButton = true,
}: CommandBlockProps) {
  const [copied, setCopied] = useState(false);
  const { track } = useTrack();

  useEffect(() => {
    if (!copied) return undefined;
    const timer = setTimeout(() => setCopied(false), COPY_FEEDBACK_MS);
    return () => clearTimeout(timer);
  }, [copied]);

  const handleCopy = () => {
    void copyToClipboard(copyValue ?? display).then((succeeded) => {
      if (!succeeded) return;
      setCopied(true);
      if (analyticsId) track(ConsoleAction.CopySnippet, { snippet_type: analyticsId, language });
    });
  };

  return (
    <Box sx={{ border: "1px solid", borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          px: 2,
          py: 0.5,
          borderBottom: "1px solid",
          borderColor: "divider",
          // The Copy button takes this colour (color="inherit"): muted, like the label.
          color: "text.secondary",
        }}
      >
        <Typography variant="caption" sx={{ fontFamily: "monospace" }}>
          {language}
        </Typography>
        {showCopyButton && (
          <Button
            size="small"
            aria-label={`Copy ${copyLabel}`}
            onClick={handleCopy}
            color="inherit"
            startIcon={copied ? <Check size={14} /> : <Copy size={14} />}
          >
            {copied ? "Copied" : "Copy"}
          </Button>
        )}
      </Box>
      <Box
        component="pre"
        sx={{
          m: 0,
          p: 2,
          fontFamily: "monospace",
          fontSize: "0.875rem",
          whiteSpace: "pre-wrap",
          wordBreak: "break-all",
          bgcolor: "action.hover",
        }}
      >
        {display}
      </Box>
    </Box>
  );
}
