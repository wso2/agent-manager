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

import { useEffect, useMemo, useState, type ReactNode } from "react";
import {
  Background,
  BackgroundVariant,
  Panel,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  useStore,
  type Edge,
} from "@xyflow/react";
import "@xyflow/react/dist/base.css";
import {
  Box,
  Card,
  Divider,
  IconButton,
  Stack,
  Tooltip,
  Typography,
  type SxProps,
  type Theme,
} from "@wso2/oxygen-ui";
import { Maximize, ZoomIn, ZoomOut } from "@wso2/oxygen-ui-icons-react";
import { SecondaryText } from "@agent-management-platform/views";
import { AgentMapListDrawer } from "./AgentMapListDrawer";
import {
  buildAgentMapLayout,
  DEFAULT_MAX_VISIBLE,
  summarizeAgentMap,
  type AgentMapNode,
} from "./layout";
import { agentMapEdgeTypes, agentMapNodeTypes } from "./nodes";
import type { AgentMapAddActions, AgentMapData, AgentMapListKind } from "./types";

export interface AgentMapProps extends AgentMapData, AgentMapAddActions {
  /** Card title. Defaults to "Agent map". */
  title?: ReactNode;
  /** Shown beside the title. Defaults to the counts ("5 interfaces · 7 skills · …"). */
  summary?: ReactNode;
  /** Header actions, top right (e.g. "Configure instrumentation"). */
  actions?: ReactNode;
  /** Height of the canvas in px. Defaults to 640. */
  height?: number;
  /** Grows to fill a flex column parent; `height` is then the least the canvas takes. */
  fill?: boolean;
  /**
   * Items shown per list (interfaces, skills, LLM providers, MCP servers). The rest fold into
   * a "+N" node that opens the whole list in a drawer. Defaults to 5.
   */
  maxVisible?: number;
  /** Extra styles for the outer card, e.g. a nested card's background. */
  sx?: SxProps<Theme>;
}

const FIT_VIEW_OPTIONS = { padding: 0.12, maxZoom: 1 } as const;

/** Zoom in, zoom out and fit, bottom right of the canvas. */
function ZoomControls() {
  const { zoomIn, zoomOut, fitView } = useReactFlow();
  const buttons = [
    { label: "Zoom in", icon: <ZoomIn size={16} />, onClick: () => zoomIn({ duration: 200 }) },
    { label: "Zoom out", icon: <ZoomOut size={16} />, onClick: () => zoomOut({ duration: 200 }) },
    {
      label: "Fit to view",
      icon: <Maximize size={16} />,
      onClick: () => fitView({ ...FIT_VIEW_OPTIONS, duration: 300 }),
    },
  ];
  return (
    <Panel position="bottom-right">
      <Stack
        sx={{
          borderRadius: 1.5,
          border: 1,
          borderColor: "divider",
          bgcolor: "background.paper",
          overflow: "hidden",
        }}
        divider={<Divider flexItem />}
      >
        {buttons.map((button) => (
          <Tooltip key={button.label} title={button.label} placement="left">
            <IconButton
              size="small"
              aria-label={button.label}
              onClick={button.onClick}
              sx={{ borderRadius: 0 }}
            >
              {button.icon}
            </IconButton>
          </Tooltip>
        ))}
      </Stack>
    </Panel>
  );
}

/** Re-fits when the map's shape changes (a config added, the card loaded) or its canvas does. */
function FitOnChange({ shape }: { shape: string }) {
  const { fitView } = useReactFlow();
  const canvas = useStore((state) => `${state.width}x${state.height}`);
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      void fitView(FIT_VIEW_OPTIONS);
    });
    return () => cancelAnimationFrame(frame);
  }, [shape, canvas, fitView]);
  return null;
}

