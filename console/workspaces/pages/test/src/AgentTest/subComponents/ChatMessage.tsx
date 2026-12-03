/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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
import { alpha, Box, Stack, Typography, type Theme } from "@wso2/oxygen-ui";
import { CircleAlert } from "@wso2/oxygen-ui-icons-react";
import { useParams } from "react-router-dom";

interface ChatMessageProps {
  id: string;
  role: "user" | "assistant";
  content: string;
  /** A failed request: shown as an error, not as something the agent said. */
  error?: { status?: number };
}

const RADIUS = 2;

/**
 * One message in the try-it chat. The user's own messages sit on the right in a quiet
 * tint, the agent's on the left in a plain bordered bubble, and a failed request as an
 * error block with the raw details, so only the Send button carries the primary colour.
 */
export function ChatMessage({ role, content, error }: ChatMessageProps) {
  const { orgId, projectId, agentId } = useParams();
  const { data: agent } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  const isUser = role === "user";

  if (error) {
    return (
      <Box display="flex" justifyContent="flex-start" width="100%">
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
      </Box>
    );
  }

  return (
    <Box display="flex" justifyContent={isUser ? "flex-end" : "flex-start"} width="100%">
      <Stack
        spacing={0.5}
        alignItems={isUser ? "flex-end" : "flex-start"}
        sx={{ maxWidth: "min(720px, 85%)", minWidth: 0 }}
      >
        <Typography variant="caption" color="text.secondary" sx={{ px: 0.5 }}>
          {isUser ? "You" : (agent?.displayName ?? "Agent")}
        </Typography>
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
                  bgcolor: (theme: Theme) => alpha(theme.palette.primary.main, 0.1),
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
      </Stack>
    </Box>
  );
}
