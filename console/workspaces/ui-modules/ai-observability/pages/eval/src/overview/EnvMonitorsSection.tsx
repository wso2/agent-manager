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

import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useScoreAccess } from "../hooks/useScoreAccess";
import { OverviewCardHeader } from "@agent-management-platform/shared-component";
import { Box, Button, Chip, Divider, Skeleton, Typography } from "@wso2/oxygen-ui";
import { MonitorCheck, Plus } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
    isQueryUnreachable,
    useListMonitors,
    useMonitorScores,
} from "@agent-management-platform/api-client";
import {
    absoluteRouteMap,
    TraceListTimeRange,
    type EvaluatorScoreSummary,
    type MonitorReadParams,
    type MonitorResponse,
} from "@agent-management-platform/types";
import { scoreBand, SCORE_GOOD } from "@agent-management-platform/views";
import { generatePath, Link } from "react-router-dom";
import { PlaneUnavailableNotice } from "../subComponents/PlaneUnavailableNotice";

interface EnvMonitorsSectionProps {
    orgId: string;
    projectId: string;
    agentId: string;
    envId: string;
}

/**
 * Where a score turns good, as a percentage: marked on each bar, and the summary counts
 * the monitors below it. The same line as on the monitors pages and trace scores.
 */
const SCORE_TARGET = SCORE_GOOD * 100;

/** Monitors listed by name; the rest still count towards the average. */
const LISTED = 5;

const monitorNav = absoluteRouteMap.children.org.children.projects.children.agents
    .children.environment.children.evaluation.children.monitor;

const getMean = (evaluators: EvaluatorScoreSummary[]): number | null => {
    const means = evaluators
        .map((e) => e.aggregations?.["mean"])
        .filter((v): v is number => typeof v === "number");
    if (means.length === 0) return null;
    return means.reduce((a, b) => a + b, 0) / means.length;
};

/** A monitor's score query: the monitor by its IDs, over the last seven days. */
const monitorScores = (orgId: string, projectId: string, monitor: MonitorResponse) => ({
    params: {
        orgName: orgId,
        projName: projectId,
        agentId: monitor.agentId,
        monitorId: monitor.id,
    } satisfies MonitorReadParams,
    query: { timeRange: TraceListTimeRange.SEVEN_DAYS },
});

/** No monitor yet: a score query that asks nothing. */
const NO_MONITOR = {
    params: { orgName: "", projName: "", agentId: undefined, monitorId: undefined },
    query: {},
};

/** A score's colour, in the bands every evaluation score uses. */
const scoreColor = (percent: number | null) =>
    percent === null ? "text.secondary" : `${scoreBand(percent / 100)}.main`;

/** A monitor's score as a percentage: undefined while loading, null when there is none. */
type Score = number | null | undefined;

/** Reads one monitor's score and reports it to the section, which averages them. */
function useReportedScore(
    orgId: string,
    projectId: string,
    monitor: MonitorResponse,
    onScore: (id: string, score: Score) => void,
): Score {
    const canReadScores = useScoreAccess();
    const { params, query } = useMemo(
        () => monitorScores(orgId, projectId, monitor),
        [orgId, projectId, monitor],
    );
    const { data, isLoading } = useMonitorScores(params, query, { enabled: canReadScores });
    const score: Score = !canReadScores
        ? null
        : isLoading
          ? undefined
          : (() => {
              const mean = data ? getMean(data.evaluators) : null;
              return mean === null ? null : mean * 100;
          })();
    useEffect(() => onScore(monitor.id, score), [onScore, monitor.id, score]);
    return score;
}

interface MonitorProps {
    monitor: MonitorResponse;
    orgId: string;
    projectId: string;
    agentId: string;
    envId: string;
    onScore: (id: string, score: Score) => void;
}

/** A monitor past the listed ones: only its score, for the average. */
const ScoreProbe: React.FC<MonitorProps> = ({ monitor, orgId, projectId, onScore }) => {
    useReportedScore(orgId, projectId, monitor, onScore);
    return null;
};

const Dot: React.FC<{ live: boolean }> = ({ live }) => (
    <Box
        aria-hidden
        sx={{
            width: 7,
            height: 7,
            borderRadius: "50%",
            flexShrink: 0,
            bgcolor: live ? "success.main" : "text.disabled",
        }}
    />
);

