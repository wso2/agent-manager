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

import { Box, Tooltip } from "@wso2/oxygen-ui";
import {
  ArrowUpDown,
  Bot,
  Brain,
  CircleQuestionMark,
  ClipboardCheck,
  Layers,
  Link,
  Search,
  Wrench,
  type LucideIcon,
} from "@wso2/oxygen-ui-icons-react";

type PaletteKey = "primary" | "secondary" | "success" | "warning" | "info";

const KIND_COLOR: Record<string, PaletteKey> = {
  llm: "primary",
  agent: "warning",
  tool: "info",
  retriever: "info",
  embedding: "success",
  rerank: "success",
};

const KIND_ICON: Record<string, LucideIcon> = {
  llm: Brain,
  agent: Bot,
  tool: Wrench,
  retriever: Search,
  embedding: Layers,
  rerank: ArrowUpDown,
  crewaitask: ClipboardCheck,
  chain: Link,
};

/** The kind's palette colour, also used for its bar in the timeline. */
export function spanKindColor(kind?: string): PaletteKey {
  return KIND_COLOR[kind ?? ""] ?? "secondary";
}

/**
 * The kind's colour as a theme token. Tokens resolve to the CSS variable of the
 * active colour scheme; theme.palette values in code are the light scheme's.
 */
export function spanKindColorToken(kind?: string, failed = false): string {
  const key = failed ? "error" : spanKindColor(kind);
  return key === "secondary" ? "text.secondary" : `${key}.main`;
}

const KIND_LABEL: Record<string, string> = {
  llm: "LLM",
  crewaitask: "Task",
};

export function spanKindLabel(kind?: string): string {
  if (!kind) return "Span";
  return KIND_LABEL[kind] ?? kind.charAt(0).toUpperCase() + kind.slice(1);
}

export function spanKindIcon(kind?: string): LucideIcon {
  return KIND_ICON[kind ?? ""] ?? CircleQuestionMark;
}

const badgeSx = (kind?: string) =>
  ({
    flexShrink: 0,
    display: "inline-flex",
    alignItems: "center",
    justifyContent: "center",
    gap: 0.5,
    borderRadius: 0.5,
    color: spanKindColorToken(kind),
    // A tint of the text colour, so it follows the colour scheme too.
    bgcolor: "color-mix(in srgb, currentColor 14%, transparent)",
  }) as const;

/**
 * The span's kind, coloured per kind: an icon and its name (LLM, Agent, Chain…),
 * or with `iconOnly` just the icon in its coloured box, named on hover.
 */
export function SpanKindBadge({
  kind,
  iconOnly = false,
}: {
  kind?: string;
  iconOnly?: boolean;
}) {
  const Icon = spanKindIcon(kind);
  const label = spanKindLabel(kind);
  if (iconOnly) {
    return (
      <Tooltip title={label}>
        <Box
          component="span"
          role="img"
          aria-label={label}
          sx={{ ...badgeSx(kind), width: 24, height: 24 }}
        >
          <Icon size={14} aria-hidden />
        </Box>
      </Tooltip>
    );
  }
  return (
    <Box
      component="span"
      sx={{
        ...badgeSx(kind),
        px: 0.75,
        py: 0.125,
        fontSize: "0.6875rem",
        fontWeight: 600,
        letterSpacing: "0.04em",
        lineHeight: 1.6,
        textTransform: "uppercase",
      }}
    >
      <Icon size={12} aria-hidden />
      {label}
    </Box>
  );
}
