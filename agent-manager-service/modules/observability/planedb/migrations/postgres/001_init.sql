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
