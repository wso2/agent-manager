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

import { Position, type Edge, type Node } from "@xyflow/react";
import type {
  AgentMapAddActions,
  AgentMapAgent,
  AgentMapData,
  AgentMapInterface,
  AgentMapListKind,
  AgentMapResource,
  AgentMapSkill,
} from "./types";

// Sizes the node components render at; the layout and the nodes share them.
export const ROW_W = 340;
export const ROW_H = 48;
const ROW_GAP = 12;
export const AGENT_W = 340;
export const AGENT_H = 124;
const COLUMN_GAP = 220;
export const RESOURCE_W = 128;
const RESOURCE_GAP = 16;
/** Space between the LLM providers group (left of the agent's centre) and the MCP servers. */
const GROUP_GAP = 160;
/** The LLM rows end this far left of the wire coming down from the LLMs connector. */
const TRUNK_MARGIN = 32;
/** A resource node's height: avatar, name and an optional subtitle. */
const RESOURCE_H = 112;
/** Space between the LLM providers' items and the Models row's title below them. */
const ROW_SPACING = 48;
/** Space between the lowest column or the agent, and the resource groups below. */
const BOTTOM_OFFSET = 130;
/** Group title, then the dashed bus line, then the items: title → bus → items, top to bottom. */
const LABEL_TO_ITEMS = 100;
const BUS_ABOVE_ITEMS = 36;
/** The MCP servers title starts this far right of the wire coming down from Tools. */
const TOOLS_TITLE_MARGIN = 24;
/** Column titles ("INTERFACES · 5") sit this far above the first row. */
const TITLE_ABOVE_COLUMN = 44;
/** Items shown per list before the rest fold into a "+N" node. */
export const DEFAULT_MAX_VISIBLE = 5;

/** `models` is the LLM providers; `gatewayModels` the Models. Both hang off the LLMs connector. */
export type AgentMapGroup = "models" | "gatewayModels" | "tools";

/** The agent handle each group is wired from. */
const GROUP_HANDLE: Record<AgentMapGroup, "models" | "tools"> = {
  models: "models",
  gatewayModels: "models",
  tools: "tools",
};

export type InterfaceNodeData = { item: AgentMapInterface };
export type SkillNodeData = { item: AgentMapSkill };
export type AgentNodeData = { agent: AgentMapAgent; hasModelsOrTools: boolean };
export type GroupLabelNodeData = { group: AgentMapGroup; count: number };
export type ColumnTitleNodeData = { label: string; count: number };
/** Bus edges turn at `busY`, so every wire in a group runs along one line above its items. */
export type BusEdgeData = { busY: number };
export type ResourceNodeData = { item: AgentMapResource };
export type AddNodeData = { label: string; onClick: () => void; variant: "circle" | "row" };
/** The items past the limit, folded into one node that opens the full list. */
export type MoreNodeData = {
  kind: AgentMapListKind;
  hidden: number;
  onClick: () => void;
  variant: "circle" | "row";
};

export type AgentMapNode =
  | Node<InterfaceNodeData, "interface">
  | Node<SkillNodeData, "skill">
  | Node<AgentNodeData, "agent">
  | Node<GroupLabelNodeData, "groupLabel">
  | Node<ColumnTitleNodeData, "columnTitle">
  | Node<ResourceNodeData, "resource">
  | Node<AddNodeData, "add">
  | Node<MoreNodeData, "more">;

export interface AgentMapLayoutOptions {
  /** Items shown per list; the rest fold into a "+N" node. Defaults to 5. */
  maxVisible?: number;
  /** Opens the full list of a kind; without it nothing folds and every item is drawn. */
  onShowAll?: (kind: AgentMapListKind) => void;
}

export const AGENT_ID = "agent";

const columnHeight = (rows: number) => (rows > 0 ? rows * ROW_H + (rows - 1) * ROW_GAP : 0);
const groupWidth = (items: number) =>
  items > 0 ? items * RESOURCE_W + (items - 1) * RESOURCE_GAP : 0;

const DASHED = { strokeDasharray: "5 5" };

/** The items to draw and how many fold into the "+N" node (0: none, no node). */
function fold<T>(items: T[], max: number, canShowAll: boolean) {
  if (!canShowAll || items.length <= max) return { shown: items, hidden: 0 };
  return { shown: items.slice(0, max), hidden: items.length - max };
}

/**
 * Lays out the map: interfaces in a column on the left feeding the agent, skills in a column
 * on the right, and below it the LLM providers and Models (left of the agent's centre, both
 * under the LLMs connector) and the MCP servers (right of it, under Tools). Each list shows at
 * most `maxVisible` items and folds the rest into a "+N" node. Positions are fixed and derived
 * from the data alone, so the same data always draws the same map.
 */
