/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { JSONView, MarkdownView } from "@agent-management-platform/views";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Box,
  Card,
  Divider,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown } from "@wso2/oxygen-ui-icons-react";
import type { PromptMessage, Span } from "@agent-management-platform/types";
import { useMemo } from "react";
import { getSpanMeta } from "./spanMeta";

interface OverviewProps {
  span: Span;
}

type Message = Partial<PromptMessage>;

/**
 * Parses JSON strings, including JSON objects and arrays nested inside them, and
 * pretty-prints the result. A nested string that is not an object or array stays as
 * it is, so "9007199254740993" is not read as a number and rounded.
 */
export function formattedMessage(message: string): string {
  const parse = (value: unknown): unknown => {
    if (typeof value === "string") {
      try {
        const inner: unknown = JSON.parse(value);
        // Objects, arrays and strings that hold JSON in turn; a number or other
        // scalar keeps the text it was written as.
        return (inner !== null && typeof inner === "object") || typeof inner === "string"
          ? parse(inner)
          : value;
      } catch {
        return value;
      }
    }
    if (Array.isArray(value)) return value.map(parse);
    if (value !== null && typeof value === "object") {
      return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, parse(v)]));
    }
    return value;
  };
  const parsed = parse(message);
  return typeof parsed === "string" ? parsed : JSON.stringify(parsed, null, 2);
}

function toMessages(value: PromptMessage[] | string[] | string | undefined): Message[] {
  if (!value) return [];
  if (typeof value === "string") return [{ content: value }];
  if (value.length > 0 && typeof value[0] === "string") {
    return (value as string[]).map((content) => ({ content }));
  }
  return value as PromptMessage[];
}

const ROLE_COLOR: Record<string, string> = {
  user: "primary.main",
  assistant: "success.main",
  tool: "info.main",
  system: "text.secondary",
};

function roleLabel(role: string | undefined, fallback: string): string {
  if (!role || role === "unknown") return fallback;
  return role.charAt(0).toUpperCase() + role.slice(1);
}

function MessageCard({ message, fallbackLabel }: { message: Message; fallbackLabel: string }) {
  // "unknown" reads as no role in the label, but its content is still a message's,
  // shown as written, like any other role's.
  const role = message.role && message.role !== "unknown" ? message.role : undefined;
  const isChatMessage = !!message.role;
  return (
    <Card variant="outlined" data-testid="message-card">
      <Typography
        variant="subtitle2"
        sx={{ px: 2, py: 1.25, color: ROLE_COLOR[role ?? ""] ?? "text.secondary" }}
      >
        {roleLabel(role, fallbackLabel)}
      </Typography>
      <Divider />
      <Stack spacing={1.5} sx={{ px: 2, py: 1.5 }}>
        {message.content &&
          (isChatMessage ? (
            <MarkdownView content={message.content} />
          ) : (
            <JSONView json={formattedMessage(message.content)} />
          ))}
        {message.toolCalls?.map((call, i) => (
          <Box
            key={call.id ?? i}
            sx={{ border: 1, borderColor: "divider", borderRadius: 1, px: 1.5, py: 1 }}
          >
            <Typography variant="caption" sx={{ fontWeight: 600 }}>
              Tool call: {call.name}
            </Typography>
            {call.arguments && (
              <Typography
                variant="caption"
                component="pre"
                sx={{
                  m: 0,
                  mt: 0.5,
                  fontFamily: "monospace",
                  whiteSpace: "pre-wrap",
                  wordBreak: "break-word",
                }}
              >
                {formattedMessage(call.arguments)}
              </Typography>
            )}
          </Box>
        ))}
      </Stack>
    </Card>
  );
}

function SectionLabel({ children }: { children: React.ReactNode }) {
  return (
    <Typography variant="overline" color="text.secondary" component="h3" sx={{ lineHeight: 2 }}>
      {children}
    </Typography>
  );
}

/** Label and value rows, for the run metadata. */
function MetaRows({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <Box
      component="dl"
      sx={{
        m: 0,
        display: "grid",
        gridTemplateColumns: "minmax(120px, max-content) 1fr",
        columnGap: 2,
        rowGap: 1,
      }}
    >
      {rows.map(([label, value]) => (
        <Box key={label} sx={{ display: "contents" }}>
          <Typography component="dt" variant="body2" color="text.secondary">
            {label}
          </Typography>
          <Typography component="dd" variant="body2" sx={{ m: 0, wordBreak: "break-word" }}>
            {value}
          </Typography>
        </Box>
      ))}
    </Box>
  );
}

