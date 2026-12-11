/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import type { Environment, PromotionPath } from "@agent-management-platform/types";
import { Box, Chip, Tooltip, Typography } from "@wso2/oxygen-ui";
import { ArrowRight } from "@wso2/oxygen-ui-icons-react";

export function buildPromotionChain(paths: PromotionPath[]): string[] {
  if (!paths.length) return [];

  const allTargets = new Set(paths.flatMap((p) => p.targetEnvironmentRefs.map((t) => t.name)));
  const adjacency = new Map<string, string[]>(
    paths.map((p) => [p.sourceEnvironmentRef, p.targetEnvironmentRefs.map((t) => t.name)])
  );

  const roots = [...new Set(paths.map((p) => p.sourceEnvironmentRef))].filter(
    (s) => !allTargets.has(s)
  );

  const chain: string[] = [];
  const visited = new Set<string>();
  let current: string | undefined = roots[0];

  while (current && !visited.has(current)) {
    chain.push(current);
    visited.add(current);
    current = (adjacency.get(current) ?? [])[0];
  }

  allTargets.forEach((t) => {
    if (!visited.has(t)) chain.push(t);
  });

  return chain;
}

export function PromotionChainChips({
  chain,
  envMap,
}: {
  chain: string[];
  envMap: Map<string, Environment>;
}) {
  if (!chain.length) {
    return (
      <Typography variant="body2" color="text.disabled" sx={{ fontStyle: "italic" }}>
        No promotion paths defined.
      </Typography>
    );
  }

  return (
    <>
      {chain.map((envName, index) => {
        const env = envMap.get(envName);
        const label = env?.displayName || envName;
        const isProd = env?.isProduction ?? false;
        return (
          <Box key={envName} display="flex" alignItems="center" gap={0.75}>
            <Tooltip title={isProd ? "Production" : ""} disableHoverListener={!isProd}>
              <Chip
                label={label}
                size="small"
                color={isProd ? "primary" : "default"}
                variant="outlined"
              />
            </Tooltip>
            {index < chain.length - 1 && (
              <ArrowRight size={14} style={{ opacity: 0.45, flexShrink: 0 }} />
            )}
          </Box>
        );
      })}
    </>
  );
}

// The step number's circle, and the gap between steps that the line between them spans.
const STEP_DOT_PX = 24;
const STEP_GAP_PX = 12;

/** The promotion chain as numbered steps, top to bottom, joined by a line. */
export function PromotionSteps({
  chain,
  envMap,
}: {
  chain: string[];
  envMap: Map<string, Environment>;
}) {
  if (!chain.length) {
    return (
      <Typography variant="body2" color="text.secondary">
        No promotion paths defined.
      </Typography>
    );
  }

  return (
    <Box
      component="ol"
      sx={{
        m: 0,
        p: 0,
        listStyle: "none",
        display: "flex",
        flexDirection: "column",
        gap: `${STEP_GAP_PX}px`,
      }}
    >
      {chain.map((envName, index) => {
        const env = envMap.get(envName);
        const isProd = env?.isProduction ?? false;
        return (
          <Box
            component="li"
            key={envName}
            sx={{
              position: "relative",
              display: "flex",
              alignItems: "center",
              gap: 1.5,
            }}
          >
            {index < chain.length - 1 && (
              <Box
                aria-hidden
                sx={{
                  position: "absolute",
                  left: STEP_DOT_PX / 2,
                  top: STEP_DOT_PX,
                  height: STEP_GAP_PX,
                  width: "1px",
                  bgcolor: "divider",
                }}
              />
            )}
            <Box
              aria-hidden
              sx={{
                width: STEP_DOT_PX,
                height: STEP_DOT_PX,
                flexShrink: 0,
                borderRadius: "50%",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                bgcolor: isProd ? "primary.main" : "text.disabled",
                color: isProd ? "primary.contrastText" : "background.paper",
                typography: "caption",
                fontWeight: 600,
              }}
            >
              {index + 1}
            </Box>
            <Typography variant="body2" noWrap>
              {env?.displayName || envName}
            </Typography>
            {isProd && (
              <Chip
                label="Production"
                size="small"
                color="primary"
                variant="outlined"
              />
            )}
          </Box>
        );
      })}
    </Box>
  );
}
