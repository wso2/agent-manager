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

import { Box, Card, CircularProgress, type SxProps, type Theme } from "@wso2/oxygen-ui";

export interface AgentMapLoadingProps {
  /** Canvas height, as on AgentMap. */
  height?: number;
  /** As on AgentMap. */
  fill?: boolean;
  sx?: SxProps<Theme>;
}

// AgentMap's header and divider, so the card keeps its height when the map replaces it.
const HEADER_HEIGHT = 41;

/** AgentMap while its data loads: the same card at the same height, with a spinner. */
export function AgentMapLoading({ height = 640, fill = false, sx }: AgentMapLoadingProps) {
  return (
    <Card
      variant="outlined"
      sx={[
        { overflow: "hidden" },
        fill && { flex: 1, display: "flex", flexDirection: "column" },
        ...(Array.isArray(sx) ? sx : [sx]),
      ]}
    >
      <Box
        sx={{
          display: "grid",
          placeItems: "center",
          ...(fill
            ? { flex: 1, minHeight: height + HEADER_HEIGHT }
            : { height: height + HEADER_HEIGHT }),
        }}
      >
        <CircularProgress aria-label="Loading the agent map" />
      </Box>
    </Card>
  );
}
