-- Code generated from modules/observability/planedb/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_copy_state (
    part TEXT NOT NULL,
    seq INTEGER NOT NULL,
    CONSTRAINT pk_mod_observability_copy_state PRIMARY KEY (part)
);
INSERT INTO mod_observability_copy_state (part, seq) VALUES ('settings', 0);

CREATE TABLE mod_observability_copy_evaluators (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    identifier TEXT NOT NULL,
    kind TEXT NOT NULL,
    level TEXT NOT NULL,
    source TEXT NOT NULL,
    CONSTRAINT pk_mod_observability_copy_evaluators PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_copy_evaluators_org_id_identifier UNIQUE (org_id, identifier)
);

CREATE TABLE mod_observability_copy_monitors (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    interval_minutes INTEGER,
    trace_start TIMESTAMP,
    trace_end TIMESTAMP,
    sampling_ppm INTEGER NOT NULL,
    started INTEGER NOT NULL,
    evaluators TEXT NOT NULL,
    next_run_at TIMESTAMP,
    started_at TIMESTAMP,
    CONSTRAINT pk_mod_observability_copy_monitors PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_copy_monitors_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_copy_monitors_1 CHECK (started IN (0, 1)),
    CONSTRAINT ck_mod_observability_copy_monitors_2 CHECK (json_valid(evaluators))
);
CREATE INDEX idx_mod_observability_copy_monitors_org_id_agent_id ON mod_observability_copy_monitors (org_id, agent_id);
CREATE INDEX idx_mod_observability_copy_monitors_next_run_at ON mod_observability_copy_monitors (next_run_at);

CREATE TABLE mod_observability_copy_judges (
    org_id TEXT NOT NULL,
    base_url TEXT NOT NULL,
    model TEXT NOT NULL,
    sealed_api_key TEXT,
    CONSTRAINT pk_mod_observability_copy_judges PRIMARY KEY (org_id)
);

CREATE TABLE mod_observability_runs (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    monitor_id TEXT NOT NULL,
    trace_start TIMESTAMP NOT NULL,
    trace_end TIMESTAMP NOT NULL,
    evaluators TEXT NOT NULL,
    state TEXT NOT NULL,
    attempts INTEGER NOT NULL,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    started_at TIMESTAMP,
    completed_at TIMESTAMP,
    error TEXT,
    reported INTEGER NOT NULL,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_runs PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_runs_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_observability_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_copy_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_runs_1 CHECK (json_valid(evaluators)),
    CONSTRAINT ck_mod_observability_runs_2 CHECK (reported IN (0, 1)),
    CONSTRAINT ck_mod_observability_runs_3 CHECK (state IN ('pending', 'running', 'success', 'failed'))
);
CREATE INDEX idx_mod_observability_runs_monitor_id_created_at ON mod_observability_runs (monitor_id, created_at);
CREATE INDEX idx_mod_observability_runs_state_created_at ON mod_observability_runs (state, created_at);
CREATE INDEX idx_mod_observability_runs_monitor_id_state ON mod_observability_runs (monitor_id, state);
CREATE INDEX idx_mod_observability_runs_monitor_id_trace_end ON mod_observability_runs (monitor_id, trace_end);
CREATE INDEX idx_mod_observability_runs_reported_completed_at ON mod_observability_runs (reported, completed_at);

CREATE TABLE mod_observability_run_totals (
    org_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    span_label TEXT NOT NULL,
    hour TIMESTAMP NOT NULL,
    identifier TEXT NOT NULL,
    level TEXT NOT NULL,
    total INTEGER NOT NULL,
    skipped INTEGER NOT NULL,
    failed INTEGER NOT NULL,
    mean_ppm INTEGER,
    CONSTRAINT pk_mod_observability_run_totals PRIMARY KEY (run_id, display_name, span_label, hour),
    CONSTRAINT fk_mod_observability_run_totals_org_id_run_id FOREIGN KEY (org_id, run_id) REFERENCES mod_observability_runs (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_observability_locks (
    name TEXT NOT NULL,
    owner TEXT,
    expires_at TIMESTAMP,
    CONSTRAINT pk_mod_observability_locks PRIMARY KEY (name)
);
INSERT INTO mod_observability_locks (name) VALUES ('scheduler');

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