/** A score as a bar, with the target marked across it. */
const ScoreBar: React.FC<{ percent: number | null }> = ({ percent }) => (
    <Box sx={{ position: "relative", height: 6, borderRadius: 3, bgcolor: "action.selected" }}>
        {percent !== null && (
            <Box
                sx={{
                    position: "absolute",
                    inset: 0,
                    width: `${Math.min(Math.max(percent, 0), 100)}%`,
                    borderRadius: 3,
                    bgcolor: scoreColor(percent),
                }}
            />
        )}
        <Box
            aria-hidden
            sx={{
                position: "absolute",
                left: `${SCORE_TARGET}%`,
                top: -3,
                width: 2,
                height: 12,
                borderRadius: 1,
                bgcolor: "text.secondary",
            }}
        />
    </Box>
);

const formatPercent = (percent: Score) =>
    percent === undefined || percent === null ? "—" : `${Math.round(percent)}%`;

/**
 * One monitor: whether it is continuous or historical (named as on the monitors pages),
 * its name, and its score as a bar.
 */
const MonitorRow: React.FC<MonitorProps> = (props) => {
    const { monitor, orgId, projectId, agentId, envId, onScore } = props;
    const score = useReportedScore(orgId, projectId, monitor, onScore);
    const name = monitor.displayName || monitor.name;
    const href = generatePath(monitorNav.children.view.path, {
        orgId, projectId, agentId, envId, monitorId: monitor.name,
    });
    return (
        <Box
            component={Link}
            to={href}
            data-testid="monitor-row"
            sx={{
                display: "grid",
                gridTemplateColumns: "minmax(0, 1fr) minmax(64px, 112px) 44px",
                alignItems: "center",
                columnGap: 1.5,
                py: 0.75,
                mx: -1,
                px: 1,
                borderRadius: 1,
                color: "inherit",
                textDecoration: "none",
                "&:hover": { bgcolor: "action.hover" },
            }}
        >
            <Box display="flex" alignItems="center" gap={1} minWidth={0}>
                <Dot live={monitor.type !== "past"} />
                <Typography variant="body2" noWrap title={name}>
                    {name}
                </Typography>
            </Box>
            {score === undefined ? (
                <Skeleton variant="rounded" height={6} />
            ) : (
                <ScoreBar percent={score} />
            )}
            <Typography
                variant="body2"
                component="div"
                fontWeight={600}
                textAlign="right"
                color={scoreColor(score ?? null)}
                sx={{ fontVariantNumeric: "tabular-nums" }}
            >
                {score === undefined ? <Skeleton variant="text" width={32} /> : formatPercent(score)}
            </Typography>
        </Box>
    );
};

/**
 * In place of the scores while the agent has no monitor: what a monitor does, and for
 * those who may, a button to create one.
 */
const NoMonitors: React.FC<{ createHref?: string }> = ({ createHref }) => (
    <Box>
        <OverviewCardHeader title="Evaluations" />
        <Box
            display="flex"
            flexDirection="column"
            alignItems="center"
            textAlign="center"
            gap={1}
            py={2}
        >
            <Box
                aria-hidden
                sx={(theme) => ({
                    width: 48,
                    height: 48,
                    borderRadius: "50%",
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                    color: "primary.main",
                    bgcolor: `rgba(${theme.vars?.palette.primary.mainChannel} / 0.12)`,
                })}
            >
                <MonitorCheck size={24} />
            </Box>
            <Typography variant="subtitle1" fontWeight={600}>
                No monitors yet
            </Typography>
            <Typography variant="body2" color="text.secondary" maxWidth={280}>
                Create a monitor to score this agent&apos;s traces with evaluators and
                track its quality over time.
            </Typography>
            {createHref && (
                <Box mt={1}>
                    {/* Outlined: the overview's one primary action is the setup checklist's. */}
                    <Button
                        variant="outlined"
                        size="small"
                        startIcon={<Plus size={16} />}
                        component={Link}
                        to={createHref}
                    >
                        Create monitor
                    </Button>
                </Box>
            )}
        </Box>
    </Box>
);

const Legend: React.FC = () => (
    <Box display="flex" gap={2} mt={1}>
        {[
            { live: true, label: "Continuous" },
            { live: false, label: "Historical" },
        ].map(({ live, label }) => (
            <Box key={label} display="flex" alignItems="center" gap={0.75}>
                <Dot live={live} />
                <Typography variant="caption" color="text.secondary">
                    {label}
                </Typography>
            </Box>
        ))}
    </Box>
);

/**
 * The agent's monitors: a section of the overview's side card, above Traces. Their
 * average score over the last seven days, how many fall below the target, and each
 * monitor's score as a bar. Monitors belong to the agent, not to an environment, so
 * every environment shows the same ones. With none, it offers to create one: an agent
 * can send traces before its setup checklist is done.
 */
