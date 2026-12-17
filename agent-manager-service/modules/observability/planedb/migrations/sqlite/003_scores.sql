-- Code generated from modules/observability/planedb/schema/003_scores.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_scores (
    org_id TEXT NOT NULL,
    monitor_id TEXT NOT NULL,
    evaluator TEXT NOT NULL,
    trace_id TEXT NOT NULL,
    span_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    level TEXT NOT NULL,
    score_ppm INTEGER,
    explanation TEXT NOT NULL,
    skip_reason TEXT NOT NULL,
    span_label TEXT NOT NULL,
    trace_start TIMESTAMP NOT NULL,
    trace_minute TIMESTAMP NOT NULL,
    scored_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_scores PRIMARY KEY (org_id, monitor_id, evaluator, trace_id, span_id)
);
CREATE INDEX idx_mod_observability_scores_org_id_trace_id ON mod_observability_scores (org_id, trace_id);
CREATE INDEX idx_mod_observability_scores_run_id_evaluator_trace_id_span_id ON mod_observability_scores (run_id, evaluator, trace_id, span_id);
CREATE INDEX idx_mod_observability_scores_org_id_agent_id_trace_start ON mod_observability_scores (org_id, agent_id, trace_start);
CREATE INDEX idx_mod_observability_scores_monitor_id_trace_start ON mod_observability_scores (monitor_id, trace_start);
CREATE INDEX idx_mod_observability_scores_trace_start ON mod_observability_scores (trace_start);
