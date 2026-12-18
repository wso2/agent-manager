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

import { memo, useState, type ReactNode, type KeyboardEvent } from "react";
import {
  BaseEdge,
  getSmoothStepPath,
  Handle,
  Position,
  type Edge,
  type EdgeProps,
  type NodeProps,
} from "@xyflow/react";
import { Avatar, Box, Chip, IconButton, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Check, Copy, Cpu, IdCard, Plus, Sparkles, Wrench, X } from "@wso2/oxygen-ui-icons-react";
import { getAvatarInitials, SecondaryText } from "@agent-management-platform/views";
import type { AgentMapAvatar } from "./types";
import {
  AGENT_H,
  AGENT_W,
  RESOURCE_W,
  ROW_H,
  ROW_W,
  type AddNodeData,
  type AgentMapNode,
  type AgentNodeData,
  type BusEdgeData,
  type ColumnTitleNodeData,
  type GroupLabelNodeData,
  type InterfaceNodeData,
  type MoreNodeData,
  type ResourceNodeData,
  type SkillNodeData,
} from "./layout";

type Props<T extends AgentMapNode["type"]> = NodeProps<Extract<AgentMapNode, { type: T }>>;

/** A row in the side columns: same frame for interfaces, skills and the register prompt. */
/**
 * Props that make a Box or Stack act as a button: focusable, named, and activated by
 * Enter or Space as well as a click. Nothing when there's no action.
 */
export const asButton = (onClick: (() => void) | undefined, label?: string) =>
  onClick
    ? {
        onClick,
        role: "button",
        tabIndex: 0,
        "aria-label": label,
        onKeyDown: (event: KeyboardEvent) => {
          if (event.key === "Enter" || event.key === " ") {
            event.preventDefault();
            onClick();
          }
        },
      }
    : {};

function RowFrame({ children, dashed, onClick, ariaLabel }: {
  children: ReactNode;
  dashed?: boolean;
  onClick?: () => void;
  /** Names the row when it is a button (has `onClick`). */
  ariaLabel?: string;
}) {
  return (
    <Box
      {...asButton(onClick, ariaLabel)}
      sx={{
        width: ROW_W,
        height: ROW_H,
        boxSizing: "border-box",
        px: 1.5,
        display: "flex",
        alignItems: "center",
        gap: 1.5,
        borderRadius: "6px",
        border: 1,
        borderStyle: dashed ? "dashed" : "solid",
        borderColor: "divider",
        bgcolor: "background.paper",
        cursor: onClick ? "pointer" : "default",
        "&:hover": onClick ? { borderColor: "primary.main" } : undefined,
      }}
    >
      {children}
    </Box>
  );
}

/**
 * Copies an interface URL. A tick shows for a moment once it is on the clipboard; if the
 * clipboard is unavailable (e.g. an insecure origin) or the write is refused, it says so.
 */
export function CopyUrlButton({ url }: { url: string }) {
  const [result, setResult] = useState<"copied" | "failed" | null>(null);
  const show = (next: "copied" | "failed") => {
    setResult(next);
    setTimeout(() => setResult(null), next === "copied" ? 1500 : 3000);
  };
  const copy = async () => {
    try {
      if (!navigator.clipboard?.writeText) throw new Error("Clipboard unavailable");
      await navigator.clipboard.writeText(url);
      show("copied");
    } catch {
      show("failed");
    }
  };
  let title = "Copy URL";
  if (result === "copied") title = "Copied";
  if (result === "failed") title = "Couldn't copy. Select the URL and copy it instead.";
  return (
    <Tooltip title={title} open={result === "failed" ? true : undefined}>
      <IconButton
        size="small"
        className="nodrag nopan"
        // Says the copy failed to screen readers too, not only in the tooltip.
        aria-label={result === "failed" ? `Couldn't copy ${url}` : `Copy ${url}`}
        color={result === "failed" ? "error" : "default"}
        onClick={() => void copy()}
      >
        {result === "copied" && <Check size={14} />}
        {result === "failed" && <X size={14} />}
        {result === null && <Copy size={14} />}
      </IconButton>
    </Tooltip>
  );
}

export const InterfaceNode = memo(function InterfaceNode({ data }: Props<"interface">) {
  const { item } = data as InterfaceNodeData;
  return (
    <RowFrame>
      {item.binding && (
        <Chip size="small" label={item.binding} sx={{ minWidth: 96, flexShrink: 0 }} />
      )}
      <Tooltip title={item.url}>
        <Typography
          variant="body2"
          noWrap
          sx={{ fontFamily: "monospace", flex: 1, minWidth: 0 }}
        >
          {item.url}
        </Typography>
      </Tooltip>
      <CopyUrlButton url={item.url} />
      <Handle type="source" position={Position.Right} isConnectable={false} />
    </RowFrame>
  );
});

export const SkillNode = memo(function SkillNode({ data }: Props<"skill">) {
  const { item } = data as SkillNodeData;
  return (
    <RowFrame>
      <Handle type="target" position={Position.Left} isConnectable={false} />
      <Box sx={{ color: "primary.main", display: "flex", flexShrink: 0 }}>
        <Sparkles size={18} />
      </Box>
      <Typography variant="body2" noWrap sx={{ minWidth: 0 }}>
        {item.name}
      </Typography>
    </RowFrame>
  );
});