export const EnvMonitorsSection: React.FC<EnvMonitorsSectionProps> = ({
    orgId, projectId, agentId, envId,
}) => {
    const { data: monitorsList, isLoading, isError } = useListMonitors({
        orgName: orgId,
        projName: projectId,
        agentName: agentId,
    });
    const monitors = useMemo(() => monitorsList?.monitors ?? [], [monitorsList]);
    const canReadScores = useScoreAccess();
    const canWriteMonitors = useFeatureAccess("monitor_write");

    // The first monitor's query, shared with its row: when observability-query doesn't
    // answer, the section says so once instead of listing every monitor without a score.
    const firstMonitor = monitors[0];
    const first = useMemo(
        () => (firstMonitor ? monitorScores(orgId, projectId, firstMonitor) : NO_MONITOR),
        [orgId, projectId, firstMonitor],
    );
    const { error: firstError, refetch: refetchFirst } = useMonitorScores(
        first.params,
        first.query,
        { enabled: canReadScores && !!firstMonitor },
    );
    const planeAway = isQueryUnreachable(firstError);

    const [scores, setScores] = useState<Record<string, Score>>({});
    const onScore = useCallback((id: string, score: Score) => {
        setScores((prev) => (prev[id] === score ? prev : { ...prev, [id]: score }));
    }, []);

    const summary = useMemo(() => {
        const all = monitors.map((m) => scores[m.id]);
        if (all.some((s) => s === undefined)) return undefined;
        const known = all.filter((s): s is number => typeof s === "number");
        if (known.length === 0) return null;
        return {
            average: known.reduce((a, b) => a + b, 0) / known.length,
            below: known.filter((s) => s < SCORE_TARGET).length,
        };
    }, [monitors, scores]);

    const allMonitorsHref = generatePath(monitorNav.path, { orgId, projectId, agentId, envId });

    if (!isLoading && monitors.length === 0) {
        // A list that failed to load is not an empty one: say so, and offer no create.
        if (isError) {
            return (
                <Box role="alert">
                    <OverviewCardHeader
                        title="Evaluations"
                        actionHref={allMonitorsHref}
                        actionLabel="View all"
                    />
                    <Typography variant="body2" color="text.secondary" mt={1}>
                        Couldn&apos;t load the agent&apos;s monitors. Reload the page to try
                        again.
                    </Typography>
                </Box>
            );
        }
        return (
            <NoMonitors
                createHref={
                    canWriteMonitors
                        ? generatePath(monitorNav.children.create.path, {
                              orgId, projectId, agentId, envId,
                          })
                        : undefined
                }
            />
        );
    }

    const rowProps = { orgId, projectId, agentId, envId, onScore };

    return (
        <Box>
            <OverviewCardHeader
                title="Evaluations"
                actionHref={allMonitorsHref}
                actionLabel="View all"
            />
            {isLoading ? (
                <Box mt={1}>
                    <Skeleton variant="text" width={120} height={48} />
                    {[1, 2, 3].map((i) => <Skeleton key={i} variant="text" height={28} />)}
                </Box>
            ) : planeAway ? (
                <PlaneUnavailableNotice compact onRetry={() => void refetchFirst()} />
            ) : (
                <>
                    {canReadScores && (
                        <>
                            <Box display="flex" alignItems="center" gap={1.5} mt={0.5}>
                                <Box display="flex" alignItems="baseline" gap={1} flex={1}>
                                    {summary === undefined ? (
                                        <Skeleton variant="text" width={72} height={48} />
                                    ) : (
                                        <Typography variant="h4" component="p" fontWeight={700}>
                                            {formatPercent(summary?.average ?? null)}
                                        </Typography>
                                    )}
                                    <Typography variant="body2" color="text.secondary">
                                        average
                                    </Typography>
                                </Box>
                                {summary && summary.below > 0 && (
                                    <Chip
                                        size="small"
                                        color="warning"
                                        label={`${summary.below} below ${SCORE_TARGET}%`}
                                    />
                                )}
                            </Box>
                            <Divider sx={{ my: 1.5 }} />
                        </>
                    )}
                    {monitors.slice(0, LISTED).map((monitor) => (
                        <MonitorRow key={monitor.id} monitor={monitor} {...rowProps} />
                    ))}
                    {monitors.slice(LISTED).map((monitor) => (
                        <ScoreProbe key={monitor.id} monitor={monitor} {...rowProps} />
                    ))}
                    {monitors.length > LISTED && (
                        <Typography variant="caption" color="text.secondary" display="block" mt={0.5}>
                            {`+${monitors.length - LISTED} more`}
                        </Typography>
                    )}
                    <Legend />
                </>
            )}
        </Box>
    );
};
