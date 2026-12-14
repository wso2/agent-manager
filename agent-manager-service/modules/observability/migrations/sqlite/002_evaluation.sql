-- Code generated from modules/observability/schema/002_evaluation.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_evaluators (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    identifier TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT NOT NULL,
    version TEXT NOT NULL,
    kind TEXT NOT NULL,
    level TEXT NOT NULL,
    source TEXT NOT NULL,
    config_schema TEXT NOT NULL,
    tags TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_evaluators PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_evaluators_org_id_identifier UNIQUE (org_id, identifier),
    CONSTRAINT uq_mod_observability_evaluators_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_evaluators_1 CHECK (json_valid(config_schema)),
    CONSTRAINT ck_mod_observability_evaluators_2 CHECK (json_valid(tags)),
    CONSTRAINT ck_mod_observability_evaluators_3 CHECK (kind IN ('code', 'llm_judge')),
    CONSTRAINT ck_mod_observability_evaluators_4 CHECK (level IN ('trace', 'agent', 'llm'))
);

CREATE TABLE mod_observability_monitors (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT NOT NULL,
    kind TEXT NOT NULL,
    interval_minutes INTEGER,
    trace_start TIMESTAMP,
    trace_end TIMESTAMP,
    sampling_ppm INTEGER NOT NULL,
    next_run_at TIMESTAMP,
    created_by TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_monitors PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_monitors_org_id_agent_id_name UNIQUE (org_id, agent_id, name),
    CONSTRAINT uq_mod_observability_monitors_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_monitors_1 CHECK (kind IN ('future', 'past')),
    CONSTRAINT ck_mod_observability_monitors_2 CHECK (sampling_ppm BETWEEN 1 AND 1000000)
);
CREATE INDEX idx_mod_observability_monitors_next_run_at ON mod_observability_monitors (next_run_at);

CREATE TABLE mod_observability_monitor_evaluators (
    org_id TEXT NOT NULL,
    monitor_id TEXT NOT NULL,
    sort_order INTEGER NOT NULL,
    identifier TEXT NOT NULL,
    display_name TEXT NOT NULL,
    config TEXT NOT NULL,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_display_name UNIQUE (monitor_id, display_name),
    CONSTRAINT fk_mod_observability_monitor_evaluators_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_monitor_evaluators_1 CHECK (json_valid(config))
);
CREATE INDEX idx_mod_observability_monitor_evaluators_org_id_identifier ON mod_observability_monitor_evaluators (org_id, identifier);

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
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_runs PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_runs_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_observability_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_runs_1 CHECK (json_valid(evaluators)),
    CONSTRAINT ck_mod_observability_runs_2 CHECK (state IN ('pending', 'running', 'success', 'failed'))
);
CREATE INDEX idx_mod_observability_runs_monitor_id_created_at ON mod_observability_runs (monitor_id, created_at);
CREATE INDEX idx_mod_observability_runs_state_created_at ON mod_observability_runs (state, created_at);
CREATE INDEX idx_mod_observability_runs_monitor_id_state ON mod_observability_runs (monitor_id, state);
CREATE INDEX idx_mod_observability_runs_monitor_id_trace_end ON mod_observability_runs (monitor_id, trace_end);

CREATE TABLE mod_observability_run_totals (
    org_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    identifier TEXT NOT NULL,
    level TEXT NOT NULL,
    total INTEGER NOT NULL,
    skipped INTEGER NOT NULL,
    failed INTEGER NOT NULL,
    mean_ppm INTEGER,
    CONSTRAINT pk_mod_observability_run_totals PRIMARY KEY (run_id, display_name),
    CONSTRAINT fk_mod_observability_run_totals_org_id_run_id FOREIGN KEY (org_id, run_id) REFERENCES mod_observability_runs (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_observability_judge_connections (
    org_id TEXT NOT NULL,
    base_url TEXT NOT NULL,
    model TEXT NOT NULL,
    has_api_key INTEGER NOT NULL,
    updated_by TEXT NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_judge_connections PRIMARY KEY (org_id),
    CONSTRAINT ck_mod_observability_judge_connections_1 CHECK (has_api_key IN (0, 1))
);

CREATE TABLE mod_observability_score_deletes (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    monitor_id TEXT NOT NULL,
    due_at TIMESTAMP NOT NULL,
    attempts INTEGER NOT NULL,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_score_deletes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_score_deletes_org_id_monitor_id UNIQUE (org_id, monitor_id)
);
CREATE INDEX idx_mod_observability_score_deletes_due_at ON mod_observability_score_deletes (due_at);

CREATE TABLE mod_observability_locks (
    name TEXT NOT NULL,
    owner TEXT,
    expires_at TIMESTAMP,
    CONSTRAINT pk_mod_observability_locks PRIMARY KEY (name)
);
INSERT INTO mod_observability_locks (name) VALUES ('scheduler');

CREATE TABLE mod_observability_runner_reports (
    org_id TEXT NOT NULL,
    instance TEXT NOT NULL,
    runner TEXT NOT NULL,
    reported_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_runner_reports PRIMARY KEY (org_id, instance)
);
