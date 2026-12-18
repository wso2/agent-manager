-- The span table of the OTel collector's clickhouse exporter, which runs with
-- create_schema off and writes its own columns as they are. org_id,
-- project_id and agent_id are materialized from the agent-manager/* resource
-- attributes on each span; every query filters on org_id first. The
-- retention TTL comes from config and is set by amp migrate.
CREATE TABLE IF NOT EXISTS otel_traces
(
    `Timestamp` DateTime64(9) CODEC(Delta(8), ZSTD(1)),
    `TraceId` String CODEC(ZSTD(1)),
    `SpanId` String CODEC(ZSTD(1)),
    `ParentSpanId` String CODEC(ZSTD(1)),
    `TraceState` String CODEC(ZSTD(1)),
    `SpanName` LowCardinality(String) CODEC(ZSTD(1)),
    `SpanKind` LowCardinality(String) CODEC(ZSTD(1)),
    `ServiceName` LowCardinality(String) CODEC(ZSTD(1)),
    `ResourceAttributes` Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    `ScopeName` String CODEC(ZSTD(1)),
    `ScopeVersion` String CODEC(ZSTD(1)),
    `SpanAttributes` Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    `Duration` UInt64 CODEC(ZSTD(1)),
    `StatusCode` LowCardinality(String) CODEC(ZSTD(1)),
    `StatusMessage` String CODEC(ZSTD(1)),
    `Events.Timestamp` Array(DateTime64(9)) CODEC(ZSTD(1)),
    `Events.Name` Array(LowCardinality(String)) CODEC(ZSTD(1)),
    `Events.Attributes` Array(Map(LowCardinality(String), String)) CODEC(ZSTD(1)),
    `Links.TraceId` Array(String) CODEC(ZSTD(1)),
    `Links.SpanId` Array(String) CODEC(ZSTD(1)),
    `Links.TraceState` Array(String) CODEC(ZSTD(1)),
    `Links.Attributes` Array(Map(LowCardinality(String), String)) CODEC(ZSTD(1)),
    `org_id` LowCardinality(String) MATERIALIZED ResourceAttributes['agent-manager/org-id'],
    `project_id` String MATERIALIZED ResourceAttributes['agent-manager/project-uid'] CODEC(ZSTD(1)),
    `agent_id` String MATERIALIZED ResourceAttributes['agent-manager/agent-uid'] CODEC(ZSTD(1)),
    INDEX idx_trace_id TraceId TYPE bloom_filter(0.001) GRANULARITY 1,
    INDEX idx_project_id project_id TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_res_attr_key mapKeys(ResourceAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_res_attr_value mapValues(ResourceAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_span_attr_key mapKeys(SpanAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_span_attr_value mapValues(SpanAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_duration Duration TYPE minmax GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY toDate(Timestamp)
ORDER BY (org_id, agent_id, toDateTime(Timestamp), TraceId)
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;

-- Evaluation scores, one row per organization, monitor, evaluator, trace and
-- scored span; span_id is empty for a trace's own score. observability-controller's
-- run worker inserts them as the scorer login, and every query filters on
-- org_id first. The sort key is a score's identity: of the rows of one key the
-- engine keeps the one with the newest run_created_at, the time the run was
-- made, so a rerun's score replaces an older run's whichever is saved last,
-- and saving a batch again leaves the same rows. Every read uses FINAL, so it
-- never returns a replaced row. score is NULL when the evaluator skipped or
-- failed, and skip_reason then says why. The daily partitions by trace start
-- narrow a read to its window; the retention TTL, on trace_start as the spans'
-- is on Timestamp, comes from config and is set by amp migrate.
CREATE TABLE IF NOT EXISTS amp_scores
(
    `org_id` LowCardinality(String),
    `project_id` String CODEC(ZSTD(1)),
    `agent_id` String CODEC(ZSTD(1)),
    `monitor_id` String CODEC(ZSTD(1)),
    `run_id` String CODEC(ZSTD(1)),
    `run_created_at` DateTime64(6, 'UTC') CODEC(Delta(8), ZSTD(1)),
    `evaluator` String CODEC(ZSTD(1)),
    `level` LowCardinality(String),
    `trace_id` String CODEC(ZSTD(1)),
    `span_id` String CODEC(ZSTD(1)),
    `score` Nullable(Float64) CODEC(ZSTD(1)),
    `explanation` String CODEC(ZSTD(1)),
    `skip_reason` String CODEC(ZSTD(1)),
    `span_label` String CODEC(ZSTD(1)),
    `trace_start` DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),
    `scored_at` DateTime64(6, 'UTC') CODEC(Delta(8), ZSTD(1)),
    INDEX idx_trace_id trace_id TYPE bloom_filter(0.001) GRANULARITY 1
)
ENGINE = ReplacingMergeTree(run_created_at)
PARTITION BY toDate(trace_start)
ORDER BY (org_id, agent_id, monitor_id, evaluator, trace_id, span_id)
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;
