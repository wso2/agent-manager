-- Code generated from modules/observability/planedb/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_copy_state (
    part VARCHAR(64) NOT NULL,
    seq BIGINT NOT NULL,
    CONSTRAINT pk_mod_observability_copy_state PRIMARY KEY (part)
);
INSERT INTO mod_observability_copy_state (part, seq) VALUES ('settings', 0);

CREATE TABLE mod_observability_copy_evaluators (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    identifier VARCHAR(128) NOT NULL,
    kind VARCHAR(16) NOT NULL,
    level VARCHAR(16) NOT NULL,
    source TEXT NOT NULL,
    CONSTRAINT pk_mod_observability_copy_evaluators PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_copy_evaluators_org_id_identifier UNIQUE (org_id, identifier)
);

CREATE TABLE mod_observability_copy_monitors (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    project_id UUID NOT NULL,
    agent_id UUID NOT NULL,
    name VARCHAR(63) NOT NULL,
    kind VARCHAR(16) NOT NULL,
    interval_minutes INTEGER,
    trace_start TIMESTAMPTZ,
    trace_end TIMESTAMPTZ,
    sampling_ppm INTEGER NOT NULL,
    started BOOLEAN NOT NULL,
    evaluators JSONB NOT NULL,
    next_run_at TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_observability_copy_monitors PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_copy_monitors_org_id_id UNIQUE (org_id, id)
);
CREATE INDEX idx_mod_observability_copy_monitors_org_id_agent_id ON mod_observability_copy_monitors (org_id, agent_id);
CREATE INDEX idx_mod_observability_copy_monitors_next_run_at ON mod_observability_copy_monitors (next_run_at);

CREATE TABLE mod_observability_copy_judges (
    org_id UUID NOT NULL,
    base_url VARCHAR(2048) NOT NULL,
    model VARCHAR(255) NOT NULL,
    sealed_api_key TEXT,
    CONSTRAINT pk_mod_observability_copy_judges PRIMARY KEY (org_id)
);

CREATE TABLE mod_observability_runs (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    monitor_id UUID NOT NULL,
    trace_start TIMESTAMPTZ NOT NULL,
    trace_end TIMESTAMPTZ NOT NULL,
    evaluators JSONB NOT NULL,
    state VARCHAR(16) NOT NULL,
    attempts INTEGER NOT NULL,
    claimed_by VARCHAR(64),
    claimed_until TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    error VARCHAR(1024),
    reported BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_runs PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_runs_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_observability_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_copy_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_runs_1 CHECK (state IN ('pending', 'running', 'success', 'failed'))
);
CREATE INDEX idx_mod_observability_runs_monitor_id_created_at ON mod_observability_runs (monitor_id, created_at);
CREATE INDEX idx_mod_observability_runs_state_created_at ON mod_observability_runs (state, created_at);
CREATE INDEX idx_mod_observability_runs_monitor_id_state ON mod_observability_runs (monitor_id, state);
CREATE INDEX idx_mod_observability_runs_monitor_id_trace_end ON mod_observability_runs (monitor_id, trace_end);
CREATE INDEX idx_mod_observability_runs_reported_completed_at ON mod_observability_runs (reported, completed_at);

CREATE TABLE mod_observability_run_totals (
    org_id UUID NOT NULL,
    run_id UUID NOT NULL,
    display_name VARCHAR(128) NOT NULL,
    span_label VARCHAR(256) NOT NULL,
    hour TIMESTAMPTZ NOT NULL,
    identifier VARCHAR(128) NOT NULL,
    level VARCHAR(16) NOT NULL,
    total INTEGER NOT NULL,
    skipped INTEGER NOT NULL,
    failed INTEGER NOT NULL,
    mean_ppm INTEGER,
    CONSTRAINT pk_mod_observability_run_totals PRIMARY KEY (run_id, display_name, span_label, hour),
    CONSTRAINT fk_mod_observability_run_totals_org_id_run_id FOREIGN KEY (org_id, run_id) REFERENCES mod_observability_runs (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_observability_locks (
    name VARCHAR(128) NOT NULL,
    owner VARCHAR(255),
    expires_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_observability_locks PRIMARY KEY (name)
);
INSERT INTO mod_observability_locks (name) VALUES ('scheduler');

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
