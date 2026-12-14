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

import { useEffect, useState, type ComponentType } from 'react';
import { alpha, Box, Stack, type Theme } from '@wso2/oxygen-ui';
import {
  Activity,
  Bot,
  Brain,
  Check,
  Cpu,
  Gauge,
  KeyRound,
  Layers,
  ListTree,
  MapPin,
  Server,
  ShieldCheck,
  Timer,
  Waypoints,
  Wrench,
} from '@wso2/oxygen-ui-icons-react';

export type EmptyStateAnimationKind =
  | 'agent'
  | 'mcp'
  | 'llm'
  | 'model'
  | 'proxy';

type StatIcon = ComponentType<{ size?: number }>;

/** A demo stat: its label, value and icon; `bars` adds a live bar chart in green. */
interface Stat {
  label: string;
  value: string;
  Icon: StatIcon;
  bars?: boolean;
}

interface KindDemo {
  Icon: ComponentType<{ size?: number }>;
  meta: string;
  names: string[];
  stats: Stat[];
}

const KINDS: Record<EmptyStateAnimationKind, KindDemo> = {
  agent: {
    Icon: Bot,
    meta: 'Externally hosted',
    names: ['support-agent', 'travel-booking', 'research-agent'],
    stats: [
      { label: 'accuracy', value: '0.92', Icon: Activity, bars: true },
      { label: 'p95', value: '1.2s', Icon: Timer },
      { label: 'traces', value: '1.4k', Icon: ListTree },
    ],
  },
  mcp: {
    Icon: Server,
    meta: '14 tools',
    names: ['orders-mcp', 'github-mcp', 'search-mcp'],
    stats: [
      { label: 'tools', value: '14', Icon: Wrench },
      { label: 'auth', value: 'OAuth2', Icon: KeyRound },
      { label: 'calls/min', value: '38', Icon: Activity, bars: true },
    ],
  },
  llm: {
    Icon: Brain,
    meta: 'Shared with 3 teams',
    names: ['openai', 'anthropic', 'azure-openai'],
    stats: [
      { label: 'models', value: '4', Icon: Layers },
      { label: 'region', value: 'us-east-1', Icon: MapPin },
      { label: 'tokens/min', value: '12k', Icon: Activity, bars: true },
    ],
  },
  model: {
    Icon: Cpu,
    meta: '60 req / min',
    names: ['gpt-4o-mini', 'claude-sonnet', 'llama-3-70b'],
    stats: [
      { label: 'input', value: '$0.15/1M', Icon: Layers },
      { label: 'limit', value: '60 rpm', Icon: Gauge },
      { label: 'usage', value: '41%', Icon: Activity, bars: true },
    ],
  },
  proxy: {
    Icon: Waypoints,
    meta: '3 policies',
    names: ['payments-proxy', 'llm-gateway', 'tools-proxy'],
    stats: [
      { label: 'policies', value: '3', Icon: ShieldCheck },
      { label: 'auth', value: 'mTLS', Icon: KeyRound },
      { label: 'req/s', value: '220', Icon: Activity, bars: true },
    ],
  },
};

/** Timeline in 100ms ticks: typing, meta line, ready card, stats in turn, fade, loop. */
const T = { TYPE: 6, META: 24, READY: 28, STAT: 30, FADE: 66, END: 72 };
const TICK_MS = 100;
const BAR_SEQ = [5, 8, 6, 10, 7, 11, 9, 12];
const EASE = 'cubic-bezier(0.4, 0, 0.2, 1)';
const MONO = '"JetBrains Mono", ui-monospace, monospace';
const ROW = 56;
const WIDTH = 420;
const HEIGHT = 290;
const READY_HEIGHT = 152;

const tint = (theme: Theme) => alpha(theme.palette.primary.main, 0.06);

const reducedMotion = () =>
  typeof window !== 'undefined' &&
  !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;

const rowSx = {
  position: 'absolute' as const,
  left: 0,
  right: 0,
  height: ROW,
  overflow: 'hidden',
  boxSizing: 'border-box' as const,
  borderRadius: '12px',
  border: 1,
  borderColor: 'divider',
  bgcolor: 'background.paper',
  backdropFilter: 'blur(16px)',
  transformOrigin: 'top center',
  transition: `top 400ms ${EASE}, height 400ms ${EASE}, border-color 300ms, background-color 300ms, opacity 300ms`,
  '@media (prefers-reduced-motion: reduce)': { transition: 'none' },
};

