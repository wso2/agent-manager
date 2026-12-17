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

import { Box, Chip, IconButton, Stack, Tab, Tabs, Tooltip, Typography } from "@wso2/oxygen-ui";
import type { LLMTokenUsage, Span } from "@agent-management-platform/types";
import {
  Brain,
  Check,
  Coins,
  Database,
  Filter,
  Package,
  PanelRightClose,
  Thermometer,
  X,
} from "@wso2/oxygen-ui-icons-react";
import { useMemo, useState } from "react";
import { FadeIn } from "@agent-management-platform/views";
import { AttributesSection } from "./spanDetails/AttributesSection";
import { AttributesTable } from "./spanDetails/AttributesTable";
import { Overview } from "./spanDetails/Overview";
import { StatusSection } from "./spanDetails/StatusSection";
import { ToolsSection } from "./spanDetails/ToolsSection";
import { getSpanMeta } from "./spanDetails/spanMeta";
import { extractActionReason } from "./spanDetails/statusMessage";
import { SpanKindBadge } from "./spanTree/SpanKindBadge";
import { fadeInSx } from "./spanTree/motion";
import { ScoreCards, type MonitorScore } from "./TraceScores";
import { TokenUsageCard } from "./TokenUsage";
import { formatSpanDuration } from "./spanTree/spanTree";

interface SpanDetailsPanelProps {
  span: Span | null;
  /**
   * The span's own tokens, from the span list, so the header always matches the
   * span's row in the tree; undefined when it reports none.
   */
  tokens?: LLMTokenUsage;
  /** The span's scores, shown under its name and tags. */
  scores?: MonitorScore[];
  /** Hides the panel, giving its width to the span tree; omit to offer no collapse. */
  onCollapse?: () => void;
}

/** The framework CrewAI agent spans report, whose token usage is the whole crew's. */
const CREWAI_FRAMEWORK = "crewai";

type TabId = "overview" | "tools" | "attributes" | "raw" | "status";

function StatusChip({ span }: { span: Span }) {
  const status = span.ampAttributes?.status;
  if (!status?.error) {
    return <Chip icon={<Check size={16} />} size="small" variant="outlined" color="success" label="Success" />;
  }
  const reason = status.message ? extractActionReason(status.message) : undefined;
  return (
    <Tooltip title={status.message || status.errorType || "Failed to execute the span"}>
      <Chip
        icon={<X size={16} />}
        size="small"
        variant="outlined"
        color="error"
        label={reason || status.errorType || "Failed"}
        sx={{ maxWidth: 320 }}
      />
    </Tooltip>
  );
}

/**
 * The selected span: a header with its kind, name, status, duration, tags, token usage
 * and scores, then tabs.
 */
