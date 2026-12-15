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
