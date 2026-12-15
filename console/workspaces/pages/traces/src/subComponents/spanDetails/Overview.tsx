/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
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

import {
  NoDataFound,
  JSONView,
  MarkdownView,
} from "@agent-management-platform/views";
import {
  Accordion,
  AccordionSummary,
  AccordionDetails,
  Box,
  Card,
  CardContent,
  Chip,
  Divider,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Info, ChevronDown } from "@wso2/oxygen-ui-icons-react";
import {
  AmpAttributes,
  PromptMessage,
  ToolData,
  AgentData,
  CrewAITaskData,
} from "@agent-management-platform/types";
import { memo, useCallback, useMemo, useState } from "react";

interface OverviewProps {
  ampAttributes?: AmpAttributes;
}

interface MessageListProps {
  title: string;
  messages: Partial<PromptMessage>[];
  getRoleColor: (role: string) => "default" | "primary" | "success" | "info";
  "data-testid"?: string;
  showEmptyMessage?: boolean;
  defaultExpanded?: boolean;
  /** Draws a divider above the list, to separate it from a section before it. */
  separated?: boolean;
}

function formattedMessage(message: string) {
  /**
   * Recursively parse JSON strings, including nested JSON strings
   * within the parsed object/array
   */
  function recursiveParse(value: any): any {
    // If it's a string, try to parse it as JSON
    if (typeof value === "string") {
      try {
        const parsed = JSON.parse(value);
        // Recursively process the parsed result
        return recursiveParse(parsed);
      } catch {
        // If parsing fails, return the original string
        return value;
      }
    }

    // If it's an array, recursively process each element
    if (Array.isArray(value)) {
      return value.map((item) => recursiveParse(item));
    }

    // If it's an object, recursively process each property
    if (value !== null && typeof value === "object") {
      const result: Record<string, any> = {};
      for (const key in value) {
        if (Object.prototype.hasOwnProperty.call(value, key)) {
          result[key] = recursiveParse(value[key]);
        }
      }
      return result;
    }

    // For primitives (number, boolean, null), return as-is
    return value;
  }

  try {
    const parsed = recursiveParse(message);
    return JSON.stringify(parsed, null, 2);
  } catch {
    return message;
  }
}


const MessageList = memo(function MessageList({
  title,
  messages,
  getRoleColor,
  "data-testid": testId,
  showEmptyMessage = false,
  defaultExpanded = false,
  separated = false,
}: MessageListProps) {
  const [isExpanded, setIsExpanded] = useState(defaultExpanded);

  if (messages.length === 0) {
    if (!showEmptyMessage) {
      return null;
    }

    return (
      <Box data-testid={testId}>
        <Typography variant="h6" sx={{ mb: 2 }}>
          {title}
        </Typography>
        <Card variant="outlined" sx={{ bgcolor: "action.hover" }}>
          <CardContent>
            <Typography variant="body2" color="text.secondary">
              No data available
            </Typography>
          </CardContent>
        </Card>
      </Box>
    );
  }

  return (
    <Stack data-testid={testId}>
      {separated && <Divider sx={{ my: 2 }} />}
      <Accordion
        expanded={isExpanded}
        onChange={(_, expanded) => setIsExpanded(expanded)}
        disableGutters
        elevation={0}
        sx={{
          bgcolor: "transparent",
          border: "none",
          "&:before": { display: "none" },
        }}
      >
        <AccordionSummary expandIcon={<ChevronDown />}>
          <Typography variant="h6">{title}</Typography>
        </AccordionSummary>
        <AccordionDetails>
          <Stack spacing={2}>
            {messages.map((message, index) => {
              const messageKey =
                (message as PromptMessage & { id?: string }).id ?? index;
              return (
                <Card key={messageKey} variant="outlined">
                  <CardContent>
                    <Stack spacing={1.5}>
                      <Box
                        sx={{ display: "flex", alignItems: "center", gap: 1 }}
                      >
                        {message?.role && message.role !== "unknown" && (
                          <Chip
                            label={
                              message.role.charAt(0).toUpperCase() +
                              message.role.slice(1)
                            }
                            size="small"
                            color={getRoleColor(message.role)}
                            variant="outlined"
                          />
                        )}
                      </Box>
                      {message.content && !message.role && (
                        <JSONView json={formattedMessage(message.content)} />
                      )}
                      {message.content && message.role && (
                        <MarkdownView content={message.content} />
                      )}
                      {message.toolCalls && message.toolCalls.length > 0 && (
                        <Box>
                          <Stack spacing={1}>
                            {message.toolCalls.map((toolCall, toolIndex) => {
                              const toolCallKey = toolCall.id ?? toolIndex;

                              return (
                                <Card key={toolCallKey} variant="outlined">
                                  <CardContent>
                                    <Typography
                                      variant="caption"
                                      sx={{ fontWeight: "bold" }}
                                    >
                                      {toolCall.name}
                                    </Typography>
                                    {toolCall.arguments && (
                                      <Typography
                                        variant="caption"
                                        sx={{
                                          display: "block",
                                          mt: 0.5,
                                          fontFamily: "monospace",
                                          whiteSpace: "pre-wrap",
                                          wordBreak: "break-word",
                                        }}
                                      >
                                        {formattedMessage(toolCall.arguments)}
                                      </Typography>
                                    )}
                                  </CardContent>
                                </Card>
                              );
                            })}
                          </Stack>
                        </Box>
                      )}
                    </Stack>
                  </CardContent>
                </Card>
              );
            })}
          </Stack>
        </AccordionDetails>
      </Accordion>
    </Stack>
  );
});