export function SpanDetailsPanel({
  span,
  tokens,
  scores = [],
  onCollapse,
}: SpanDetailsPanelProps) {
  const [tab, setTab] = useState<TabId>("overview");
  const meta = useMemo(() => (span ? getSpanMeta(span) : {}), [span]);
  const hasTools = !!meta.tools?.length;
  const hasAttributes = !!span?.attributes && Object.keys(span.attributes).length > 0;
  const hasStatus = !!span?.ampAttributes?.status?.error;

  // The chosen tab carries over to the next span when that span has it, and falls
  // back to Overview, in this render, when it doesn't.
  const available =
    (tab === "tools" && hasTools) ||
    (tab === "attributes" && hasAttributes) ||
    (tab === "status" && hasStatus) ||
    tab === "overview" ||
    tab === "raw";
  const activeTab: TabId = available ? tab : "overview";

  if (!span) return null;

  // A CrewAI agent span carries the crew's usage, not its own: shown apart, as the crew's.
  const crewTokens = meta.framework === CREWAI_FRAMEWORK ? meta.tokenUsage : undefined;
  const model = meta.model && (meta.vendor ? `${meta.vendor}/${meta.model}` : meta.model);
  const chips = [
    model && { icon: <Brain size={16} />, label: model, title: "Model" },
    meta.framework && { icon: <Package size={16} />, label: meta.framework, title: "Framework" },
    meta.vectorDB && { icon: <Database size={16} />, label: meta.vectorDB, title: "Vector database" },
    meta.topK !== undefined && { icon: <Filter size={16} />, label: `Top ${meta.topK}`, title: "Top K results" },
    meta.temperature !== undefined && {
      icon: <Thermometer size={16} />,
      label: String(meta.temperature),
      title: "Temperature",
    },
    crewTokens && {
      icon: <Coins size={16} />,
      label: `Crew: ${crewTokens.totalTokens.toLocaleString()} tokens`,
      title: `The whole crew's tokens: ${crewTokens.inputTokens.toLocaleString()} input, ${crewTokens.outputTokens.toLocaleString()} output. Not counted as this span's own.`,
    },
  ].filter(Boolean) as { icon: React.ReactElement; label: string; title: string }[];

  return (
    <Stack sx={{ height: "100%", minHeight: 0 }}>
      <Stack spacing={1.5} sx={{ px: 2.5, pt: 2 }}>
        <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
          <SpanKindBadge kind={span.ampAttributes?.kind} />
          <Tooltip title={span.name} disableHoverListener={span.name.length < 40}>
            <Typography variant="h5" component="h2" noWrap sx={{ minWidth: 0, maxWidth: "100%" }}>
              {span.name}
            </Typography>
          </Tooltip>
          {span.source === "gateway" && <Chip size="small" variant="outlined" label="Gateway" />}
          <StatusChip span={span} />
          <Box sx={{ flexGrow: 1 }} />
          <Typography
            variant="body2"
            color="text.secondary"
            sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}
          >
            {formatSpanDuration(span.durationInNanos)}
          </Typography>
          {onCollapse && (
            <Tooltip title="Hide span details">
              <IconButton size="small" onClick={onCollapse} aria-label="Hide span details">
                <PanelRightClose size={18} />
              </IconButton>
            </Tooltip>
          )}
        </Stack>
        {chips.length > 0 && (
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
            {chips.map((c) => (
              <Tooltip key={c.title} title={c.title}>
                <Chip icon={c.icon} size="small" variant="outlined" label={c.label} />
              </Tooltip>
            ))}
          </Stack>
        )}
        {/* Token usage and scores share a row, each under its label, and wrap when narrow. */}
        {(tokens || scores.length > 0) && (
          <Stack direction="row" spacing={1.5} alignItems="flex-start" flexWrap="wrap" useFlexGap>
            {tokens && (
              <Stack spacing={0.75} sx={{ flexShrink: 0, maxWidth: "100%" }}>
                <Typography variant="caption" color="text.secondary">
                  Token usage
                </Typography>
                <TokenUsageCard usage={tokens} />
              </Stack>
            )}
            {scores.length > 0 && (
              <Box sx={{ flex: 1, minWidth: 240 }}>
                <ScoreCards label="Span scores" values={scores} />
              </Box>
            )}
          </Stack>
        )}
        <Tabs
          value={activeTab}
          onChange={(_e, v: TabId) => setTab(v)}
          variant="scrollable"
          scrollButtons="auto"
          aria-label="Span details"
          sx={{ borderBottom: 1, borderColor: "divider" }}
        >
          <Tab label="Overview" value="overview" />
          {hasTools && <Tab label="Tools" value="tools" />}
          {hasAttributes && <Tab label="Attributes" value="attributes" />}
          <Tab label="Raw" value="raw" />
          {hasStatus && <Tab label="Status" value="status" />}
        </Tabs>
      </Stack>
      {activeTab === "raw" ? (
        // Raw's editor scrolls itself, so its tab fills what is left and doesn't scroll.
        <Box
          key={`${span.spanId}-raw`}
          sx={{ flexGrow: 1, minHeight: 0, overflow: "hidden", px: 2.5, pb: 2, ...fadeInSx }}
        >
          <AttributesSection attributes={span as unknown as Record<string, unknown>} />
        </Box>
      ) : (
        <Box sx={{ flexGrow: 1, minHeight: 0, overflowY: "auto", px: 2.5 }}>
          <FadeIn key={`${span.spanId}-${activeTab}`}>
            {activeTab === "overview" && <Overview span={span} />}
            {activeTab === "tools" && <ToolsSection tools={meta.tools ?? []} />}
            {activeTab === "attributes" && span.attributes && (
              <AttributesTable attributes={span.attributes} />
            )}
            {activeTab === "status" && span.ampAttributes?.status && (
              <StatusSection status={span.ampAttributes.status} />
            )}
          </FadeIn>
        </Box>
      )}
    </Stack>
  );
}
