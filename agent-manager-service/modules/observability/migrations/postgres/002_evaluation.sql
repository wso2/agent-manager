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
    started BOOLEAN NOT NULL,
    alert_channels JSONB NOT NULL,
    created_by VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_monitors PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_monitors_org_id_agent_id_name UNIQUE (org_id, agent_id, name),
    CONSTRAINT uq_mod_observability_monitors_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_monitors_1 CHECK (kind IN ('future', 'past')),
    CONSTRAINT ck_mod_observability_monitors_2 CHECK (sampling_ppm BETWEEN 1 AND 1000000)
);

CREATE TABLE mod_observability_monitor_evaluators (
    org_id UUID NOT NULL,
    monitor_id UUID NOT NULL,
    sort_order INTEGER NOT NULL,
    identifier VARCHAR(128) NOT NULL,
    display_name VARCHAR(128) NOT NULL,
    config JSONB NOT NULL,
    alert_below_ppm INTEGER,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_display_name UNIQUE (monitor_id, display_name),
    CONSTRAINT fk_mod_observability_monitor_evaluators_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_monitor_evaluators_1 CHECK (alert_below_ppm BETWEEN 1 AND 1000000)
);
CREATE INDEX idx_mod_observability_monitor_evaluators_org_id_identifier ON mod_observability_monitor_evaluators (org_id, identifier);

CREATE TABLE mod_observability_judge_connections (
    org_id UUID NOT NULL,
    base_url VARCHAR(2048) NOT NULL,
    model VARCHAR(255) NOT NULL,
    has_api_key BOOLEAN NOT NULL,
    updated_by VARCHAR(255) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_judge_connections PRIMARY KEY (org_id)
);
