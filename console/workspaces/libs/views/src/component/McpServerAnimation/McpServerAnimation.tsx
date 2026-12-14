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

import { useEffect, useState } from 'react';
import { alpha, Avatar, Box, Stack, type Theme } from '@wso2/oxygen-ui';
import { Server, ShieldCheck, Wrench } from '@wso2/oxygen-ui-icons-react';

interface DemoTool {
  name: string;
  args: string;
  access: 'read' | 'write';
}

interface DemoServer {
  name: string;
  url: string;
  auth: string;
  tools: DemoTool[];
}

const SERVERS: DemoServer[] = [
  {
    name: 'orders-mcp',
    url: 'https://orders.internal/mcp',
    auth: 'OAuth2',
    tools: [
      { name: 'get_order', args: 'order_id', access: 'read' },
      { name: 'list_orders', args: 'customer, limit', access: 'read' },
      { name: 'create_refund', args: 'order_id, amount', access: 'write' },
      { name: 'track_shipment', args: 'tracking_no', access: 'read' },
    ],
  },
  {
    name: 'github-mcp',
    url: 'https://api.github.com/mcp',
    auth: 'API key',
    tools: [
      { name: 'search_issues', args: 'repo, query', access: 'read' },
      { name: 'get_pull_request', args: 'repo, number', access: 'read' },
      { name: 'create_issue', args: 'repo, title', access: 'write' },
      { name: 'list_commits', args: 'repo, branch', access: 'read' },
    ],
  },
];

const AGENTS = [
  { initials: 'SA', color: 'primary' },
  { initials: 'TB', color: 'blue' },
  { initials: 'RA', color: 'info' },
] as const;

/** Timeline in 100ms ticks: connect, discover each tool, show who uses it, fade, loop. */
const T = { CONNECT: 8, TOOL: 12, TOOL_GAP: 6, FOOTER: 38, FADE: 70, END: 76 };
const TICK_MS = 100;
const EASE = 'cubic-bezier(0.4, 0, 0.2, 1)';
const MONO = '"JetBrains Mono", ui-monospace, monospace';
const WIDTH = 420;
const HEIGHT = 296;

const reducedMotion = () =>
  typeof window !== 'undefined' &&
  !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;

const fadeIn = (on: boolean) => ({
  opacity: on ? 1 : 0,
  transform: on ? 'none' : 'translateY(6px)',
  transition: `opacity 300ms ${EASE}, transform 300ms ${EASE}`,
  '@media (prefers-reduced-motion: reduce)': { transition: 'none' },
});

const pillBase = {
  fontSize: 11.5,
  lineHeight: '18px',
  borderRadius: 999,
  px: 1,
  whiteSpace: 'nowrap' as const,
  transition: 'color 300ms, border-color 300ms, background-color 300ms',
};

/** A pill tinted with a palette colour that is the same in light and dark schemes. */
const tintedPill = (color: string) => ({
  ...pillBase,
  border: `1px solid ${alpha(color, 0.4)}`,
  bgcolor: alpha(color, 0.08),
  color,
});

const quietPill = {
  ...pillBase,
  border: 1,
  borderColor: 'divider',
  color: 'text.secondary',
};

/**
 * A decorative loop for an empty MCP server listing: a server connects, its tools are
 * discovered one by one, then the agents that use it appear. Kept out of the
 * accessibility tree; with reduced motion it rests on the finished card.
 */