export const AgentNode = memo(function AgentNode({ data }: Props<"agent">) {
  const { agent, hasModelsOrTools } = data as AgentNodeData;
  return (
    <Box
      sx={{
        width: AGENT_W,
        height: AGENT_H,
        boxSizing: "border-box",
        borderRadius: 2,
        border: 1,
        borderColor: "primary.main",
        bgcolor: "background.paper",
        px: 2.5,
        pt: 2.5,
        position: "relative",
      }}
    >
      <Handle id="in" type="target" position={Position.Left} isConnectable={false} />
      <Handle id="out" type="source" position={Position.Right} isConnectable={false} />
      <Stack direction="row" spacing={2} alignItems="center">
        <Avatar
          sx={(theme) => ({
            width: 52,
            height: 52,
            fontWeight: 600,
            color: "primary.contrastText",
            background: `linear-gradient(135deg, ${theme.palette.primary.light}, ${theme.palette.primary.dark})`,
          })}
        >
          {getAvatarInitials(agent.name, { maxChars: 1, fallback: "?" })}
        </Avatar>
        <Box sx={{ minWidth: 0 }}>
          <Typography variant="subtitle1" noWrap sx={{ fontWeight: 600 }}>
            {agent.name}
          </Typography>
          {agent.subtitle && <SecondaryText noWrap>{agent.subtitle}</SecondaryText>}
          {agent.identityProviderName && (
            <Stack direction="row" spacing={0.5} alignItems="center" sx={{ color: "text.secondary", minWidth: 0 }}>
              <IdCard size={14} aria-hidden="true" />
              <Typography variant="caption" noWrap title={agent.identityProviderName}>
                {agent.identityProviderName}
              </Typography>
            </Stack>
          )}
        </Box>
      </Stack>
      {hasModelsOrTools && (
        <>
          {(["models", "tools"] as const).map((id, index) => (
            <Box
              key={id}
              sx={{
                position: "absolute",
                bottom: 8,
                left: index === 0 ? "25%" : "75%",
                transform: "translateX(-50%)",
              }}
            >
              <SecondaryText variant="caption">{id === "models" ? "Models" : "Tools"}</SecondaryText>
            </Box>
          ))}
          <Handle
            id="models"
            type="source"
            position={Position.Bottom}
            isConnectable={false}
            style={{ left: "25%" }}
            className="agent-map-diamond"
          />
          <Handle
            id="tools"
            type="source"
            position={Position.Bottom}
            isConnectable={false}
            style={{ left: "75%" }}
            className="agent-map-diamond"
          />
        </>
      )}
    </Box>
  );
});

const titleSx = { fontWeight: 600, letterSpacing: "0.08em", textTransform: "uppercase" } as const;

export const ColumnTitleNode = memo(function ColumnTitleNode({ data }: Props<"columnTitle">) {
  const { label, count } = data as ColumnTitleNodeData;
  return (
    <Typography variant="caption" color="text.secondary" sx={titleSx}>
      {label} · {count}
    </Typography>
  );
});

export const GroupLabelNode = memo(function GroupLabelNode({ data }: Props<"groupLabel">) {
  const { group, count } = data as GroupLabelNodeData;
  return (
    <Stack direction="row" spacing={1} alignItems="center" sx={{ color: "text.secondary" }}>
      {group === "models" ? <Cpu size={16} /> : <Wrench size={16} />}
      <Typography variant="caption" sx={titleSx}>
        {group === "models" ? "LLM providers" : "MCP servers"} · {count}
      </Typography>
    </Stack>
  );
});

/** An LLM provider's logo, or an initial (on its colour, if any) when there is none. */
export function ResourceAvatar({ item, size = 64 }: { item: AgentMapAvatar; size?: number }) {
  return (
    <Avatar
      className="agent-map-avatar"
      src={item.avatarSrc}
      alt={item.name}
      sx={{
        width: size,
        height: size,
        border: 1,
        borderColor: "divider",
        bgcolor: item.avatarSrc ? "common.white" : item.avatarColor ?? "background.default",
        color: item.avatarSrc || item.avatarColor ? "common.white" : "text.primary",
        fontWeight: 600,
        fontSize: Math.round(size * 0.34),
        "& img": { objectFit: "contain", p: size >= 48 ? 1.25 : 0.75 },
      }}
    >
      {getAvatarInitials(item.name, { maxChars: 1, fallback: "?" })}
    </Avatar>
  );
}

