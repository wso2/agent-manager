-- Evaluation scores, one row per score of a trace or a span. org_id,
-- project_id and agent_id come from the run's lease; every query filters on
-- org_id first. The sort key is a score's identity: a score written again
-- for the same monitor, evaluator, trace and span replaces the stored one,
-- the engine keeps the row with the newest created_at, and every read uses
-- FINAL so it never returns both. The key starts with org_id, agent_id and
-- evaluator, so one agent's scores by one evaluator are one range, and the
-- daily partitions by trace start narrow that to a time window. score is
-- NULL when the evaluator skipped. The retention TTL, on trace_start as the
-- spans' is on Timestamp, comes from config and is set by amp migrate.
CREATE TABLE IF NOT EXISTS amp_scores
(
    `org_id` LowCardinality(String),
    `project_id` String CODEC(ZSTD(1)),
    `agent_id` String CODEC(ZSTD(1)),
    `monitor_id` String CODEC(ZSTD(1)),
    `run_id` String CODEC(ZSTD(1)),
    `evaluator` String CODEC(ZSTD(1)),
    `level` LowCardinality(String),
    `trace_id` String CODEC(ZSTD(1)),
    `span_id` String CODEC(ZSTD(1)),
    `score` Nullable(Float64) CODEC(ZSTD(1)),
    `explanation` String CODEC(ZSTD(1)),
    `skip_reason` String CODEC(ZSTD(1)),
    `span_label` String CODEC(ZSTD(1)),
    `trace_start` DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),
    `created_at` DateTime64(9, 'UTC') DEFAULT now64(9) CODEC(Delta(8), ZSTD(1)),
    INDEX idx_trace_id trace_id TYPE bloom_filter(0.001) GRANULARITY 1,
    INDEX idx_run_id run_id TYPE bloom_filter(0.001) GRANULARITY 1
)
ENGINE = ReplacingMergeTree(created_at)
PARTITION BY toDate(trace_start)
ORDER BY (org_id, agent_id, evaluator, monitor_id, trace_id, span_id)
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1
