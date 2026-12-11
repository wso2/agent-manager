/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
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

/** What a pipeline with no promotion paths shows, as chips or as steps. */
function NoPromotionPaths() {
  return (
    <Typography variant="body2" color="text.disabled" sx={{ fontStyle: "italic" }}>
      No promotion paths defined.
    </Typography>
  );
}

export function PromotionChainChips({
  chain,
  envMap,
}: {
  chain: string[];
  envMap: Map<string, Environment>;
}) {
  if (!chain.length) return <NoPromotionPaths />;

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

/**
 * The pipeline's environments by stage, each one stage after the last of its sources, so
 * a shortcut (dev → prod beside dev → staging → prod) can't skip a step. Environments
 * caught in a loop come last, one stage each.
 */
export function buildPromotionStages(paths: PromotionPath[]): string[][] {
  // A source may appear in more than one path, so its targets are merged.
  const targets = new Map<string, Set<string>>();
  for (const p of paths) {
    const names = targets.get(p.sourceEnvironmentRef) ?? new Set<string>();
    p.targetEnvironmentRefs.forEach((t) => names.add(t.name));
    targets.set(p.sourceEnvironmentRef, names);
  }
  const all = [...new Set([...targets.keys(), ...[...targets.values()].flatMap((t) => [...t])])];
  // How many of each environment's sources are still unplaced.
  const waiting = new Map(all.map((env) => [env, 0]));
  targets.forEach((names) => names.forEach((env) => waiting.set(env, waiting.get(env)! + 1)));

  const stages: string[][] = [];
  const placed = new Set<string>();
  let stage = all.filter((env) => waiting.get(env) === 0);
  while (stage.length) {
    stages.push(stage);
    stage.forEach((env) => placed.add(env));
    for (const env of stage) {
      targets.get(env)?.forEach((next) => waiting.set(next, waiting.get(next)! - 1));
    }
    stage = all.filter((env) => !placed.has(env) && waiting.get(env) === 0);
  }
  all.filter((env) => !placed.has(env)).forEach((env) => stages.push([env]));
  return stages;
}

// The step number's circle, and the gap between steps that the line between them spans.
const STEP_DOT_PX = 24;
const STEP_GAP_PX = 12;

/**
 * The pipeline's stages as numbered steps, top to bottom, joined by a line. A stage
 * with more than one environment (a branch) lists them together under one number.
 */
export function PromotionSteps({
  stages,
  envMap,
}: {
  stages: string[][];
  envMap: Map<string, Environment>;
}) {
  if (!stages.length) return <NoPromotionPaths />;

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
      {stages.map((stage, index) => {
        const envs = stage.map((name) => envMap.get(name));
        const isProd = envs.some((env) => env?.isProduction);
        const label = stage.map((name, i) => envs[i]?.displayName || name).join(", ");
        return (
          <Box
            component="li"
            key={stage.join()}
            sx={{
              position: "relative",
              display: "flex",
              alignItems: "flex-start",
              gap: 1.5,
              minWidth: 0,
            }}
          >
            {index < stages.length - 1 && (
              // From under this step's number down to the next one's, whatever the rows' heights.
              <Box
                aria-hidden
                sx={{
                  position: "absolute",
                  left: STEP_DOT_PX / 2,
                  top: STEP_DOT_PX,
                  bottom: -STEP_GAP_PX,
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
            <Box
              sx={{
                display: "flex",
                alignItems: "center",
                gap: 1,
                minHeight: STEP_DOT_PX,
                minWidth: 0,
              }}
            >
              <Tooltip title={label}>
                <Typography variant="body2" noWrap sx={{ minWidth: 0 }}>
                  {label}
                </Typography>
              </Tooltip>
              {isProd && (
                <Chip
                  label="Production"
                  size="small"
                  color="primary"
                  variant="outlined"
                  sx={{ flexShrink: 0 }}
                />
              )}
            </Box>
          </Box>
        );
      })}
    </Box>
  );
}
