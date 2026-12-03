/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { useGetAgent } from "@agent-management-platform/api-client";
import { MarkdownView } from "@agent-management-platform/views";
import { memo, useEffect, useState } from "react";
import {
  alpha,
  Box,
  IconButton,
  Stack,
  Tooltip,
  Typography,
  type Theme,
} from "@wso2/oxygen-ui";
import { Check, CircleAlert, Copy } from "@wso2/oxygen-ui-icons-react";
import { useParams } from "react-router-dom";

interface ChatMessageProps {
  id: string;
  role: "user" | "assistant";
  content: string;
  /** A failed request: shown as an error, not as something the agent said. */
  error?: { status?: number };
  /** When it was sent or received, in milliseconds since the epoch. */
  timestamp?: number;
  /**
   * Show the agent's name above its reply. Off for a reply that directly follows
   * another, so a run of replies is named once.
   */
  showName?: boolean;
}

const HIDDEN = {
  position: "absolute",
  width: 1,
  height: 1,
  overflow: "hidden",
  clipPath: "inset(50%)",
  whiteSpace: "nowrap",
} as const;

/**
 * On a message: its copy button shows while the message is hovered or holds focus, by
 * CSS alone, so moving the pointer over the conversation renders nothing. A touch
 * screen has no hover, so there it always shows.
 */
const REVEAL_COPY = {
  "& .message-copy": { opacity: 0, transition: "opacity 120ms ease" },
  "&:hover .message-copy, &:focus-within .message-copy": { opacity: 1 },
  "@media (hover: none)": { "& .message-copy": { opacity: 1 } },
} as const;

const formatTime = (timestamp: number) =>
  new Date(timestamp).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

/** Copies a reply's text; confirms with a tick for a moment. */
function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return undefined;
    const timer = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(timer);
  }, [copied]);

  return (
    <Tooltip title={copied ? "Copied" : "Copy"}>
      <IconButton
        className="message-copy"
        size="small"
        aria-label="Copy reply"
        onClick={() => {
          // Unavailable on an insecure origin; then the button does nothing.
          void navigator.clipboard?.writeText(text).then(
            () => setCopied(true),
            () => undefined,
          );
        }}
        sx={{ p: 0.25, color: "text.secondary" }}
      >
        {copied ? <Check size={14} /> : <Copy size={14} />}
      </IconButton>
    </Tooltip>
  );
}

/** Under a message: when it was sent and, for the agent's side, a copy button. */
function MessageMeta({ timestamp, copyText }: { timestamp?: number; copyText?: string }) {
  if (!timestamp && copyText === undefined) return null;
  return (
    <Stack direction="row" spacing={0.5} alignItems="center" sx={{ px: 0.5, minHeight: 22 }}>
      {!!timestamp && (
        <Typography variant="caption" color="text.disabled">
          {formatTime(timestamp)}
        </Typography>
      )}
      {copyText !== undefined && <CopyButton text={copyText} />}
    </Stack>
  );
}

const RADIUS = 2;

/**
 * One message in the try-it chat. The user's own messages sit on the right in a quiet
 * tint, the agent's on the left in a plain bordered bubble, and a failed request as an
 * error block with the raw details, so only the Send button carries the primary colour.
 * Alignment says who is speaking, so "You" is only read out, not shown.
 *
 * Memoized: while a reply streams in, only the message that is growing renders again.
 */
export const ChatMessage = memo(function ChatMessage({
  role,
  content,
  error,
  timestamp,
  showName = true,
}: ChatMessageProps) {
  const { orgId, projectId, agentId } = useParams();
  const { data: agent } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  const isUser = role === "user";

  if (error) {
    return (
      <Stack alignItems="flex-start" spacing={0.5} width="100%" sx={REVEAL_COPY}>
        <Box
          role="alert"
          sx={{
            maxWidth: "min(720px, 85%)",
            minWidth: 0,
            px: 2,
            py: 1.5,
            borderRadius: RADIUS,
            border: "1px solid",
            borderColor: (theme: Theme) => alpha(theme.palette.error.main, 0.4),
            bgcolor: (theme: Theme) => alpha(theme.palette.error.main, 0.06),
          }}
        >
          <Stack direction="row" spacing={1} alignItems="center" color="error.main">
            <CircleAlert size={16} />
            <Typography variant="subtitle2" color="error.main">
              {error.status ? `Request failed (${error.status})` : "Request failed"}
            </Typography>
          </Stack>
          {/* Raw details from the agent: kept as text, and wrapped however long a token is. */}
          <Typography
            component="pre"
            variant="body2"
            color="text.secondary"
            sx={{
              m: 0,
              mt: 1,
              fontFamily: "monospace",
              fontSize: "0.8125rem",
              whiteSpace: "pre-wrap",
              overflowWrap: "anywhere",
              maxHeight: 240,
              overflowY: "auto",
            }}
          >
            {content}
          </Typography>
        </Box>
        <MessageMeta timestamp={timestamp} copyText={content} />
      </Stack>
    );
  }

  return (
    <Box display="flex" justifyContent={isUser ? "flex-end" : "flex-start"} width="100%">
      <Stack
        spacing={0.5}
        alignItems={isUser ? "flex-end" : "flex-start"}
        sx={{ maxWidth: "min(720px, 85%)", minWidth: 0, ...REVEAL_COPY }}
      >
        {isUser ? (
          <Box component="span" sx={HIDDEN}>
            You
          </Box>
        ) : (
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{ px: 0.5, ...(showName ? {} : HIDDEN) }}
          >
            {agent?.displayName ?? "Agent"}
          </Typography>
        )}
        <Box
          sx={{
            maxWidth: "100%",
            px: 2,
            py: 0.5,
            borderRadius: RADIUS,
            overflowWrap: "anywhere",
            ...(isUser
              ? {
                  borderTopRightRadius: 4,
                  // Stronger on a dark background, where a light tint disappears.
                  bgcolor: (theme: Theme) =>
                    alpha(theme.palette.primary.main, theme.palette.mode === "dark" ? 0.24 : 0.1),
                }
              : {
                  borderTopLeftRadius: 4,
                  border: "1px solid",
                  borderColor: "divider",
                  bgcolor: "background.paper",
                }),
            "& p": { color: "text.primary" },
            "& code, & pre": { backgroundColor: "action.hover" },
            "& pre": { overflowX: "auto" },
            // An image the agent or the user sends: a framed preview that keeps its
            // shape, however large the original is, with room around it in the bubble.
            "& img": {
              display: "block",
              width: "auto",
              height: "auto",
              // In pixels, so the bubble shrinks to fit the preview.
              maxWidth: { xs: 240, sm: 360 },
              maxHeight: 320,
              objectFit: "contain",
              my: 1,
              borderRadius: 1,
              border: "1px solid",
              borderColor: "divider",
              bgcolor: "background.paper",
            },
          }}
        >
          <MarkdownView content={content} />
        </Box>
        <MessageMeta timestamp={timestamp} copyText={isUser ? undefined : content} />
      </Stack>
    </Box>
  );
});
