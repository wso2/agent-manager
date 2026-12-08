/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { format } from "date-fns";
import type { LogLevel, LogEntry } from "@agent-management-platform/types";
import {
    Box,
    CircularProgress,
    IconButton,
    ListingTable,
    Skeleton,
    Stack,
    Tooltip,
    useTheme,
} from "@wso2/oxygen-ui";
import {
  TextWrap,
  AlertCircle,
  ArrowDown,
  Logs,
} from "@wso2/oxygen-ui-icons-react";

export interface LogsPanelProps {
    logs?: LogEntry[];
    isLoading?: boolean;
    error?: unknown;
    isLoadingUp?: boolean;
    isLoadingDown?: boolean;
    hasMoreUp?: boolean;
    hasMoreDown?: boolean;
    onLoadUp?: () => void;
    onLoadDown?: () => void;
    /** With `onSortOrderChange`, makes the Timestamp header a sort toggle, as on Traces. */
    sortOrder?: "asc" | "desc";
    onSortOrderChange?: (sortOrder: "asc" | "desc") => void;
    showTimestamp?: boolean;
    showLogLevel?: boolean;
    maxHeight?: string | number;
    emptyState?: {
        title: string;
        description?: string;
        illustration?: ReactNode;
    };
}

const getLogLevel = (logLevel: LogLevel | string): "info" | "warning" | "error" | "debug" | "unknown" => {
    if (logLevel === "ERROR") return "error";
    if (logLevel === "WARN" || logLevel === "WARNING") return "warning";
    if (logLevel === "INFO") return "info";
    if (logLevel === "DEBUG") return "debug";
    return "unknown";
};

const LEVEL_COLOR_TOKENS: Record<string, string> = {
    error: "error.main",
    warning: "warning.main",
    info: "info.main",
    debug: "text.disabled",
    unknown: "text.disabled",
};


const MONO_FONT = "'JetBrains Mono', 'Fira Code', 'Cascadia Code', 'Consolas', monospace";
const MONO_FONT_SIZE = "0.75rem";


const ROW_HEIGHT = "2rem";

/** Ragged widths so the placeholder reads as log output, not as blocks. */
const SKELETON_LINE_WIDTHS = ["82%", "64%", "91%", "45%", "76%", "88%", "58%", "70%"];
const TS_WIDTH = "11rem";
const LV_WIDTH = "6rem";

function SortArrow({ className }: { className?: string }) {
    return <ArrowDown size={14} className={className} />;
}

interface LogsPanelHeaderProps {
    showTimestamp: boolean;
    showLogLevel: boolean;
    wrap: boolean;
    /** Shows the line-wrap toggle; left out while there are no rows to wrap. */
    onWrapToggle?: () => void;
    sortOrder?: "asc" | "desc";
    onSortOrderChange?: (sortOrder: "asc" | "desc") => void;
}

/**
 * The listing table's own header, so logs read like the other listings (Traces).
 * Fixed layout keeps its first columns as wide as the rows' grid columns below.
 */
const LogsPanelHeader = ({
    showTimestamp, showLogLevel, wrap, onWrapToggle, sortOrder, onSortOrderChange,
}: LogsPanelHeaderProps) => (
    // A stable scrollbar gutter on both the header and the rows (below) keeps the
    // header as wide as the rows when the rows show a classic scrollbar.
    <Box sx={{ flexShrink: 0, overflow: "hidden", scrollbarGutter: "stable" }}>
        <ListingTable sx={{ tableLayout: "fixed" }}>
            <ListingTable.Head>
                <ListingTable.Row>
                    {showTimestamp && (
                        <ListingTable.Cell sx={{ width: TS_WIDTH, whiteSpace: "nowrap" }}>
                            {sortOrder && onSortOrderChange ? (
                                <ListingTable.SortLabel
                                    active
                                    // The rows are drawn reversed, so newest-first
                                    // ("desc") reads oldest-to-newest down the
                                    // list; the arrow shows that visual order, as
                                    // on Traces.
                                    direction={sortOrder === "desc" ? "asc" : "desc"}
                                    IconComponent={SortArrow}
                                    onClick={() => onSortOrderChange(sortOrder === "desc" ? "asc" : "desc")}
                                >
                                    Timestamp
                                </ListingTable.SortLabel>
                            ) : (
                                "Timestamp"
                            )}
                        </ListingTable.Cell>
                    )}
                    {showLogLevel && (
                        <ListingTable.Cell sx={{ width: LV_WIDTH, whiteSpace: "nowrap" }}>
                            Level
                        </ListingTable.Cell>
                    )}
                    <ListingTable.Cell>
                        <Stack direction="row" alignItems="center" justifyContent="space-between">
                            Log
                            {onWrapToggle && (
                                <Tooltip title={wrap ? "Disable line wrap" : "Enable line wrap"}>
                                    <IconButton
                                        size="small"
                                        onClick={onWrapToggle}
                                        color={wrap ? "primary" : "default"}
                                        aria-label={wrap ? "Disable line wrap" : "Enable line wrap"}
                                        aria-pressed={wrap}
                                        // Keeps the header row as tall as a plain one.
                                        sx={{ my: -0.75 }}
                                    >
                                        <TextWrap size={16} />
                                    </IconButton>
                                </Tooltip>
                            )}
                        </Stack>
                    </ListingTable.Cell>
                </ListingTable.Row>
            </ListingTable.Head>
        </ListingTable>
    </Box>
);