export function McpServerAnimation({ scale = 1 }: { scale?: number }) {
  const [clock, setClock] = useState({ t: 0, loop: 0 });

  useEffect(() => {
    if (reducedMotion()) {
      setClock({ t: T.FOOTER + 4, loop: 0 });
      return undefined;
    }
    const id = setInterval(
      () =>
        setClock((c) =>
          c.t + 1 >= T.END ? { t: 0, loop: c.loop + 1 } : { ...c, t: c.t + 1 }
        ),
      TICK_MS
    );
    return () => clearInterval(id);
  }, []);

  const { t, loop } = clock;
  const server = SERVERS[loop % SERVERS.length];
  const fading = t >= T.FADE;
  const connected = t >= T.CONNECT && !fading;
  const shownTools = fading
    ? 0
    : server.tools.filter((_, i) => t >= T.TOOL + i * T.TOOL_GAP).length;
  const footer = t >= T.FOOTER && !fading;

  return (
    <Box
      aria-hidden
      data-testid="mcp-server-animation"
      sx={{
        width: '100%',
        maxWidth: WIDTH * scale,
        height: HEIGHT * scale,
        mx: 'auto',
      }}
    >
      <Box
        sx={{
          position: 'relative',
          width: `${100 / scale}%`,
          height: HEIGHT,
          textAlign: 'left',
          transform: `scale(${scale})`,
          transformOrigin: 'top left',
        }}
      >
        <Box
          sx={(theme) => ({
            position: 'absolute',
            left: '50%',
            top: '45%',
            width: 340,
            height: 240,
            transform: 'translate(-50%, -50%)',
            background: `radial-gradient(ellipse, ${alpha(theme.palette.primary.main, 0.12)} 0%, transparent 65%)`,
            pointerEvents: 'none',
          })}
        />
        <Box
          sx={(theme) => ({
            position: 'relative',
            height: '100%',
            boxSizing: 'border-box',
            borderRadius: '12px',
            border: 1,
            borderColor: connected
              ? alpha(theme.palette.primary.main, 0.5)
              : 'divider',
            bgcolor: 'background.paper',
            opacity: fading ? 0.4 : 1,
            transition: 'border-color 300ms, opacity 300ms',
            px: 1.75,
          })}
        >
          {/* Server */}
          <Stack
            direction="row"
            alignItems="center"
            spacing={1.5}
            sx={{ height: 64 }}
          >
            <Box
              sx={(theme) => ({
                width: 36,
                height: 36,
                flex: 'none',
                borderRadius: '8px',
                display: 'grid',
                placeItems: 'center',
                bgcolor: alpha(theme.palette.primary.main, 0.16),
                color: 'primary.main',
              })}
            >
              <Server size={18} />
            </Box>
            <Stack spacing={0.25} sx={{ flex: 1, minWidth: 0 }}>
              <Box
                sx={{ fontFamily: MONO, fontSize: 13, color: 'text.primary' }}
              >
                {server.name}
              </Box>
              <Box
                sx={{
                  fontFamily: MONO,
                  fontSize: 11,
                  color: 'text.secondary',
                  whiteSpace: 'nowrap',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                }}
              >
                {server.url}
              </Box>
            </Stack>
            <Stack
              direction="row"
              alignItems="center"
              spacing={0.75}
              sx={(theme: Theme) =>
                connected ? tintedPill(theme.palette.success.main) : quietPill
              }
            >
              <Box
                sx={{
                  width: 6,
                  height: 6,
                  borderRadius: '50%',
                  bgcolor: 'currentColor',
                }}
              />
              <span>{connected ? 'Connected' : 'Connecting'}</span>
            </Stack>
          </Stack>

          {/* Tools */}
          <Box sx={{ borderTop: 1, borderColor: 'divider', pt: 1.25 }}>
            <Stack
              direction="row"
              justifyContent="space-between"
              alignItems="center"
              sx={{ mb: 0.75 }}
            >
              <Box
                sx={{
                  fontSize: 10.5,
                  fontWeight: 600,
                  letterSpacing: '0.08em',
                  textTransform: 'uppercase',
                  color: 'text.secondary',
                }}
              >
                Tools discovered
              </Box>
              <Box
                sx={{ fontFamily: MONO, fontSize: 12, color: 'text.primary' }}
              >
                {shownTools} / {server.tools.length}
              </Box>
            </Stack>
            <Stack spacing={0.75}>
              {server.tools.map((tool, i) => (
                <Stack
                  key={tool.name}
                  direction="row"
                  alignItems="center"
                  spacing={1}
                  sx={{
                    height: 30,
                    px: 1.25,
                    borderRadius: '8px',
                    border: 1,
                    borderColor: 'divider',
                    bgcolor: 'action.hover',
                    ...fadeIn(i < shownTools),
                  }}
                >
                  <Box sx={{ display: 'flex', color: 'primary.main' }}>
                    <Wrench size={12} />
                  </Box>
                  <Box
                    sx={{
                      flex: 1,
                      minWidth: 0,
                      fontFamily: MONO,
                      fontSize: 11.5,
                      whiteSpace: 'nowrap',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                    }}
                  >
                    <Box component="span" sx={{ color: 'text.primary' }}>
                      {tool.name}
                    </Box>
                    <Box
                      component="span"
                      sx={{ color: 'text.secondary', ml: 1 }}
                    >
                      ({tool.args})
                    </Box>
                  </Box>
                  <Box
                    sx={(theme) => {
                      const color =
                        tool.access === 'write'
                          ? theme.palette.warning.main
                          : theme.palette.success.main;
                      return {
                        fontFamily: MONO,
                        fontSize: 10.5,
                        px: 0.75,
                        borderRadius: '4px',
                        color,
                        bgcolor: alpha(color, 0.12),
                      };
                    }}
                  >
                    {tool.access}
                  </Box>
                </Stack>
              ))}
            </Stack>
          </Box>

          {/* Used by */}
          <Stack
            direction="row"
            alignItems="center"
            spacing={1}
            sx={{
              mt: 1.25,
              pt: 1.25,
              borderTop: 1,
              borderColor: 'divider',
              ...fadeIn(footer),
            }}
          >
            <Box sx={{ fontSize: 11.5, color: 'text.secondary' }}>Used by</Box>
            <Stack direction="row" sx={{ '& > * + *': { ml: -0.5 } }}>
              {AGENTS.map((a) => (
                <Avatar
                  key={a.initials}
                  variant="light"
                  color={a.color}
                  sx={{
                    width: 22,
                    height: 22,
                    fontSize: 9,
                    fontWeight: 600,
                    border: 2,
                    borderColor: 'background.paper',
                  }}
                >
                  {a.initials}
                </Avatar>
              ))}
            </Stack>
            <Box
              sx={{
                fontFamily: MONO,
                fontSize: 11.5,
                color: 'text.primary',
                flex: 1,
              }}
            >
              {AGENTS.length} agents
            </Box>
            <Stack
              direction="row"
              alignItems="center"
              spacing={0.5}
              sx={(theme: Theme) => tintedPill(theme.palette.info.main)}
            >
              <ShieldCheck size={11} />
              <span>{server.auth}</span>
            </Stack>
          </Stack>
        </Box>
      </Box>
    </Box>
  );
}
