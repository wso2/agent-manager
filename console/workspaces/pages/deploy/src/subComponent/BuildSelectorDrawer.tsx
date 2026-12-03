/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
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

import { useRef } from "react";
import { Box, Chip, Stack, Typography } from "@wso2/oxygen-ui";
import { Clock, GitCommit, Hammer } from "@wso2/oxygen-ui-icons-react";
import { IconTile, RadioMark, SelectionDrawer } from "@agent-management-platform/views";
import { format, isValid, parseISO } from "date-fns";

const formatBuildDate = (value: string): string => {
  const date = parseISO(value);
  return isValid(date) ? format(date, "dd MMM yyyy HH:mm:ss") : "—";
};

type Build = BuildSelectorDrawerProps["builds"][number];

export interface BuildSelectorDrawerProps {
  open: boolean;
  onClose: () => void;
  /** Completed builds, newest first: the first one is marked Latest. */
  builds: Array<{
    buildName: string;
    // Builds from the API carry the commit in buildParameters.
    buildParameters?: { commitId?: string };
    startedAt: string;
    status?: string;
  }>;
  selectedBuild: string;
  onSelectBuild: (buildName: string) => void;
}

/**
 * Picks the build to deploy, in the same searchable card list as the LLM service picker:
 * choosing a build selects it and closes the drawer in one step.
 */
export function BuildSelectorDrawer({
  open,
  onClose,
  builds,
  selectedBuild,
  onSelectBuild,
}: BuildSelectorDrawerProps) {
  // SelectionDrawer closes itself right after a pick. onSelectBuild already closes the drawer
  // in the same URL update; a second close from the stale URL would drop the new selection.
  const pickedRef = useRef(false);
  const latestBuildName = builds[0]?.buildName;

  return (
    <SelectionDrawer<Build>
      open={open}
      onClose={() => {
        if (pickedRef.current) {
          pickedRef.current = false;
          return;
        }
        onClose();
      }}
      icon={<Hammer size={24} />}
      title="Select Build"
      description="Choose a build to deploy. Only completed builds are available."
      searchPlaceholder="Search by build name or commit"
      items={builds}
      getItemKey={(build) => build.buildName}
      isItemSelected={(build) => build.buildName === selectedBuild}
      matchesSearch={(build, query) =>
        build.buildName.toLowerCase().includes(query) ||
        (build.buildParameters?.commitId ?? "").toLowerCase().includes(query)
      }
      onSelect={(build) => {
        pickedRef.current = true;
        onSelectBuild(build.buildName);
      }}
      getItemAriaLabel={(build, selected) =>
        `${build.buildName}${selected ? ", selected build" : ""}`
      }
      renderItem={(build, selected) => (
        <BuildOption
          build={build}
          selected={selected}
          isLatest={build.buildName === latestBuildName}
        />
      )}
      emptyState={{
        title: "No completed builds",
        description: "Trigger a build on the Build page; it shows here once it completes.",
      }}
      searchEmptyState={{
        title: "No builds match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    />
  );
}

/** One build as a selection card: tile, name, then its commit and start time. */
function BuildOption({
  build,
  selected,
  isLatest,
}: {
  build: Build;
  selected: boolean;
  isLatest: boolean;
}) {
  return (
    <Stack direction="row" alignItems="center" spacing={1.5} sx={{ width: "100%" }}>
      <IconTile selected={selected} size={40}>
        <Hammer size={20} />
      </IconTile>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Stack direction="row" alignItems="center" spacing={1} sx={{ minWidth: 0 }}>
          <Typography variant="subtitle2" sx={{ fontWeight: 500 }} noWrap>
            {build.buildName}
          </Typography>
          {isLatest && <Chip label="Latest" size="small" color="success" variant="outlined" />}
        </Stack>
        <Stack
          direction="row"
          alignItems="center"
          flexWrap="wrap"
          useFlexGap
          columnGap={2}
          rowGap={0.25}
          sx={{ mt: 0.5, color: "text.secondary" }}
        >
          <Stack direction="row" alignItems="center" spacing={0.5}>
            <GitCommit size={14} />
            <Typography variant="caption" sx={{ fontFamily: "monospace" }}>
              {/* Eight characters, as the build card shows it. */}
              {build.buildParameters?.commitId?.substring(0, 8) || "No commit"}
            </Typography>
          </Stack>
          <Stack direction="row" alignItems="center" spacing={0.5}>
            <Clock size={12} />
            <Typography variant="caption">{formatBuildDate(build.startedAt)}</Typography>
          </Stack>
        </Stack>
      </Box>
      <RadioMark selected={selected} />
    </Stack>
  );
}