export const ResourceNode = memo(function ResourceNode({ data }: Props<"resource">) {
  const { item } = data as ResourceNodeData;
  const clickable = !!item.onClick;
  return (
    <Stack
      alignItems="center"
      spacing={1}
      {...asButton(item.onClick, `Open ${item.name}`)}
      sx={{
        width: RESOURCE_W,
        cursor: clickable ? "pointer" : "default",
        "&:hover .agent-map-avatar": clickable ? { borderColor: "primary.main" } : undefined,
      }}
    >
      <Handle type="target" position={Position.Top} isConnectable={false} />
      {item.avatars?.length ? (
        // Several logos overlapping, each named on hover.
        <Stack direction="row" sx={{ "& > *:not(:first-of-type)": { ml: -2 } }}>
          {item.avatars.map((avatar, i) => (
            <Tooltip key={`${avatar.name}-${i}`} title={avatar.name}>
              <Box aria-label={avatar.name} sx={{ borderRadius: "50%", zIndex: 10 - i }}>
                <ResourceAvatar item={avatar} />
              </Box>
            </Tooltip>
          ))}
        </Stack>
      ) : (
        <ResourceAvatar item={item} />
      )}
      <Box sx={{ textAlign: "center", width: "100%" }}>
        <Typography variant="body2" noWrap sx={{ fontWeight: 500 }}>
          {item.name}
        </Typography>
        {item.subtitle && (
          <SecondaryText variant="caption" noWrap component="div" title={item.subtitle}>
            {item.subtitle}
          </SecondaryText>
        )}
      </Box>
    </Stack>
  );
});

export const AddNode = memo(function AddNode({ data }: Props<"add">) {
  const { label, onClick, variant } = data as AddNodeData;
  if (variant === "row") {
    return (
      <RowFrame dashed onClick={onClick} ariaLabel={label}>
        <Box sx={{ color: "primary.main", display: "flex" }}>
          <Plus size={16} />
        </Box>
        <Typography variant="body2" color="primary.main">
          {label}
        </Typography>
        <Handle type="source" position={Position.Right} isConnectable={false} />
      </RowFrame>
    );
  }
  return (
    <Stack
      alignItems="center"
      spacing={1}
      {...asButton(onClick, label)}
      sx={{
        width: RESOURCE_W,
        cursor: "pointer",
        "&:hover .agent-map-add": { borderColor: "primary.main", color: "primary.main" },
      }}
    >
      <Handle type="target" position={Position.Top} isConnectable={false} />
      <Box
        className="agent-map-add"
        sx={{
          mt: 1,
          width: 48,
          height: 48,
          borderRadius: "50%",
          border: "1px dashed",
          borderColor: "text.secondary",
          color: "text.secondary",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
        }}
      >
        <Plus size={20} />
      </Box>
      <SecondaryText variant="caption">{label}</SecondaryText>
    </Stack>
  );
});

const MORE_LABELS = {
  interfaces: ["interface", "interfaces"],
  skills: ["skill", "skills"],
  models: ["LLM provider", "LLM providers"],
  tools: ["MCP server", "MCP servers"],
} as const;

/** "+N" for the items past the limit; opens the full list. */
export const MoreNode = memo(function MoreNode({ data }: Props<"more">) {
  const { kind, hidden, onClick, variant } = data as MoreNodeData;
  const noun = MORE_LABELS[kind][hidden === 1 ? 0 : 1];
  const label = `Show all ${MORE_LABELS[kind][1]} (${hidden} more ${noun})`;
  if (variant === "row") {
    const isSkills = kind === "skills";
    return (
      <RowFrame onClick={onClick} ariaLabel={label}>
        {isSkills && <Handle type="target" position={Position.Left} isConnectable={false} />}
        <Typography variant="body2" color="primary.main" sx={{ fontWeight: 500 }}>
          +{hidden} more
        </Typography>
        {!isSkills && <Handle type="source" position={Position.Right} isConnectable={false} />}
      </RowFrame>
    );
  }
  return (
    <Stack
      alignItems="center"
      spacing={1}
      {...asButton(onClick, label)}
      sx={{
        width: RESOURCE_W,
        cursor: "pointer",
        "&:hover .agent-map-more": { borderColor: "primary.main" },
      }}
    >
      <Handle type="target" position={Position.Top} isConnectable={false} />
      <Box
        className="agent-map-more"
        sx={{
          width: 64,
          height: 64,
          borderRadius: "50%",
          border: 1,
          borderColor: "divider",
          bgcolor: "background.default",
          color: "primary.main",
          fontWeight: 600,
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
        }}
      >
        +{hidden}
      </Box>
      <SecondaryText variant="caption">more</SecondaryText>
    </Stack>
  );
});

/**
 * A step edge that turns at a fixed height (`data.busY`) rather than halfway down, so all the
 * wires in a group share one horizontal line just above the items, below the group's title.
 */
export const BusEdge = memo(function BusEdge({
  sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, data, style,
}: EdgeProps<Edge<BusEdgeData, "bus">>) {
  const [path] = getSmoothStepPath({
    sourceX,
    sourceY,
    targetX,
    targetY,
    sourcePosition,
    targetPosition,
    centerY: data?.busY,
    borderRadius: 8,
  });
  return <BaseEdge path={path} style={style} />;
});

export const agentMapEdgeTypes = { bus: BusEdge };

export const agentMapNodeTypes = {
  interface: InterfaceNode,
  skill: SkillNode,
  agent: AgentNode,
  groupLabel: GroupLabelNode,
  columnTitle: ColumnTitleNode,
  resource: ResourceNode,
  add: AddNode,
  more: MoreNode,
};

