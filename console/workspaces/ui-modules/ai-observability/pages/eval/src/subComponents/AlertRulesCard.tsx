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

import { useMemo } from "react";
import {
  Card,
  CardContent,
  Chip,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  Typography,
} from "@wso2/oxygen-ui";
import type {
  MonitorEvaluator,
  MonitorLatestRun,
} from "@agent-management-platform/types";
import { getMean } from "../utils/monitorScoreUtils";
import { percentText } from "../utils/monitorFormUtils";
import ScoreChip from "./ScoreChip";

interface AlertRulesCardProps {
  /** The monitor's evaluators; those with a rule are listed. */
  evaluators: MonitorEvaluator[];
  channels: string[];
  /** The last ended run, as Agent Manager holds it. */
  latestRun?: MonitorLatestRun;
  /** Means are scores, shown only to users who may read them. */
  showMeans: boolean;
}

/** Each evaluator's alert rule, next to the latest run's mean. */
export default function AlertRulesCard({
  evaluators,
  channels,
  latestRun,
  showMeans,
}: AlertRulesCardProps) {
  // The run's totals name evaluators by their name in the monitor.
  const means = useMemo(
    () => new Map((latestRun?.scores ?? []).map((s) => [s.evaluatorName, getMean(s)])),
    [latestRun],
  );

  return (
    <Card variant="outlined">
      <CardContent>
        <Stack spacing={1.5}>
          <Typography variant="subtitle1">Alert rules</Typography>
          <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
            <Typography variant="body2" color="text.secondary">
              Notifications go to
            </Typography>
            {channels.map((name) => (
              <Chip key={name} size="small" label={name} />
            ))}
          </Stack>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>Evaluator</TableCell>
                <TableCell>Alert below</TableCell>
                {showMeans && <TableCell>Latest run mean</TableCell>}
              </TableRow>
            </TableHead>
            <TableBody>
              {evaluators.map((evaluator) => {
                if (evaluator.alertBelow === undefined) {
                  return null;
                }
                const rule = evaluator.alertBelow;
                const mean = means.get(evaluator.displayName) ?? null;
                // Compared in millionths, as Agent Manager compares them.
                const under =
                  mean !== null && Math.round(mean * 1e6) < Math.round(rule * 1e6);
                return (
                  <TableRow key={evaluator.identifier}>
                    <TableCell>{evaluator.displayName}</TableCell>
                    <TableCell>{`${percentText(rule)}%`}</TableCell>
                    {showMeans && (
                      <TableCell>
                        {!latestRun ? (
                          <Typography variant="body2" color="text.secondary">
                            No run yet
                          </Typography>
                        ) : mean === null ? (
                          <Typography variant="body2" color="text.secondary">
                            No mean
                          </Typography>
                        ) : (
                          <Stack direction="row" spacing={1} alignItems="center">
                            <ScoreChip score={mean} />
                            {under && (
                              <Chip size="small" color="warning" label="Under the rule" />
                            )}
                          </Stack>
                        )}
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </Stack>
      </CardContent>
    </Card>
  );
}
