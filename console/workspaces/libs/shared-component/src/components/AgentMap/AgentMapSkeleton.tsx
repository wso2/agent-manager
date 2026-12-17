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

import { Box, Card, Divider, Skeleton, Stack, type SxProps, type Theme } from "@wso2/oxygen-ui";

export interface AgentMapSkeletonProps {
  /** Canvas height, as on AgentMap. */
  height?: number;
  /** As on AgentMap. */
  fill?: boolean;
  sx?: SxProps<Theme>;
}

const rows = (count: number, width: number) =>
  Array.from({ length: count }, (_, i) => (
    <Skeleton key={i} variant="rounded" width={width} height={40} />
  ));

const circles = (count: number) =>
  Array.from({ length: count }, (_, i) => (
    <Stack key={i} alignItems="center" spacing={1}>
      <Skeleton variant="circular" width={48} height={48} />
      <Skeleton variant="text" width={64} />
    </Stack>
  ));

/**
 * AgentMap while its data loads: the same card, header and canvas, with the map's
 * shape (interfaces, the agent, skills, then LLM providers and MCP servers) in grey.
 */
export function AgentMapSkeleton({ height = 640, fill = false, sx }: AgentMapSkeletonProps) {
  return (
    <Card
      variant="outlined"
      aria-busy="true"
      aria-label="Loading the agent map"
      sx={[
        { overflow: "hidden" },
        fill && { flex: 1, display: "flex", flexDirection: "column" },
        ...(Array.isArray(sx) ? sx : [sx]),
      ]}
    >
      <Stack direction="row" alignItems="center" spacing={2} sx={{ px: 2.5, py: 1, minHeight: 40 }}>
        <Skeleton variant="text" width={110} height={28} />
        <Skeleton variant="text" width={260} sx={{ flex: "0 1 260px" }} />
        <Box sx={{ flex: 1 }} />
        <Skeleton variant="rounded" width={120} height={30} sx={{ borderRadius: 999 }} />
      </Stack>
      <Divider />
      <Stack
        alignItems="center"
        justifyContent="center"
        spacing={8}
        sx={{ ...(fill ? { flex: 1, minHeight: height } : { height }), px: 4, overflow: "hidden" }}
      >
        <Stack direction="row" alignItems="center" justifyContent="center" spacing={10}>
          <Stack spacing={1.5}>
            <Skeleton variant="text" width={110} />
            {rows(2, 240)}
          </Stack>
          <Skeleton variant="rounded" width={240} height={96} />
          <Stack spacing={1.5} sx={{ display: { xs: "none", lg: "flex" } }}>
            <Skeleton variant="text" width={80} />
            {rows(3, 240)}
          </Stack>
        </Stack>
        <Stack direction="row" justifyContent="center" spacing={12}>
          <Stack spacing={2}>
            <Skeleton variant="text" width={120} />
            <Stack direction="row" spacing={3}>{circles(2)}</Stack>
          </Stack>
          <Stack spacing={2}>
            <Skeleton variant="text" width={120} />
            <Stack direction="row" spacing={3}>{circles(2)}</Stack>
          </Stack>
        </Stack>
      </Stack>
    </Card>
  );
}
