-- Code generated from modules/observability/planedb/schema/003_scores.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_scores (
    org_id UUID NOT NULL,
    monitor_id UUID NOT NULL,
    evaluator VARCHAR(128) NOT NULL,
    trace_id VARCHAR(64) NOT NULL,
    span_id VARCHAR(64) NOT NULL,
    project_id UUID NOT NULL,
    agent_id UUID NOT NULL,
    run_id UUID NOT NULL,
    level VARCHAR(16) NOT NULL,
    score_ppm INTEGER,
    explanation TEXT NOT NULL,
    skip_reason TEXT NOT NULL,
    span_label VARCHAR(256) NOT NULL,
    trace_start TIMESTAMPTZ NOT NULL,
    trace_minute TIMESTAMPTZ NOT NULL,
    scored_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_scores PRIMARY KEY (org_id, monitor_id, evaluator, trace_id, span_id)
);
CREATE INDEX idx_mod_observability_scores_org_id_trace_id ON mod_observability_scores (org_id, trace_id);
CREATE INDEX idx_mod_observability_scores_run_id_evaluator_trace_id_span_id ON mod_observability_scores (run_id, evaluator, trace_id, span_id);
CREATE INDEX idx_mod_observability_scores_org_id_agent_id_trace_start ON mod_observability_scores (org_id, agent_id, trace_start);
CREATE INDEX idx_mod_observability_scores_monitor_id_trace_start ON mod_observability_scores (monitor_id, trace_start);
CREATE INDEX idx_mod_observability_scores_trace_start ON mod_observability_scores (trace_start);