export function buildAgentMapLayout(
  data: AgentMapData,
  actions: AgentMapAddActions = {},
  options: AgentMapLayoutOptions = {},
): { nodes: AgentMapNode[]; edges: Edge[] } {
  const max = Math.max(1, options.maxVisible ?? DEFAULT_MAX_VISIBLE);
  const showAll = options.onShowAll;
  const interfaces = data.interfaces ?? [];
  const skills = data.skills ?? [];
  const models = data.models ?? [];
  const gatewayModels = data.gatewayModels ?? [];
  const mcpServers = data.mcpServers ?? [];
  const left = fold(interfaces, max, !!showAll);
  const right = fold(skills, max, !!showAll);
  // The interface "add" row: in the interfaces' place when there are none, else after them.
  const showAddInterface = !!actions.onAddInterface;
  const leftRows = left.shown.length + (left.hidden ? 1 : 0) + (showAddInterface ? 1 : 0);
  const rightRows = right.shown.length + (right.hidden ? 1 : 0);

  const nodes: AgentMapNode[] = [];
  const edges: Edge[] = [];
  const moreNode = (
    id: string,
    kind: AgentMapListKind,
    hidden: number,
    x: number,
    y: number,
    variant: "circle" | "row",
  ) => {
    nodes.push({
      id,
      type: "more",
      position: { x, y },
      data: { kind, hidden, onClick: () => showAll?.(kind), variant },
    });
  };

  const agentX = ROW_W + COLUMN_GAP;
  const skillsX = agentX + AGENT_W + COLUMN_GAP;
  const middleY = Math.max(columnHeight(leftRows), columnHeight(rightRows), AGENT_H) / 2;
  const agentY = middleY - AGENT_H / 2;

  const modelsFold = fold(models, max, !!showAll);
  const gatewayModelsFold = fold(gatewayModels, max, !!showAll);
  const toolsFold = fold(mcpServers, max, !!showAll);
  const groupCount = (shown: unknown[], hidden: number, onAdd?: () => void) =>
    shown.length + (hidden ? 1 : 0) + (onAdd ? 1 : 0);
  const modelItems = groupCount(modelsFold.shown, modelsFold.hidden, actions.onAddModel);
  const gatewayModelItems = groupCount(
    gatewayModelsFold.shown,
    gatewayModelsFold.hidden,
    actions.onAddGatewayModel,
  );
  const toolItems = groupCount(toolsFold.shown, toolsFold.hidden, actions.onAddMcpServer);

  nodes.push({
    id: AGENT_ID,
    type: "agent",
    position: { x: agentX, y: agentY },
    data: { agent: data.agent, hasModelsOrTools: modelItems + gatewayModelItems + toolItems > 0 },
  });

  // Left column: interfaces → agent.
  const leftTop = middleY - columnHeight(leftRows) / 2;
  const rowY = (top: number, index: number) => top + index * (ROW_H + ROW_GAP);
  if (interfaces.length > 0) {
    nodes.push({
      id: "title:interfaces",
      type: "columnTitle",
      position: { x: 0, y: leftTop - TITLE_ABOVE_COLUMN },
      data: { label: "Interfaces", count: interfaces.length },
    });
  }
  left.shown.forEach((item, index) => {
    const id = `interface:${item.id ?? item.url}:${index}`;
    nodes.push({ id, type: "interface", position: { x: 0, y: rowY(leftTop, index) }, data: { item } });
    edges.push({ id: `e:${id}`, source: id, target: AGENT_ID, targetHandle: "in" });
  });
  if (left.hidden) {
    const id = "interfaces:more";
    moreNode(id, "interfaces", left.hidden, 0, rowY(leftTop, left.shown.length), "row");
    edges.push({ id: `e:${id}`, source: id, target: AGENT_ID, targetHandle: "in" });
  }
  if (showAddInterface && actions.onAddInterface) {
    const id = interfaces.length === 0 ? "interface:register" : "interface:add";
    const label = actions.addInterfaceLabel
      ?? (interfaces.length === 0 ? "Register agent card URL" : "Add interface");
    nodes.push({
      id,
      type: "add",
      position: { x: 0, y: rowY(leftTop, left.shown.length + (left.hidden ? 1 : 0)) },
      data: { label, onClick: actions.onAddInterface, variant: "row" },
    });
    edges.push({ id: `e:${id}`, source: id, target: AGENT_ID, targetHandle: "in", style: DASHED });
  }

  // Right column: agent → skills.
  const rightTop = middleY - columnHeight(rightRows) / 2;
  if (skills.length > 0) {
    nodes.push({
      id: "title:skills",
      type: "columnTitle",
      position: { x: skillsX, y: rightTop - TITLE_ABOVE_COLUMN },
      data: { label: "Skills", count: skills.length },
    });
  }
  right.shown.forEach((item, index) => {
    const id = `skill:${item.id ?? item.name}:${index}`;
    nodes.push({ id, type: "skill", position: { x: skillsX, y: rowY(rightTop, index) }, data: { item } });
    edges.push({ id: `e:${id}`, source: AGENT_ID, sourceHandle: "out", target: id });
  });
  if (right.hidden) {
    const id = "skills:more";
    moreNode(id, "skills", right.hidden, skillsX, rowY(rightTop, right.shown.length), "row");
    edges.push({ id: `e:${id}`, source: AGENT_ID, sourceHandle: "out", target: id });
  }

  // Below: LLM providers then Models end left of the agent's centre and MCP servers start right
  // of it, so the bus lines from the two connectors never share a stretch however many items
  // any group has.
  const columnsBottom = Math.max(
    leftTop + columnHeight(leftRows),
    rightTop + columnHeight(rightRows),
    agentY + AGENT_H,
  );
  type Row = { labelY: number; itemsY: number; busY: number };
  const row = (labelY: number): Row => {
    const itemsY = labelY + LABEL_TO_ITEMS;
    return { labelY, itemsY, busY: itemsY - BUS_ABOVE_ITEMS };
  };
  const firstRow = row(columnsBottom + BOTTOM_OFFSET);
  // The Models get a row of their own under the LLM providers, with a bus line parallel to theirs.
  const modelsRow = row(firstRow.itemsY + RESOURCE_H + ROW_SPACING);
  const agentCenterX = agentX + AGENT_W / 2;

  const addGroup = (
    group: AgentMapGroup,
    groupX: number,
    { shown, hidden }: { shown: AgentMapResource[]; hidden: number },
    total: number,
    onAdd: (() => void) | undefined,
    { labelY, itemsY, busY }: Row = firstRow,
  ) => {
    if (groupCount(shown, hidden, onAdd) === 0) return;
    // The wire from Tools comes straight down at its handle; the MCP servers title starts to
    // the right of it so the wire never runs through the title.
    const toolsHandleX = agentX + AGENT_W * 0.75;
    const labelX = group === "tools" ? Math.max(groupX, toolsHandleX + TOOLS_TITLE_MARGIN) : groupX;
    nodes.push({
      id: `label:${group}`,
      type: "groupLabel",
      position: { x: labelX, y: labelY },
      data: { group, count: total },
    });
    const wire = (target: string) =>
      edges.push({
        id: `e:${target}`,
        source: AGENT_ID,
        sourceHandle: GROUP_HANDLE[group],
        target,
        type: "bus",
        data: { busY } satisfies BusEdgeData,
        style: DASHED,
      });
    const slotX = (index: number) => groupX + index * (RESOURCE_W + RESOURCE_GAP);
    shown.forEach((item, index) => {
      // The index keeps ids unique even if two items share (or lack) an id.
      const id = `${group}:${item.id}:${index}`;
      nodes.push({ id, type: "resource", position: { x: slotX(index), y: itemsY }, data: { item } });
      wire(id);
    });
    let next = shown.length;
    if (hidden) {
      const id = `${group}:more`;
      moreNode(id, group, hidden, slotX(next), itemsY, "circle");
      wire(id);
      next += 1;
    }
    if (onAdd) {
      const id = `${group}:add`;
      nodes.push({
        id,
        type: "add",
        position: { x: slotX(next), y: itemsY },
        data: { label: "Add", onClick: onAdd, variant: "circle" },
      });
      wire(id);
    }
  };
  // Both LLM rows end left of the LLMs connector, so the wire down to the Models row passes
  // to the right of the providers rather than through them.
  const llmsRight = Math.min(agentCenterX - GROUP_GAP / 2, agentX + AGENT_W * 0.25 - TRUNK_MARGIN);
  addGroup("models", llmsRight - groupWidth(modelItems), modelsFold, models.length, actions.onAddModel);
  addGroup(
    "gatewayModels",
    llmsRight - groupWidth(gatewayModelItems),
    gatewayModelsFold,
    gatewayModels.length,
    actions.onAddGatewayModel,
    modelsRow,
  );
  addGroup("tools", agentCenterX + GROUP_GAP / 2, toolsFold, mcpServers.length, actions.onAddMcpServer);

  // React Flow turns pointer events off for nodes that are neither selectable nor draggable,
  // which this read-only map's nodes are not; their buttons (copy, open, add) still need clicks.
  // A node's own style is applied after React Flow's, so this wins.
  for (const node of nodes) {
    node.style = { pointerEvents: "all" };
  }
  return { nodes, edges };
}

/** Where the agent node's handles sit; shared with the node component. */
export const AGENT_HANDLES = {
  in: Position.Left,
  out: Position.Right,
  models: Position.Bottom,
  tools: Position.Bottom,
} as const;

const plural = (count: number, one: string, many: string) =>
  `${count} ${count === 1 ? one : many}`;

/**
 * "5 interfaces · 7 skills · 1 LLM provider · 4 models · 3 MCP servers", leaving out empty card
 * fields, and the Models when the map has no Models list.
 */
export function summarizeAgentMap(data: AgentMapData): string {
  const interfaces = data.interfaces?.length ?? 0;
  const skills = data.skills?.length ?? 0;
  return [
    interfaces > 0 && plural(interfaces, "interface", "interfaces"),
    skills > 0 && plural(skills, "skill", "skills"),
    plural(data.models?.length ?? 0, "LLM provider", "LLM providers"),
    data.gatewayModels && plural(data.gatewayModels.length, "model", "models"),
    plural(data.mcpServers?.length ?? 0, "MCP server", "MCP servers"),
  ]
    .filter(Boolean)
    .join(" · ");
}