export function Overview({ ampAttributes }: OverviewProps) {
  const normalizeMessages = useCallback(
    (
      input: PromptMessage[] | string[] | string | undefined,
    ): (Partial<PromptMessage> | { content: string })[] => {
      if (!input) return [];
      if (typeof input === "string") {
        return [{ content: input }];
      }
      // Handle string arrays (e.g., for embedding documents)
      if (
        Array.isArray(input) &&
        input.length > 0 &&
        typeof input[0] === "string"
      ) {
        return (input as string[]).map((doc) => ({ content: doc }));
      }
      // Handle PromptMessage arrays
      return input as PromptMessage[];
    },
    [],
  );

  const inputMessages = useMemo(
    () => normalizeMessages(ampAttributes?.input),
    [ampAttributes?.input, normalizeMessages],
  );

  const outputMessages = useMemo(
    () => normalizeMessages(ampAttributes?.output),
    [ampAttributes?.output, normalizeMessages],
  );

  // Extract name from data based on kind
  const name = useMemo(() => {
    const { kind, data } = ampAttributes || {};
    if (kind === "tool" && data) {
      return (data as ToolData).name;
    } else if (kind === "agent" && data) {
      return (data as AgentData).name;
    } else if (kind === "crewaitask" && data) {
      return (data as CrewAITaskData).name;
    }
    return undefined;
  }, [ampAttributes]);

  // Extract description for CrewAI tasks
  const taskDescription = useMemo(() => {
    const { kind, data } = ampAttributes || {};
    if (kind === "crewaitask" && data) {
      return (data as CrewAITaskData).description;
    }
    return undefined;
  }, [ampAttributes]);

  // Extract system prompt for agent spans
  const systemPrompt = useMemo(() => {
    const { kind, data } = ampAttributes || {};
    if (kind === "agent" && data) {
      return (data as AgentData).systemPrompt;
    }
    return undefined;
  }, [ampAttributes]);

  const hasContent = inputMessages.length > 0 || outputMessages.length > 0;

  const getRoleColor = useCallback((role: string) => {
    switch (role) {
      case "system":
        return "default";
      case "user":
        return "primary";
      case "assistant":
        return "success";
      case "tool":
        return "info";
      default:
        return "default";
    }
  }, []);

  const hasLeadingSection = !!(name || taskDescription || systemPrompt);

  if (!hasContent && !name) {
    return (
      <NoDataFound
        message="Failed to extract span details"
        iconElement={Info}
        subtitle="Try selecting a different span"
        disableBackground
      />
    );
  }

  return (
    <Stack spacing={3}>
      {name && (
        <Stack spacing={1}>
          <Typography variant="h6">Name</Typography>
          <Card variant="outlined">
            <CardContent>
              <Typography variant="body2">{name}</Typography>
            </CardContent>
          </Card>
        </Stack>
      )}

      {taskDescription && (
        <Stack spacing={1}>
          <Typography variant="h6">Description</Typography>
          <Card variant="outlined">
            <CardContent>
              <Typography
                variant="body2"
                sx={{
                  whiteSpace: "pre-wrap",
                  wordBreak: "break-word",
                }}
              >
                {taskDescription}
              </Typography>
            </CardContent>
          </Card>
        </Stack>
      )}

      {systemPrompt && (
        <Stack spacing={1}>
          <Typography variant="h6">System Prompt</Typography>
          <Card variant="outlined">
            <CardContent>
              <Typography
                variant="body2"
                sx={{
                  whiteSpace: "pre-wrap",
                  wordBreak: "break-word",
                }}
              >
                {formattedMessage(systemPrompt)}
              </Typography>
            </CardContent>
          </Card>
        </Stack>
      )}

      {/* A divider only between sections: the first one sits right under the tab bar,
          which already draws its own line. */}
      <MessageList
        title={
          ampAttributes?.inputTruncated
            ? `Input Messages (first ${inputMessages.length.toLocaleString()} shown)`
            : "Input Messages"
        }
        messages={inputMessages}
        getRoleColor={getRoleColor}
        data-testid="input-messages"
        showEmptyMessage={false}
        defaultExpanded
        separated={hasLeadingSection}
      />
      <MessageList
        title={
          ampAttributes?.outputTruncated
            ? `Output Messages (first ${outputMessages.length.toLocaleString()} shown)`
            : "Output Messages"
        }
        messages={outputMessages}
        getRoleColor={getRoleColor}
        data-testid="output-messages"
        showEmptyMessage={false}
        separated={hasLeadingSection || inputMessages.length > 0}
      />
    </Stack>
  );
}