function Tile({ Icon, active }: { Icon: KindDemo['Icon']; active?: boolean }) {
  return (
    <Box
      sx={(theme) => ({
        width: 32,
        height: 32,
        flex: 'none',
        borderRadius: '8px',
        display: 'grid',
        placeItems: 'center',
        transition: 'background-color 300ms, color 300ms',
        ...(active
          ? {
              bgcolor: alpha(theme.palette.primary.main, 0.16),
              color: 'primary.main',
            }
          : { bgcolor: 'action.hover', color: 'text.disabled' }),
      })}
    >
      <Icon size={16} />
    </Box>
  );
}

function Ghost({
  Icon,
  depth,
  ready,
}: {
  Icon: KindDemo['Icon'];
  depth: 1 | 2;
  ready: boolean;
}) {
  const top = (ready ? READY_HEIGHT + 8 : ROW + 8) + (depth - 1) * (ROW + 8);
  return (
    <Box
      sx={{
        ...rowSx,
        zIndex: 3 - depth,
        top,
        transform: `scale(${depth === 1 ? 0.95 : 0.9})`,
        opacity: depth === 1 ? 0.45 : 0.2,
      }}
    >
      <Stack
        direction="row"
        alignItems="center"
        spacing={1.5}
        sx={{ height: ROW, px: 1.75 }}
      >
        <Tile Icon={Icon} />
        <Stack spacing={0.75} sx={{ flex: 1, minWidth: 0 }}>
          <Box
            sx={{
              width: depth === 1 ? '46%' : '38%',
              height: 8,
              borderRadius: 1,
              bgcolor: 'action.selected',
            }}
          />
          <Box
            sx={{
              width: depth === 1 ? '28%' : '22%',
              height: 6,
              borderRadius: 1,
              bgcolor: 'action.hover',
            }}
          />
        </Stack>
      </Stack>
    </Box>
  );
}

/**
 * A decorative loop for an empty listing: a resource's name types itself in, it turns
 * ready, and its stats appear, over two faded placeholder rows. Kept out of the
 * accessibility tree; with reduced motion it rests on the finished card.
 */