interface LogsPanelRowsProps {
    entries: LogEntry[];
    wrap: boolean;
    showTimestamp: boolean;
    showLogLevel: boolean;
    isLoadingUp?: boolean;
    isLoadingDown?: boolean;
}

const LogsPanelRows = (
    { entries, wrap, showTimestamp, showLogLevel, isLoadingUp, isLoadingDown }: LogsPanelRowsProps
) => {
    const theme = useTheme();
    const gridCols = [showTimestamp && TS_WIDTH, showLogLevel && LV_WIDTH, "1fr"].filter(Boolean).join(" ");

    const loadingSpan = (key: string, label: string) => (
        <Box key={key} sx={{ gridColumn: "1 / -1", display: "flex", alignItems: "center", justifyContent: "center", gap: 1, py: 1, borderBottom: "1px solid", borderColor: "divider", fontFamily: MONO_FONT, fontSize: MONO_FONT_SIZE, color: "text.secondary" }}>
            <CircularProgress size={14} />
            {label}
        </Box>
    );

    return (
        <Box
            sx={{
                display: "grid",
                gridTemplateColumns: gridCols,
                minWidth: "100%",
                width: wrap ? "100%" : "max-content",
            }}
        >
                {isLoadingUp && loadingSpan("loading-up", "Loading older logs...")}
                {entries.map((entry, index) => {
                    const level = getLogLevel(entry.logLevel);
                    const levelColor = LEVEL_COLOR_TOKENS[level];
                    const timestamp = format(new Date(entry.timestamp), "dd/MM/yyyy HH:mm:ss");
                    const rowKey = `${entry.timestamp}-${index}`;
                    const isError = level === "error";
                    const p = (theme.vars || theme).palette;
                    const bgBase = p.background.default;
                    const errorMain = p.error.main;
                    const rowBg = isError
                        ? `color-mix(in srgb, ${errorMain} 15%, ${bgBase})` : bgBase;
                    // Sticky cells must be fully opaque to avoid bleed-through
                    // when scrolling horizontally over the log column.
                    const stickyBg = isError
                        ? `color-mix(in srgb, ${errorMain} 15%, ${bgBase})`
                        : bgBase;
                    const nonErrorHoverBg = `color-mix(in srgb, ${p.action.active} ${Math.round(theme.palette.action.hoverOpacity * 100)}%, ${bgBase})`;
                    const hoverBg = isError
                        ? `color-mix(in srgb, ${errorMain} 22%, ${bgBase})` : nonErrorHoverBg;
                    const stickyHoverBg = isError
                        ? `color-mix(in srgb, ${errorMain} 22%, ${bgBase})`
                        : nonErrorHoverBg;
                    const cellBase = {
                        display: "flex",
                        alignItems: "flex-start",
                        pt: "0.45rem",
                        pb: "0.45rem",
                        fontFamily: MONO_FONT,
                        fontSize: MONO_FONT_SIZE,
                        borderBottom: "1px solid",
                        borderColor: "divider",
                        minHeight: ROW_HEIGHT,
                        bgcolor: rowBg,
                        ".log-row:hover &": { bgcolor: hoverBg },
                    };
                    return (
                        <Box
                            key={rowKey}
                            className="log-row"
                            sx={{ display: "contents" }}
                        >
                            {showTimestamp && (
                                <Box sx={{
                                    ...cellBase, px: 2, color: "text.disabled",
                                    whiteSpace: "nowrap", position: "sticky", left: 0,
                                    zIndex: 1, bgcolor: stickyBg,
                                    ".log-row:hover &": { bgcolor: stickyHoverBg },
                                }}>
                                    {timestamp}
                                </Box>
                            )}
                            {showLogLevel && (
                                <Box sx={{
                                    ...cellBase, px: 2, color: levelColor, fontWeight: 600,
                                    whiteSpace: "nowrap", position: "sticky",
                                    left: showTimestamp ? TS_WIDTH : 0,
                                    zIndex: 1, bgcolor: stickyBg,
                                    ".log-row:hover &": { bgcolor: stickyHoverBg },
                                }}>
                                    {entry.logLevel}
                                </Box>
                            )}
                            <Box
                                component="pre"
                                sx={{
                                    ...cellBase,
                                    m: 0,
                                    px: 2,
                                    color: "text.primary",
                                    whiteSpace: wrap ? "pre-wrap" : "pre",
                                    wordBreak: "normal",
                                    overflowWrap: wrap ? "anywhere" : "normal",
                                    alignItems: "flex-start",
                                }}
                            >
                                {entry.log}
                            </Box>
                        </Box>
                    );
                })}
                {isLoadingDown && loadingSpan("loading-down", "Loading newer logs...")}
        </Box>
    );
};

