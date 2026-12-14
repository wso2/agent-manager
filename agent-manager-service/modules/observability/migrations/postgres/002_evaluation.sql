-- Code generated from modules/observability/schema/002_evaluation.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_evaluators (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    identifier VARCHAR(128) NOT NULL,
    display_name VARCHAR(128) NOT NULL,
    description VARCHAR(512) NOT NULL,
    version VARCHAR(16) NOT NULL,
    kind VARCHAR(16) NOT NULL,
    level VARCHAR(16) NOT NULL,
    source TEXT NOT NULL,
    config_schema JSONB NOT NULL,
    tags JSONB NOT NULL,
    created_by VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_evaluators PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_evaluators_org_id_identifier UNIQUE (org_id, identifier),
    CONSTRAINT uq_mod_observability_evaluators_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_evaluators_1 CHECK (kind IN ('code', 'llm_judge')),
    CONSTRAINT ck_mod_observability_evaluators_2 CHECK (level IN ('trace', 'agent', 'llm'))
);

CREATE TABLE mod_observability_monitors (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    project_id UUID NOT NULL,
    agent_id UUID NOT NULL,
    name VARCHAR(63) NOT NULL,
    display_name VARCHAR(128) NOT NULL,
    description VARCHAR(512) NOT NULL,
    kind VARCHAR(16) NOT NULL,
    interval_minutes INTEGER,
    trace_start TIMESTAMPTZ,
    trace_end TIMESTAMPTZ,
    sampling_ppm INTEGER NOT NULL,
    next_run_at TIMESTAMPTZ,
    created_by VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_monitors PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_monitors_org_id_agent_id_name UNIQUE (org_id, agent_id, name),
    CONSTRAINT uq_mod_observability_monitors_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_monitors_1 CHECK (kind IN ('future', 'past')),
    CONSTRAINT ck_mod_observability_monitors_2 CHECK (sampling_ppm BETWEEN 1 AND 1000000)
);
CREATE INDEX idx_mod_observability_monitors_next_run_at ON mod_observability_monitors (next_run_at);

CREATE TABLE mod_observability_monitor_evaluators (
    org_id UUID NOT NULL,
    monitor_id UUID NOT NULL,
    sort_order INTEGER NOT NULL,
    identifier VARCHAR(128) NOT NULL,
    display_name VARCHAR(128) NOT NULL,
    config JSONB NOT NULL,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_display_name UNIQUE (monitor_id, display_name),
    CONSTRAINT fk_mod_observability_monitor_evaluators_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_observability_monitor_evaluators_org_id_identifier ON mod_observability_monitor_evaluators (org_id, identifier);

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
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_runs PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_runs_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_observability_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_runs_1 CHECK (state IN ('pending', 'running', 'success', 'failed'))
);
CREATE INDEX idx_mod_observability_runs_monitor_id_created_at ON mod_observability_runs (monitor_id, created_at);
CREATE INDEX idx_mod_observability_runs_state_created_at ON mod_observability_runs (state, created_at);
CREATE INDEX idx_mod_observability_runs_monitor_id_state ON mod_observability_runs (monitor_id, state);
CREATE INDEX idx_mod_observability_runs_monitor_id_trace_end ON mod_observability_runs (monitor_id, trace_end);

CREATE TABLE mod_observability_run_totals (
    org_id UUID NOT NULL,
    run_id UUID NOT NULL,
    display_name VARCHAR(128) NOT NULL,
    identifier VARCHAR(128) NOT NULL,
    level VARCHAR(16) NOT NULL,
    total INTEGER NOT NULL,
    skipped INTEGER NOT NULL,
    failed INTEGER NOT NULL,
    mean_ppm INTEGER,
    CONSTRAINT pk_mod_observability_run_totals PRIMARY KEY (run_id, display_name),
    CONSTRAINT fk_mod_observability_run_totals_org_id_run_id FOREIGN KEY (org_id, run_id) REFERENCES mod_observability_runs (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_observability_judge_connections (
    org_id UUID NOT NULL,
    base_url VARCHAR(2048) NOT NULL,
    model VARCHAR(255) NOT NULL,
    has_api_key BOOLEAN NOT NULL,
    updated_by VARCHAR(255) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_judge_connections PRIMARY KEY (org_id)
);

CREATE TABLE mod_observability_score_deletes (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    agent_id UUID NOT NULL,
    monitor_id UUID NOT NULL,
    due_at TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL,
    claimed_by VARCHAR(64),
    claimed_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_score_deletes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_score_deletes_org_id_monitor_id UNIQUE (org_id, monitor_id)
);
CREATE INDEX idx_mod_observability_score_deletes_due_at ON mod_observability_score_deletes (due_at);

CREATE TABLE mod_observability_locks (
    name VARCHAR(128) NOT NULL,
    owner VARCHAR(255),
    expires_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_observability_locks PRIMARY KEY (name)
);
INSERT INTO mod_observability_locks (name) VALUES ('scheduler');

CREATE TABLE mod_observability_runner_reports (
    org_id VARCHAR(255) NOT NULL,
    instance VARCHAR(255) NOT NULL,
    runner VARCHAR(16) NOT NULL,
    reported_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_runner_reports PRIMARY KEY (org_id, instance)
);