export function EmptyStateAnimation({
  kind = 'agent',
  scale = 1,
}: {
  kind?: EmptyStateAnimationKind;
  /** Draws the whole scene smaller (or larger) while taking only the scaled space. */
  scale?: number;
}) {
  const demo = KINDS[kind] ?? KINDS.agent;
  const [clock, setClock] = useState({ t: 0, loop: 0 });

  useEffect(() => {
    if (reducedMotion()) {
      setClock({ t: 40, loop: 0 });
      return undefined;
    }
    setClock({ t: 0, loop: 0 });
    const id = setInterval(
      () =>
        setClock((c) =>
          c.t + 1 >= T.END ? { t: 0, loop: c.loop + 1 } : { ...c, t: c.t + 1 }
        ),
      TICK_MS
    );
    return () => clearInterval(id);
  }, [kind]);

  const { t, loop } = clock;
  const name = demo.names[loop % demo.names.length];
  const typed =
    t < T.TYPE ? 0 : Math.min(name.length, Math.floor((t - T.TYPE) * 1.3));
  const fading = t >= T.FADE;
  const typing = t >= T.TYPE;
  const showMeta = t >= T.META;
  const ready = t >= T.READY && !fading;
  const caretOff = ready || (typed >= name.length && t % 6 >= 3);

  return (
    <Box
      aria-hidden
      data-testid="empty-state-animation"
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
            top: '40%',
            width: 320,
            height: 200,
            transform: 'translate(-50%, -50%)',
            background: `radial-gradient(ellipse, ${alpha(theme.palette.primary.main, 0.12)} 0%, transparent 65%)`,
            pointerEvents: 'none',
          })}
        />

        <Box
          sx={(theme) => ({
            ...rowSx,
            zIndex: 3,
            top: 0,
            height: ready ? READY_HEIGHT : ROW,
            opacity: fading ? 0.4 : 1,
            ...(ready
              ? {
                  borderColor: alpha(theme.palette.primary.main, 0.5),
                  // The tint sits on the paper, so the card stays opaque over the rows behind it.
                  backgroundImage: `linear-gradient(${tint(theme)}, ${tint(theme)})`,
                }
              : { borderColor: 'divider' }),
          })}
        >
          <Stack
            direction="row"
            alignItems="center"
            spacing={1.5}
            sx={{ height: ROW, px: 1.75 }}
          >
            <Tile Icon={demo.Icon} active={typing} />
            <Stack spacing={0.75} sx={{ flex: 1, minWidth: 0 }}>
              <Box
                sx={{
                  fontFamily: MONO,
                  fontSize: 13,
                  lineHeight: '16px',
                  height: 16,
                  color: 'text.primary',
                  whiteSpace: 'nowrap',
                }}
              >
                {name.slice(0, typed)}
                <Box
                  component="span"
                  sx={{
                    display: 'inline-block',
                    width: 7,
                    height: 14,
                    ml: '1px',
                    verticalAlign: '-2px',
                    bgcolor: 'primary.main',
                    opacity: caretOff ? 0 : 1,
                  }}
                />
              </Box>
              <Box
                sx={{
                  fontSize: 11.5,
                  lineHeight: '14px',
                  height: 14,
                  color: 'text.secondary',
                  opacity: showMeta ? 1 : 0,
                  transition: 'opacity 300ms',
                }}
              >
                {demo.meta}
              </Box>
            </Stack>
            <Stack
              direction="row"
              alignItems="center"
              spacing={0.625}
              sx={(theme) => ({
                fontSize: 11.5,
                color: 'success.main',
                border: `1px solid ${alpha(theme.palette.success.main, 0.4)}`,
                bgcolor: alpha(theme.palette.success.main, 0.08),
                borderRadius: 999,
                px: 1.125,
                py: 0.25,
                opacity: ready ? 1 : 0,
                transform: ready ? 'scale(1)' : 'scale(0.85)',
                transition: `opacity 250ms, transform 250ms ${EASE}`,
              })}
            >
              <Check size={12} />
              <span>Ready</span>
            </Stack>
          </Stack>

          <Box
            sx={{
              mx: 1.75,
              pt: 1.5,
              pb: 1.75,
              borderTop: 1,
              borderColor: 'divider',
              display: 'grid',
              gridTemplateColumns: 'repeat(3, minmax(0, 1fr))',
              gap: 1,
            }}
          >
            {demo.stats.map(({ label, value, Icon: StatIconCmp, bars }, i) => {
              const on = t >= T.STAT + i * 3 && !fading;
              return (
                <Stack
                  key={label}
                  spacing={0.75}
                  sx={{
                    minWidth: 0,
                    px: 1.25,
                    py: 1,
                    borderRadius: '8px',
                    bgcolor: 'action.hover',
                    border: 1,
                    borderColor: 'divider',
                    opacity: on ? 1 : 0,
                    transform: on ? 'none' : 'translateY(6px)',
                    transition: `opacity 300ms ${EASE}, transform 300ms ${EASE}`,
                  }}
                >
                  <Stack
                    direction="row"
                    alignItems="center"
                    spacing={0.75}
                    sx={{
                      fontSize: 10.5,
                      color: 'text.secondary',
                      whiteSpace: 'nowrap',
                    }}
                  >
                    <Box
                      sx={{
                        display: 'flex',
                        color: bars ? 'success.main' : 'primary.main',
                      }}
                    >
                      <StatIconCmp size={12} />
                    </Box>
                    <span>{label}</span>
                  </Stack>
                  <Stack
                    direction="row"
                    alignItems="flex-end"
                    justifyContent="space-between"
                    spacing={0.75}
                  >
                    <Box
                      sx={{
                        fontFamily: MONO,
                        fontSize: 13,
                        color: 'text.primary',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      {value}
                    </Box>
                    {bars && (
                      <Stack
                        direction="row"
                        alignItems="flex-end"
                        spacing="2px"
                        sx={{ height: 14 }}
                      >
                        {BAR_SEQ.map((v, j) => (
                          <Box
                            key={j}
                            sx={{
                              width: 3,
                              borderRadius: '1px',
                              bgcolor: 'success.main',
                              height: Math.max(2, (v + ((t + j) % 5)) % 12),
                              transition: 'height 200ms',
                            }}
                          />
                        ))}
                      </Stack>
                    )}
                  </Stack>
                </Stack>
              );
            })}
          </Box>
        </Box>

        <Ghost Icon={demo.Icon} depth={1} ready={ready} />
        <Ghost Icon={demo.Icon} depth={2} ready={ready} />
      </Box>
    </Box>
  );
}
