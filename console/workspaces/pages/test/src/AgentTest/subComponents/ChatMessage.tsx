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

import { copyToClipboard, formatRelativeTime } from "@agent-management-platform/shared-component";
import { MarkdownView } from "@agent-management-platform/views";
import { memo, useEffect, useState, useSyncExternalStore } from "react";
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
import { revealOnHover } from "../utils/revealOnHover";

interface ChatMessageProps {
  role: "user" | "assistant";
  content: string;
  /** A failed request: shown as an error, not as something the agent said. */
  error?: { status?: number };
  /** When it was sent or received, in milliseconds since the epoch. */
  timestamp?: number;
  /** The agent's display name, shown above its replies. */
  agentName?: string;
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

const REVEAL_COPY = revealOnHover(".message-copy");

/** A message takes at most this much of the row, so long lines stay readable. */
const MESSAGE_WIDTH = { maxWidth: "min(720px, 85%)", minWidth: 0 } as const;

// One shared one-minute tick for every message on screen, so "Just now" moves on to
// "2 minutes ago" without a timer per message.
let minute = 0;
let minuteTimer: ReturnType<typeof setInterval> | undefined;
const minuteListeners = new Set<() => void>();
const subscribeToMinute = (listener: () => void) => {
  minuteListeners.add(listener);
  minuteTimer ??= setInterval(() => {
    minute += 1;
    minuteListeners.forEach((notify) => notify());
  }, 60_000);
  return () => {
    minuteListeners.delete(listener);
    if (minuteListeners.size === 0) {
      clearInterval(minuteTimer);
      minuteTimer = undefined;
    }
  };
};
const currentMinute = () => minute;

/** When a message was sent, in the console's relative wording, kept up to date. */
function MessageTime({ timestamp }: { timestamp: number }) {
  useSyncExternalStore(subscribeToMinute, currentMinute, currentMinute);
  return (
    <Typography variant="caption" color="text.disabled">
      {formatRelativeTime(timestamp)}
    </Typography>
  );
}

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
          void copyToClipboard(text).then((ok) => ok && setCopied(true));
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
      {!!timestamp && <MessageTime timestamp={timestamp} />}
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
  agentName,
  showName = true,
}: ChatMessageProps) {
  const isUser = role === "user";

  if (error) {
    return (
      <Stack alignItems="flex-start" spacing={0.5} width="100%" sx={REVEAL_COPY}>
        <Box
          role="alert"
          sx={{
            ...MESSAGE_WIDTH,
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
    <Box
      display="flex"
      justifyContent={isUser ? "flex-end" : "flex-start"}
      width="100%"
      // An image preview is sized against this row (cqw units).
      sx={{ containerType: "inline-size" }}
    >
      <Stack
        spacing={0.5}
        alignItems={isUser ? "flex-end" : "flex-start"}
        sx={{ ...MESSAGE_WIDTH, ...REVEAL_COPY }}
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
            {agentName ?? "Agent"}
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
              // At most 360px, and never wider than the bubble on a narrow message list:
              // 60% of the row's width (cqw) always fits inside a bubble. A length
              // rather than a percentage of the bubble, so the bubble still shrinks to
              // fit the preview.
              maxWidth: "min(360px, 60cqw)",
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