const defaultEmptyState = {
    title: "No logs found",
    description: "Try adjusting your search or time range",
    illustration: <Logs size={64} />,
};

const SCROLL_THRESHOLD = 80; // px from edge to trigger load


export function LogsPanel({
    logs,
    isLoading,
    error,
    isLoadingUp,
    isLoadingDown,
    hasMoreUp,
    hasMoreDown,
    onLoadUp,
    onLoadDown,
    sortOrder,
    onSortOrderChange,
    showTimestamp = true,
    showLogLevel = true,
    maxHeight = "calc(100vh - 340px)",
    emptyState,
}: LogsPanelProps) {
    const scrollContainerRef = useRef<HTMLDivElement>(null);
    const resolvedEmptyState = emptyState ?? defaultEmptyState;
    const hasInitializedRef = useRef(false);
    const [wrap, setWrap] = useState(true);

    useEffect(() => {
        if (!scrollContainerRef.current || !logs || logs.length === 0) return;
        if (hasInitializedRef.current) return;
        hasInitializedRef.current = true;
        scrollContainerRef.current.scrollTop = scrollContainerRef.current.scrollHeight;
    }, [logs]);

    const handleScroll = useCallback(() => {
        const el = scrollContainerRef.current;
        if (!el) return;
        if (onLoadUp && hasMoreUp !== false && !isLoadingUp && el.scrollTop <= SCROLL_THRESHOLD) {
            onLoadUp();
        }
        if (onLoadDown && hasMoreDown !== false && !isLoadingDown &&
            el.scrollHeight - el.scrollTop - el.clientHeight <= SCROLL_THRESHOLD) {
            onLoadDown();
        }
    }, [onLoadUp, onLoadDown, hasMoreUp, hasMoreDown, isLoadingUp, isLoadingDown]);

    const reversedLogs = useMemo(() => (logs ? [...logs].reverse() : []), [logs]);
    const isNoLogs = !isLoading && (logs?.length ?? 0) === 0;
    const showPanel = reversedLogs.length > 0 && !isLoading;

    if (error) {
        return (
            <ListingTable.Container sx={{ width: "100%" }}>
                <ListingTable.EmptyState
                    illustration={<AlertCircle size={64} />}
                    title="Something went wrong"
                    description="Failed to retrieve logs. Please try again later."
                />
            </ListingTable.Container>
        );
    }

    return (
        // A listing card like Traces: the header always shows, and the card only takes
        // the full height when it has rows to scroll, so an empty one stays compact.
        <ListingTable.Container
            sx={{
                width: "100%",
                display: "flex",
                flexDirection: "column",
                overflow: "hidden",
                bgcolor: "background.default",
                ...((isLoading || showPanel) && { height: maxHeight, maxHeight }),
            }}
        >
            <LogsPanelHeader
                showTimestamp={showTimestamp}
                showLogLevel={showLogLevel}
                wrap={wrap}
                onWrapToggle={showPanel ? () => setWrap(v => !v) : undefined}
                sortOrder={sortOrder}
                onSortOrderChange={onSortOrderChange}
            />
            {isLoading && (
                <Stack direction="column" px={2} py={1} aria-hidden="true">
                    {SKELETON_LINE_WIDTHS.map((width, index) => (
                        <Box
                            key={index}
                            sx={{ display: "flex", alignItems: "center", minHeight: ROW_HEIGHT }}
                        >
                            <Skeleton variant="text" width={width} height={MONO_FONT_SIZE} />
                        </Box>
                    ))}
                </Stack>
            )}
            {isNoLogs && (
                <ListingTable.EmptyState
                    illustration={resolvedEmptyState.illustration}
                    title={resolvedEmptyState.title}
                    description={resolvedEmptyState.description}
                />
            )}
            {showPanel && (
                <Box
                    ref={scrollContainerRef}
                    onScroll={handleScroll}
                    sx={{
                        flex: 1,
                        overflow: "auto",
                        scrollbarGutter: "stable",
                        bgcolor: "background.default",
                    }}
                >
                    <LogsPanelRows
                        entries={reversedLogs}
                        wrap={wrap}
                        showTimestamp={showTimestamp}
                        showLogLevel={showLogLevel}
                        isLoadingUp={isLoadingUp}
                        isLoadingDown={isLoadingDown}
                    />
                </Box>
            )}
        </ListingTable.Container>
    );
}
