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
import type { TraceOverview } from "@agent-management-platform/types";
import type { TraceColumn } from "../traceColumns";
import { TracesTable } from "./TracesTable";

export interface TracesViewProps {
  // Data props
  traces: TraceOverview[];
  isLoading?: boolean;
  selectedTrace: string | null;
  isLoadingMore?: boolean;
  hasMore?: boolean;
  hasActiveFilters?: boolean;
  loadError?: Error | null;
  visibleColumns?: TraceColumn[];
  sortOrder?: "asc" | "desc";
  showScores?: boolean;

  // Handlers
  onTraceSelect: (traceId: string) => void;
  onLoadMore?: () => Promise<boolean | undefined>;
  onConversationSelect?: (conversationId: string) => void;
  onSortOrderChange?: (sortOrder: "asc" | "desc") => void;
}

export const TracesView: React.FC<TracesViewProps> = ({
  traces,
  isLoading = false,
  selectedTrace,
  isLoadingMore = false,
  hasMore = false,
  hasActiveFilters = false,
  loadError,
  visibleColumns,
  sortOrder,
  showScores,
  onTraceSelect,
  onLoadMore,
  onConversationSelect,
  onSortOrderChange,
}) => {
  return (
    <>
      <TracesTable
        isLoading={isLoading}
        traces={traces}
        onTraceSelect={onTraceSelect}
        selectedTrace={selectedTrace}
        isLoadingMore={isLoadingMore}
        hasMore={hasMore}
        hasActiveFilters={hasActiveFilters}
        visibleColumns={visibleColumns}
        loadError={loadError}
        onLoadMore={onLoadMore}
        onConversationSelect={onConversationSelect}
        sortOrder={sortOrder}
        onSortOrderChange={onSortOrderChange}
        showScores={showScores}
      />
    </>
  );
};
