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

import { Box, Card, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { Coins } from "@wso2/oxygen-ui-icons-react";
import type { LLMTokenUsage } from "@agent-management-platform/types";

const numberSx = { fontVariantNumeric: "tabular-nums", lineHeight: 1.25 } as const;

/** A count under its label, as one of the card's parts. */
function Stat({ label, value }: { label: string; value: number }) {
  return (
    <Box sx={{ minWidth: 0 }}>
      <Typography variant="subtitle2" sx={numberSx}>
        {value.toLocaleString()}
      </Typography>
      <Typography variant="caption" color="text.secondary" noWrap component="p">
        {label}
      </Typography>
    </Box>
  );
}

/**
 * A span's token usage as a card, as tall as a score card: the total, in bold, then
 * input, output and the input read from the cache, when the span reports any.
 */
export function TokenUsageCard({ usage }: { usage: LLMTokenUsage }) {
  const cached = usage.cacheReadInputTokens ?? 0;
  return (
    <Card
      variant="outlined"
      role="group"
      aria-label="Token usage"
      // As tall as a score card, so the two line up when they share a row.
      sx={{ px: 1.25, py: 0.75, minHeight: 48, display: "flex", alignItems: "center" }}
    >
      <Stack
        direction="row"
        alignItems="center"
        spacing={1.5}
        flexWrap="wrap"
        useFlexGap
        divider={<Divider orientation="vertical" flexItem />}
      >
        <Stack direction="row" alignItems="center" spacing={1}>
          <Box sx={{ display: "flex", color: "primary.main" }} aria-hidden>
            <Coins size={20} />
          </Box>
          <Box>
            <Typography variant="subtitle2" component="p" sx={{ ...numberSx, fontWeight: 700 }}>
              {usage.totalTokens.toLocaleString()}
            </Typography>
            <Typography variant="caption" color="text.secondary" component="p">
              Tokens
            </Typography>
          </Box>
        </Stack>
        <Stat label="Input" value={usage.inputTokens} />
        <Stat label="Output" value={usage.outputTokens} />
        {cached > 0 && <Stat label="Cache read" value={cached} />}
      </Stack>
    </Card>
  );
}
