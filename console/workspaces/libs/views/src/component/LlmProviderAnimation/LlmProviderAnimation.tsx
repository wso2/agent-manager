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
import { alpha, Box, Stack, type Theme } from '@wso2/oxygen-ui';
import { Check } from '@wso2/oxygen-ui-icons-react';

interface DemoProvider {
  initials: string;
  name: string;
  latency: string;
  rows: { label: string; value: string }[];
}

const PROVIDERS: DemoProvider[] = [
  {
    initials: 'OA',
    name: 'OpenAI',
    latency: '320ms',
    rows: [
      { label: 'Model', value: 'gpt-4o-mini' },
      { label: 'Rate limit', value: '10k tokens / min' },
      { label: 'Shared with', value: 'Platform, Support' },
    ],
  },
  {
    initials: 'AN',
    name: 'Anthropic',
    latency: '280ms',
    rows: [
      { label: 'Model', value: 'claude-sonnet' },
      { label: 'Rate limit', value: '20k tokens / min' },
      { label: 'Shared with', value: 'Research, Sales' },
    ],
  },
];

/** Relative bar heights; the chart scrolls through them so traffic looks live. */
const LEVELS = [0.3, 0.55, 0.4, 0.65, 0.45, 0.8, 0.6, 0.9, 0.7, 1, 0.55, 0.35, 0.5, 0.75];
const BARS = 14;

/** Timeline in 100ms ticks: test call, check each setting, show traffic, fade, loop. */
const T = { CONNECT: 8, ROW: 12, ROW_GAP: 6, FOOTER: 32, FADE: 70, END: 76 };
const TICK_MS = 100;
const EASE = 'cubic-bezier(0.4, 0, 0.2, 1)';
const MONO = '"JetBrains Mono", ui-monospace, monospace';
const WIDTH = 420;
const HEIGHT = 232;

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
  fontFamily: MONO,
  fontSize: 11.5,
  lineHeight: '18px',
  borderRadius: 999,
  px: 1,
  whiteSpace: 'nowrap' as const,
  transition: 'color 300ms, border-color 300ms, background-color 300ms',
};

/**
 * A decorative loop for an empty LLM provider listing: a provider answers a test call,
 * its settings are checked one by one, then token traffic starts. Kept out of the
 * accessibility tree; with reduced motion it rests on the finished card.
 */
export function LlmProviderAnimation({ scale = 1 }: { scale?: number }) {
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
  const provider = PROVIDERS[loop % PROVIDERS.length];
  const fading = t >= T.FADE;
  const connected = t >= T.CONNECT && !fading;
  const checkedRows = fading
    ? 0
    : provider.rows.filter((_, i) => t >= T.ROW + i * T.ROW_GAP).length;
  const footer = t >= T.FOOTER && !fading;
  // Bars grow in from the left, then keep shifting while traffic flows.
  const liveBars = footer ? Math.min(BARS - 1, t - T.FOOTER + 1) : 0;
  const shift = footer ? Math.max(0, t - T.FOOTER - BARS) : 0;
  const level = (i: number) => LEVELS[(i + shift) % LEVELS.length];
  const tokens = footer
    ? (Array.from({ length: liveBars }, (_, i) => level(i)).reduce((a, b) => a + b, 0) * 1.4)
        .toFixed(1)
    : '0.0';

  return (
    <Box
      aria-hidden
      data-testid="llm-provider-animation"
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
            height: 220,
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
          {/* Provider */}
          <Stack direction="row" alignItems="center" spacing={1.5} sx={{ height: 56 }}>
            <Box
              sx={(theme) => ({
                width: 34,
                height: 34,
                flex: 'none',
                borderRadius: '8px',
                display: 'grid',
                placeItems: 'center',
                fontSize: 12,
                fontWeight: 700,
                bgcolor: alpha(theme.palette.primary.main, 0.16),
                color: 'primary.main',
              })}
            >
              {provider.initials}
            </Box>
            <Box sx={{ flex: 1, fontSize: 15, fontWeight: 600, color: 'text.primary' }}>
              {provider.name}
            </Box>
            <Stack
              direction="row"
              alignItems="center"
              spacing={0.75}
              sx={(theme: Theme) =>
                connected
                  ? {
                      ...pillBase,
                      border: `1px solid ${alpha(theme.palette.success.main, 0.4)}`,
                      bgcolor: alpha(theme.palette.success.main, 0.08),
                      color: theme.palette.success.main,
                    }
                  : {
                      ...pillBase,
                      border: 1,
                      borderColor: 'divider',
                      color: 'text.secondary',
                    }
              }
            >
              <Box
                sx={{ width: 6, height: 6, borderRadius: '50%', bgcolor: 'currentColor' }}
              />
              <span>{connected ? `200 · ${provider.latency}` : 'Testing'}</span>
            </Stack>
          </Stack>

          {/* Settings */}
          <Stack spacing={0.75}>
            {provider.rows.map((row, i) => (
              <Stack
                key={row.label}
                direction="row"
                alignItems="center"
                sx={{
                  height: 30,
                  px: 1.25,
                  borderRadius: '8px',
                  border: 1,
                  borderColor: 'divider',
                  bgcolor: 'action.hover',
                  ...fadeIn(i < checkedRows),
                }}
              >
                <Box sx={{ width: 96, flex: 'none', fontSize: 11.5, color: 'text.secondary' }}>
                  {row.label}
                </Box>
                <Box
                  sx={{
                    flex: 1,
                    minWidth: 0,
                    fontFamily: MONO,
                    fontSize: 11.5,
                    color: 'text.primary',
                    whiteSpace: 'nowrap',
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                  }}
                >
                  {row.value}
                </Box>
                <Box sx={{ display: 'flex', color: 'success.main' }}>
                  <Check size={13} />
                </Box>
              </Stack>
            ))}
          </Stack>

          {/* Traffic */}
          <Stack
            direction="row"
            alignItems="center"
            spacing={1.25}
            sx={{
              mt: 1.25,
              pt: 1.25,
              borderTop: 1,
              borderColor: 'divider',
              ...fadeIn(footer),
            }}
          >
            <Box sx={{ fontSize: 11.5, color: 'text.secondary', whiteSpace: 'nowrap' }}>
              Tokens / min
            </Box>
            <Stack direction="row" alignItems="flex-end" spacing={0.5} sx={{ flex: 1, height: 18 }}>
              {Array.from({ length: BARS }, (_, i) => (
                <Box
                  key={i}
                  sx={(theme) => ({
                    flex: 1,
                    borderRadius: '2px',
                    height: i < liveBars ? `${Math.round(level(i) * 100)}%` : 3,
                    bgcolor:
                      i < liveBars ? alpha(theme.palette.primary.main, 0.75) : 'divider',
                    transition: `height 300ms ${EASE}, background-color 300ms`,
                  })}
                />
              ))}
            </Stack>
            <Box sx={{ fontFamily: MONO, fontSize: 12, color: 'text.primary' }}>
              {tokens}k
            </Box>
          </Stack>
        </Box>
      </Box>
    </Box>
  );
}
