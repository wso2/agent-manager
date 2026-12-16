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
    started INTEGER NOT NULL,
    alert_channels TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_monitors PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_monitors_org_id_agent_id_name UNIQUE (org_id, agent_id, name),
    CONSTRAINT uq_mod_observability_monitors_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_monitors_1 CHECK (started IN (0, 1)),
    CONSTRAINT ck_mod_observability_monitors_2 CHECK (json_valid(alert_channels)),
    CONSTRAINT ck_mod_observability_monitors_3 CHECK (kind IN ('future', 'past')),
    CONSTRAINT ck_mod_observability_monitors_4 CHECK (sampling_ppm BETWEEN 1 AND 1000000)
);

CREATE TABLE mod_observability_monitor_evaluators (
    org_id TEXT NOT NULL,
    monitor_id TEXT NOT NULL,
    sort_order INTEGER NOT NULL,
    identifier TEXT NOT NULL,
    display_name TEXT NOT NULL,
    config TEXT NOT NULL,
    alert_below_ppm INTEGER,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_display_name UNIQUE (monitor_id, display_name),
    CONSTRAINT fk_mod_observability_monitor_evaluators_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_monitor_evaluators_1 CHECK (json_valid(config)),
    CONSTRAINT ck_mod_observability_monitor_evaluators_2 CHECK (alert_below_ppm BETWEEN 1 AND 1000000)
);
CREATE INDEX idx_mod_observability_monitor_evaluators_org_id_identifier ON mod_observability_monitor_evaluators (org_id, identifier);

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
