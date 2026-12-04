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

import type { ReactNode } from "react";
import { Box, Chip, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { Cpu, Network, Sparkles, Wrench } from "@wso2/oxygen-ui-icons-react";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  SecondaryText,
} from "@agent-management-platform/views";
import { asButton, CopyUrlButton, ResourceAvatar } from "./nodes";
import type { AgentMapData, AgentMapListKind, AgentMapResource } from "./types";

const TITLES: Record<AgentMapListKind, string> = {
  interfaces: "Interfaces",
  skills: "Skills",
  models: "LLM providers",
  gatewayModels: "Models",
  tools: "MCP servers",
};

const ICONS: Record<AgentMapListKind, ReactNode> = {
  interfaces: <Network size={18} />,
  skills: <Sparkles size={18} />,
  models: <Network size={18} />,
  gatewayModels: <Cpu size={18} />,
  tools: <Wrench size={18} />,
};

interface AgentMapListDrawerProps {
  /** The list to show; the drawer is closed when it is null. */
  kind: AgentMapListKind | null;
  data: AgentMapData;
  onClose: () => void;
}

function Row({ children, onClick, ariaLabel }: {
  children: ReactNode;
  onClick?: () => void;
  ariaLabel?: string;
}) {
  return (
    <Stack
      direction="row"
      alignItems="center"
      spacing={1.5}
      {...asButton(onClick, ariaLabel)}
      sx={{
        py: 1.25,
        px: 1,
        borderRadius: 1,
        cursor: onClick ? "pointer" : "default",
        "&:hover": onClick ? { bgcolor: "action.hover" } : undefined,
      }}
    >
      {children}
    </Stack>
  );
}

/** Every item of one of the map's lists, for when the map shows only the first few. */
export function AgentMapListDrawer({ kind, data, onClose }: AgentMapListDrawerProps) {
  const open = (resource: AgentMapResource) => {
    onClose();
    resource.onClick?.();
  };

  let rows: ReactNode[] = [];
  if (kind === "interfaces") {
    rows = (data.interfaces ?? []).map((item, index) => (
      <Row key={`${item.id ?? item.url}:${index}`}>
        {item.binding && <Chip size="small" label={item.binding} sx={{ minWidth: 96 }} />}
        <Typography variant="body2" sx={{ fontFamily: "monospace", flex: 1, wordBreak: "break-all" }}>
          {item.url}
        </Typography>
        <CopyUrlButton url={item.url} />
      </Row>
    ));
  } else if (kind === "skills") {
    rows = (data.skills ?? []).map((item, index) => (
      <Row key={`${item.id ?? item.name}:${index}`}>
        <Box sx={{ color: "primary.main", display: "flex" }}>
          <Sparkles size={18} />
        </Box>
        <Typography variant="body2">{item.name}</Typography>
      </Row>
    ));
  } else if (kind === "models" || kind === "gatewayModels" || kind === "tools") {
    const lists = {
      models: data.models,
      gatewayModels: data.gatewayModels,
      tools: data.mcpServers,
    };
    const items = lists[kind] ?? [];
    rows = items.map((item) => (
      <Row
        key={item.id}
        onClick={item.onClick ? () => open(item) : undefined}
        ariaLabel={`Open ${item.name}`}
      >
        <ResourceAvatar item={item} size={36} />
        <Box sx={{ minWidth: 0 }}>
          <Typography variant="body2" noWrap sx={{ fontWeight: 500 }}>
            {item.name}
          </Typography>
          {item.subtitle && <SecondaryText variant="caption">{item.subtitle}</SecondaryText>}
        </Box>
      </Row>
    ));
  }

  return (
    <DrawerWrapper open={kind !== null} onClose={onClose} minWidth={420} maxWidth={520}>
      {kind && (
        <>
          <DrawerHeader
            icon={ICONS[kind]}
            title={`${TITLES[kind]} · ${rows.length}`}
            onClose={onClose}
          />
          <DrawerContent>
            <Stack divider={<Divider flexItem />}>{rows}</Stack>
          </DrawerContent>
        </>
      )}
    </DrawerWrapper>
  );
}
