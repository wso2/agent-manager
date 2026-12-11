/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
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

import React, { useMemo } from "react";
import { useParams } from "react-router-dom";
import { Box, Card, CardContent, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import {
  Braces,
  ChartColumn,
  CircleHelp,
  Link,
  MessageSquare,
  Network,
} from "@wso2/oxygen-ui-icons-react";
import { useListAgents } from "@agent-management-platform/api-client";
import { isExternalAgent } from "@agent-management-platform/views";

type TypeKey = "chat" | "custom" | "a2a" | "external" | "other";

interface TypeRow {
  key: TypeKey;
  label: string;
  icon: React.ReactNode;
}

// The platform agent sub types, then external agents. "Other" (a platform agent
// with no known sub type) shows only when there is one.
const TYPE_ROWS: TypeRow[] = [
  { key: "chat", label: "Chat", icon: <MessageSquare size={16} /> },
  { key: "custom", label: "Custom API", icon: <Braces size={16} /> },
  { key: "a2a", label: "A2A", icon: <Network size={16} /> },
  { key: "external", label: "External", icon: <Link size={16} /> },
  { key: "other", label: "Other", icon: <CircleHelp size={16} /> },
];

// Every line, the heading and the total included, puts its icon (or an empty slot) in
// this column, so labels and counts line up down the card.
const ICON_SLOT_PX = 32;
const countSx = { fontVariantNumeric: "tabular-nums", textAlign: "right" } as const;

/** The icon column's cell: framed for a type's icon, plain for the heading, empty for the total. */
function IconSlot({ framed = false, children }: { framed?: boolean; children?: React.ReactNode }) {
  return (
    <Box
      sx={{
        width: ICON_SLOT_PX,
        height: framed ? ICON_SLOT_PX : undefined,
        flexShrink: 0,
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        color: "text.secondary",
        ...(framed && { border: 1, borderColor: "divider", borderRadius: 1 }),
      }}
    >
      {children}
    </Box>
  );
}

function typeKeyOf(agent: { agentType?: { type?: string; subType?: string } }): TypeKey {
  if (isExternalAgent(agent)) return "external";
  switch (agent.agentType?.subType) {
    case "chat-api":
      return "chat";
    case "custom-api":
      return "custom";
    case "a2a-agent":
      return "a2a";
    default:
      return "other";
  }
}

function TypeLine({ row, value }: { row: TypeRow; value: number }) {
  return (
    <Stack direction="row" alignItems="center" spacing={1.5} sx={{ py: 1 }}>
      <IconSlot framed>{row.icon}</IconSlot>
      <Typography variant="body2" sx={{ flex: 1, minWidth: 0 }} noWrap>
        {row.label}
      </Typography>
      <Typography variant="body2" fontWeight={600} sx={countSx}>
        {value}
      </Typography>
    </Stack>
  );
}

/** How many of the project's agents are of each type, and the total. */
export function AgentTypeSummary() {
  const { orgId, projectId } = useParams<{
    orgId: string;
    projectId: string;
  }>();
  const { data } = useListAgents({ orgName: orgId, projName: projectId });
  const counts = useMemo(() => {
    const result: Record<TypeKey, number> = { chat: 0, custom: 0, a2a: 0, external: 0, other: 0 };
    for (const agent of data?.agents ?? []) result[typeKeyOf(agent)] += 1;
    return result;
  }, [data]);
  const total = data?.agents?.length ?? 0;
  const rows = TYPE_ROWS.filter((row) => row.key !== "other" || counts.other > 0);

  return (
    <Card variant="outlined" sx={{ minWidth: 300, flexGrow: 1 }}>
      <CardContent>
        <Stack direction="row" alignItems="center" spacing={1.5} sx={{ mb: 1 }}>
          <IconSlot>
            <ChartColumn size={20} />
          </IconSlot>
          <Typography variant="h6">Agent types</Typography>
        </Stack>
        {rows.map((row, i) => (
          <React.Fragment key={row.key}>
            {i > 0 && <Divider />}
            <TypeLine row={row} value={counts[row.key]} />
          </React.Fragment>
        ))}
        <Divider />
        <Stack direction="row" alignItems="center" spacing={1.5} sx={{ pt: 1.5 }}>
          <IconSlot />
          <Typography variant="body2" fontWeight={700} sx={{ flex: 1, minWidth: 0 }}>
            Total
          </Typography>
          <Typography variant="body2" fontWeight={700} sx={countSx}>
            {total}
          </Typography>
        </Stack>
      </CardContent>
    </Card>
  );
}