/** A span's messages, then its system prompt and run metadata, folded away. */
export function Overview({ span }: OverviewProps) {
  const meta = useMemo(() => getSpanMeta(span), [span]);
  const { input, output } = span.ampAttributes ?? {};

  const inputMessages = useMemo(() => toMessages(input), [input]);
  const outputMessages = useMemo(() => toMessages(output), [output]);
  // System messages are context, not conversation: they go with the system prompt.
  const systemMessages = inputMessages.filter((m) => m.role === "system");
  const conversation = inputMessages.filter((m) => m.role !== "system");

  const metaRows = useMemo(() => {
    const rows: [string, React.ReactNode][] = [];
    if (meta.name) rows.push(["Name", meta.name]);
    if (meta.description) rows.push(["Description", meta.description]);
    if (meta.model) rows.push(["Model", meta.vendor ? `${meta.vendor}/${meta.model}` : meta.model]);
    if (meta.framework) rows.push(["Framework", meta.framework]);
    if (meta.temperature !== undefined) rows.push(["Temperature", meta.temperature]);
    if (meta.vectorDB) rows.push(["Vector database", meta.vectorDB]);
    if (meta.collection) rows.push(["Collection", meta.collection]);
    if (meta.topK !== undefined) rows.push(["Top K", meta.topK]);
    if (meta.tokenUsage) {
      rows.push([
        "Tokens",
        `${meta.tokenUsage.totalTokens} (${meta.tokenUsage.inputTokens} in, ${meta.tokenUsage.outputTokens} out)`,
      ]);
    }
    rows.push(["Started", new Date(span.startTime).toLocaleString()]);
    rows.push([
      "Span ID",
      <Box key="span-id" component="span" sx={{ fontFamily: "monospace" }}>
        {span.spanId}
      </Box>,
    ]);
    return rows;
  }, [meta, span.startTime, span.spanId]);

  const systemPrompt = meta.systemPrompt;
  const hasMessages = conversation.length > 0 || outputMessages.length > 0;

  return (
    <Stack spacing={2.5} sx={{ py: 2 }}>
      <Stack spacing={1.5}>
        <SectionLabel>Messages</SectionLabel>
        {hasMessages ? (
          <>
            {conversation.map((m, i) => (
              <MessageCard key={`in-${i}`} message={m} fallbackLabel="Input" />
            ))}
            {outputMessages.map((m, i) => (
              <MessageCard key={`out-${i}`} message={m} fallbackLabel="Output" />
            ))}
          </>
        ) : (
          <Typography variant="body2" color="text.secondary">
            {systemMessages.length > 0
              ? "This span's only input is system messages, under System prompt & run metadata below."
              : "This span recorded no input or output."}
          </Typography>
        )}
      </Stack>

      <Box>
        <Accordion
          disableGutters
          elevation={0}
          variant="outlined"
          sx={{ "&:before": { display: "none" } }}
        >
          <AccordionSummary expandIcon={<ChevronDown size={18} />}>
            <Typography variant="subtitle2">
              {systemPrompt || systemMessages.length > 0
                ? "System prompt & run metadata"
                : "Run metadata"}
            </Typography>
          </AccordionSummary>
          <AccordionDetails>
            <Stack spacing={2}>
              {systemPrompt && (
                <Box>
                  <Typography variant="body2" color="text.secondary" sx={{ mb: 0.5 }}>
                    System prompt
                  </Typography>
                  <Typography
                    variant="body2"
                    sx={{ whiteSpace: "pre-wrap", wordBreak: "break-word" }}
                  >
                    {formattedMessage(systemPrompt)}
                  </Typography>
                </Box>
              )}
              {systemMessages.map((m, i) => (
                <MessageCard key={`sys-${i}`} message={m} fallbackLabel="System" />
              ))}
              <MetaRows rows={metaRows} />
            </Stack>
          </AccordionDetails>
        </Accordion>
      </Box>
    </Stack>
  );
}
