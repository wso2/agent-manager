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

import React from "react";
import {
  Alert,
  Box,
  Card,
  CardContent,
  Chip,
  Divider,
  Stack,
  Typography,
  LinearProgress,
  useTheme,
} from "@wso2/oxygen-ui";
import { Activity } from "@wso2/oxygen-ui-icons-react";
import { type EvaluationLevel } from "@agent-management-platform/types";
import { LEVEL_CONFIG, levelChipSx } from "./levelConfig";
import { scoreColor } from "./ScoreChip";

export interface LevelSummary {
  level: EvaluationLevel;
  evaluatorCount: number;
  uniqueCount: number;
  totalEvaluations: number;
  skippedCount: number;
}

interface EvaluationSummaryCardProps {
  levels: LevelSummary[];
  averageScore: number | null;
  title?: string;
  /** Evaluators that ran but produced no score; the average leaves them out. */
  unscoredEvaluators?: string[];
}

const EvaluationSummaryCard: React.FC<EvaluationSummaryCardProps> = ({
  levels,
  averageScore,
  title = "Evaluation Summary",
  unscoredEvaluators = [],
}) => {
  const theme = useTheme();
  const isDark = theme.palette.mode === "dark";
  const totalEvaluations = levels.reduce((s, l) => s + l.totalEvaluations, 0);
  const averageScoreValue =
    averageScore !== null ? `${(averageScore * 100).toFixed(2)}%` : "–";
  const averageScoreProgress =
    averageScore !== null ? Math.round(averageScore * 100) : 0;

  return (
    <Card variant="outlined">
      <CardContent>
        <Typography variant="subtitle1">{title}</Typography>
        {levels.length === 0 ? (
          <Box
            display="flex"
            flexDirection="column"
            alignItems="center"
            justifyContent="center"
            py={4}
            gap={1}
          >
            <Activity size={36} />
            <Typography variant="body2" fontWeight={500}>
              No evaluation data
            </Typography>
            <Typography
              variant="caption"
              color="text.secondary"
              textAlign="center"
            >
              Scores will appear here once evaluations complete.
            </Typography>
          </Box>
        ) : (
          <Stack direction="row" spacing={2}>
            <Stack spacing={1} width="40%">
              <Typography variant="caption" color="text.secondary">
                Average Score
              </Typography>
              <Stack spacing={2}>
                <Typography
                  variant="h3"
                  sx={
                    averageScore !== null
                      ? { color: scoreColor(averageScore) }
                      : undefined
                  }
                >
                  {averageScoreValue}
                </Typography>
                <LinearProgress
                  variant="determinate"
                  value={averageScoreProgress}
                  sx={
                    averageScore !== null
                      ? {
                          "& .MuiLinearProgress-bar": {
                            backgroundColor: scoreColor(averageScore),
                          },
                        }
                      : undefined
                  }
                />
              </Stack>
              <Typography variant="caption" color="text.secondary">
                {totalEvaluations.toLocaleString()} total evaluations
              </Typography>
            </Stack>
            <Divider orientation="vertical" flexItem />
            <Stack spacing={1.5} flex={1}>
              {levels.map((lvl) => {
                const cfg = LEVEL_CONFIG[lvl.level];
                const skipPct =
                  lvl.totalEvaluations > 0
                    ? ((lvl.skippedCount / lvl.totalEvaluations) * 100).toFixed(
                        1,
                      )
                    : "0";
                return (
                  <Stack
                    key={lvl.level}
                    direction="row"
                    alignItems="center"
                    spacing={1.5}
                  >
                    <Chip
                      label={cfg.label}
                      size="small"
                      sx={{
                        ...levelChipSx(cfg, isDark),
                        fontSize: "0.75rem",
                        height: 24,
                        minWidth: 80,
                      }}
                    />
                    <Stack spacing={0} flex={1}>
                      <Stack
                        direction="row"
                        alignItems="baseline"
                        spacing={0.5}
                      >
                        <Typography
                          variant="body1"
                          fontWeight={500}
                          sx={{ fontSize: "1.1rem" }}
                        >
                          {lvl.uniqueCount.toLocaleString()}
                        </Typography>
                        <Typography variant="caption" color="text.secondary">
                          {cfg.unit}
                        </Typography>
                      </Stack>
                      <Typography variant="caption" color="text.secondary">
                        {lvl.evaluatorCount} evaluator
                        {lvl.evaluatorCount !== 1 ? "s" : ""}
                        {lvl.skippedCount > 0
                          ? ` \u00b7 ${skipPct}% skipped`
                          : ""}
                      </Typography>
                    </Stack>
                  </Stack>
                );
              })}
            </Stack>
          </Stack>
        )}
        {unscoredEvaluators.length > 0 && (
          <Alert severity="warning" sx={{ mt: 2 }}>
            {unscoredEvaluators.join(", ")} produced no scores: every evaluation was skipped,
            so the average leaves{" "}
            {unscoredEvaluators.length === 1 ? "it" : "them"} out. Open a trace&apos;s score to
            see why; an LLM judge is skipped when the judge connection can&apos;t reach its model.
          </Alert>
        )}
      </CardContent>
    </Card>
  );
};

export default EvaluationSummaryCard;