function AgentMapCanvas({ nodes, edges }: { nodes: AgentMapNode[]; edges: Edge[] }) {
  const shape = nodes.map((node) => node.id).join("|");
  return (
    <ReactFlow
      nodes={nodes}
      edges={edges}
      nodeTypes={agentMapNodeTypes}
      edgeTypes={agentMapEdgeTypes}
      fitView
      fitViewOptions={FIT_VIEW_OPTIONS}
      minZoom={0.25}
      maxZoom={2}
      // A read-only picture: pan by dragging, zoom with the controls or a pinch.
      // Scrolling keeps scrolling the page instead of zooming the map.
      nodesDraggable={false}
      nodesConnectable={false}
      elementsSelectable={false}
      zoomOnScroll={false}
      zoomOnDoubleClick={false}
      preventScrolling={false}
      panOnDrag
      proOptions={{ hideAttribution: true }}
    >
      <Background variant={BackgroundVariant.Dots} gap={22} size={1.5} />
      <ZoomControls />
      <FitOnChange shape={shape} />
    </ReactFlow>
  );
}

/**
 * An agent drawn as a map: its interfaces feeding in on the left, the skills it offers on
 * the right, and the LLM providers and MCP servers it uses below. Pass the data; the map
 * lays itself out (see buildAgentMapLayout), and can be panned and zoomed.
 */
export function AgentMap({
  title = "Agent map",
  summary,
  actions,
  height = 640,
  fill = false,
  maxVisible = DEFAULT_MAX_VISIBLE,
  sx,
  agent,
  interfaces,
  skills,
  models,
  mcpServers,
  onAddModel,
  onAddMcpServer,
  onAddInterface,
  addInterfaceLabel,
}: AgentMapProps) {
  const data = useMemo(
    () => ({ agent, interfaces, skills, models, mcpServers }),
    [agent, interfaces, skills, models, mcpServers],
  );
  const [openList, setOpenList] = useState<AgentMapListKind | null>(null);
  const { nodes, edges } = useMemo(
    () =>
      buildAgentMapLayout(
        data,
        { onAddModel, onAddMcpServer, onAddInterface, addInterfaceLabel },
        { maxVisible, onShowAll: setOpenList },
      ),
    [data, onAddModel, onAddMcpServer, onAddInterface, addInterfaceLabel, maxVisible],
  );

  return (
    <Card
      variant="outlined"
      sx={[
        { overflow: "hidden" },
        fill && { flex: 1, display: "flex", flexDirection: "column" },
        ...(Array.isArray(sx) ? sx : [sx]),
      ]}
    >
      <Stack
        direction="row"
        alignItems="center"
        spacing={2}
        sx={{ px: 2.5, py: 1, minHeight: 40 }}
      >
        <Typography variant="h6" component="h2" sx={{ flexShrink: 0 }}>
          {title}
        </Typography>
        <SecondaryText noWrap sx={{ flex: 1, minWidth: 0 }}>
          {summary ?? summarizeAgentMap(data)}
        </SecondaryText>
        {actions && <Box sx={{ flexShrink: 0 }}>{actions}</Box>}
      </Stack>
      <Divider />
      <Box
        sx={(theme) => {
          const palette = (theme.vars ?? theme).palette;
          return {
            position: "relative",
            ...(fill ? { flex: 1, minHeight: height } : { height }),
            // Colours come from the theme, so the map follows light and dark mode.
            "& .react-flow": { "--xy-background-pattern-color": palette.divider },
            "& .react-flow__edge-path": { stroke: palette.text.disabled, strokeWidth: 1.25 },
            "& .react-flow__handle": {
              width: 8,
              height: 8,
              minWidth: 0,
              minHeight: 0,
              border: "none",
              background: palette.text.secondary,
            },
            "& .react-flow__node-resource .react-flow__handle, & .react-flow__node-add .react-flow__handle":
              { opacity: 0 },
            "& .react-flow__handle.agent-map-diamond": {
              borderRadius: "1px",
              transform: "translate(-50%, 50%) rotate(45deg)",
            },
          };
        }}
      >
        {/* React Flow takes 100% of its parent, which a grown or least height doesn't give it. */}
        <Box sx={{ position: "absolute", inset: 0 }}>
          <ReactFlowProvider>
            <AgentMapCanvas nodes={nodes} edges={edges} />
          </ReactFlowProvider>
        </Box>
      </Box>
      <AgentMapListDrawer kind={openList} data={data} onClose={() => setOpenList(null)} />
    </Card>
  );
}
