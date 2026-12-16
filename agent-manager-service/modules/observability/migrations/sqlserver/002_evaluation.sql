-- Code generated from modules/observability/schema/002_evaluation.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_evaluators (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    identifier NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NOT NULL,
    version NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    kind NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    level NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    config_schema NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    tags NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_evaluators PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_evaluators_org_id_identifier UNIQUE (org_id, identifier),
    CONSTRAINT uq_mod_observability_evaluators_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_evaluators_1 CHECK (LEN(CONCAT(CAST(identifier AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_evaluators_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_evaluators_3 CHECK (LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512),
    CONSTRAINT ck_mod_observability_evaluators_4 CHECK (LEN(CONCAT(CAST(version AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_observability_evaluators_5 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_observability_evaluators_6 CHECK (LEN(CONCAT(CAST(level AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_observability_evaluators_7 CHECK (ISJSON(config_schema, VALUE) = 1),
    CONSTRAINT ck_mod_observability_evaluators_8 CHECK (ISJSON(tags, VALUE) = 1),
    CONSTRAINT ck_mod_observability_evaluators_9 CHECK (LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_evaluators_10 CHECK (kind IN ('code', 'llm_judge')),
    CONSTRAINT ck_mod_observability_evaluators_11 CHECK (level IN ('trace', 'agent', 'llm'))
);

CREATE TABLE mod_observability_monitors (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NOT NULL,
    kind NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    interval_minutes INT NULL,
    trace_start DATETIMEOFFSET(6) NULL,
    trace_end DATETIMEOFFSET(6) NULL,
    sampling_ppm INT NOT NULL,
    started BIT NOT NULL,
    alert_channels NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_monitors PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_monitors_org_id_agent_id_name UNIQUE (org_id, agent_id, name),
    CONSTRAINT uq_mod_observability_monitors_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_observability_monitors_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_mod_observability_monitors_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_monitors_3 CHECK (LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512),
    CONSTRAINT ck_mod_observability_monitors_4 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_observability_monitors_5 CHECK (ISJSON(alert_channels, VALUE) = 1),
    CONSTRAINT ck_mod_observability_monitors_6 CHECK (LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_monitors_7 CHECK (kind IN ('future', 'past')),
    CONSTRAINT ck_mod_observability_monitors_8 CHECK (sampling_ppm BETWEEN 1 AND 1000000)
);

CREATE TABLE mod_observability_monitor_evaluators (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    monitor_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    sort_order INT NOT NULL,
    identifier NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    config NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    alert_below_ppm INT NULL,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_display_name UNIQUE (monitor_id, display_name),
    CONSTRAINT fk_mod_observability_monitor_evaluators_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_monitor_evaluators_1 CHECK (LEN(CONCAT(CAST(identifier AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_monitor_evaluators_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_monitor_evaluators_3 CHECK (ISJSON(config, VALUE) = 1),
    CONSTRAINT ck_mod_observability_monitor_evaluators_4 CHECK (alert_below_ppm BETWEEN 1 AND 1000000)
);
CREATE INDEX idx_mod_observability_monitor_evaluators_org_id_identifier ON mod_observability_monitor_evaluators (org_id, identifier);

CREATE TABLE mod_observability_judge_connections (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    base_url NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    model NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    has_api_key BIT NOT NULL,
    updated_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_judge_connections PRIMARY KEY (org_id),
    CONSTRAINT ck_mod_observability_judge_connections_1 CHECK (LEN(CONCAT(CAST(base_url AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mod_observability_judge_connections_2 CHECK (LEN(CONCAT(CAST(model AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_judge_connections_3 CHECK (LEN(CONCAT(CAST(updated_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
