-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_plane_states (
    plane_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    seq BIGINT NOT NULL,
    seen_at DATETIMEOFFSET(6) NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_plane_states PRIMARY KEY (plane_id),
    CONSTRAINT ck_mod_observability_plane_states_1 CHECK (LEN(CONCAT(CAST(plane_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64)
);

CREATE TABLE mod_observability_plane_messages (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    plane_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    seq BIGINT NOT NULL,
    kind NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    body NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    expires_at DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_plane_messages PRIMARY KEY (id),
    CONSTRAINT ck_mod_observability_plane_messages_1 CHECK (LEN(CONCAT(CAST(plane_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_observability_plane_messages_2 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_observability_plane_messages_3 CHECK (ISJSON(body, VALUE) = 1)
);
CREATE INDEX idx_mod_observability_plane_messages_plane_id_seq ON mod_observability_plane_messages (plane_id, seq);

CREATE TABLE mod_observability_key_requests (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    slot INT NOT NULL,
    plane_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    sealed_key NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_key_requests PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_key_requests_org_id_slot UNIQUE (org_id, slot),
    CONSTRAINT ck_mod_observability_key_requests_1 CHECK (LEN(CONCAT(CAST(plane_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64)
);
CREATE INDEX idx_mod_observability_key_requests_created_at ON mod_observability_key_requests (created_at);

CREATE TABLE mod_observability_reports (
    instance NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    store NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    store_reachable BIT NULL,
    newest_span DATETIMEOFFSET(6) NULL,
    keys_age_seconds INT NOT NULL,
    error NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    runner_asked_age_seconds INT NULL,
    runs_waiting INT NULL,
    reported_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_reports PRIMARY KEY NONCLUSTERED (instance),
    CONSTRAINT ck_mod_observability_reports_1 CHECK (LEN(CONCAT(CAST(instance AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_reports_2 CHECK (LEN(CONCAT(CAST(store AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_observability_reports_3 CHECK (LEN(CONCAT(CAST(error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32)
);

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
    name NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    identifier NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    config NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    alert_below_ppm INT NULL,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_name UNIQUE (monitor_id, name),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_display_name UNIQUE (monitor_id, display_name),
    CONSTRAINT fk_mod_observability_monitor_evaluators_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_monitor_evaluators_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_mod_observability_monitor_evaluators_2 CHECK (LEN(CONCAT(CAST(identifier AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_monitor_evaluators_3 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_monitor_evaluators_4 CHECK (ISJSON(config, VALUE) = 1),
    CONSTRAINT ck_mod_observability_monitor_evaluators_5 CHECK (alert_below_ppm BETWEEN 1 AND 1000000)
);
CREATE INDEX idx_mod_observability_monitor_evaluators_org_id_identifier ON mod_observability_monitor_evaluators (org_id, identifier);

CREATE TABLE mod_observability_judge_connections (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    base_url NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    model NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    api_key_header NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    has_api_key BIT NOT NULL,
    updated_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_judge_connections PRIMARY KEY (org_id),
    CONSTRAINT ck_mod_observability_judge_connections_1 CHECK (LEN(CONCAT(CAST(base_url AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mod_observability_judge_connections_2 CHECK (LEN(CONCAT(CAST(model AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_judge_connections_3 CHECK (LEN(CONCAT(CAST(api_key_header AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_observability_judge_connections_4 CHECK (LEN(CONCAT(CAST(updated_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_observability_last_runs (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    monitor_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    run_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    state NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    trace_start DATETIMEOFFSET(6) NOT NULL,
    trace_end DATETIMEOFFSET(6) NOT NULL,
    started_at DATETIMEOFFSET(6) NULL,
    completed_at DATETIMEOFFSET(6) NOT NULL,
    error NVARCHAR(2048) COLLATE Latin1_General_100_BIN2 NULL,
    totals NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    received_at DATETIMEOFFSET(6) NOT NULL,
    next_run_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_mod_observability_last_runs PRIMARY KEY (monitor_id),
    CONSTRAINT fk_mod_observability_last_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_last_runs_1 CHECK (LEN(CONCAT(CAST(state AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_observability_last_runs_2 CHECK (error IS NULL OR LEN(CONCAT(CAST(error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1024),
    CONSTRAINT ck_mod_observability_last_runs_3 CHECK (ISJSON(totals, VALUE) = 1),
    CONSTRAINT ck_mod_observability_last_runs_4 CHECK (state IN ('success', 'failed'))
);

CREATE TABLE mod_observability_planes (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    owner_org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    otlp_endpoint NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_otlp_endpoint NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    controller_url NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    credential_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    subject NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    connected_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    connected_at DATETIMEOFFSET(6) NOT NULL,
    first_opened_at DATETIMEOFFSET(6) NULL,
    join_code_hash NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    join_code_expires_at DATETIMEOFFSET(6) NULL,
    store NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    store_reachable BIT NULL,
    newest_span DATETIMEOFFSET(6) NULL,
    report_error NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NULL,
    reported_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_mod_observability_planes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_planes_owner_org_id UNIQUE (owner_org_id),
    CONSTRAINT uq_mod_observability_planes_subject UNIQUE (subject),
    CONSTRAINT ck_mod_observability_planes_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_observability_planes_2 CHECK (LEN(CONCAT(CAST(otlp_endpoint AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mod_observability_planes_3 CHECK (LEN(CONCAT(CAST(gateway_otlp_endpoint AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mod_observability_planes_4 CHECK (LEN(CONCAT(CAST(controller_url AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mod_observability_planes_5 CHECK (LEN(CONCAT(CAST(subject AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_planes_6 CHECK (connected_by IS NULL OR LEN(CONCAT(CAST(connected_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_planes_7 CHECK (join_code_hash IS NULL OR LEN(CONCAT(CAST(join_code_hash AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_observability_planes_8 CHECK (store IS NULL OR LEN(CONCAT(CAST(store AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_observability_planes_9 CHECK (report_error IS NULL OR LEN(CONCAT(CAST(report_error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32)
);

CREATE TABLE mod_observability_plane_orgs (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    plane_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    joined_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_plane_orgs PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_observability_plane_orgs_plane_id FOREIGN KEY (plane_id) REFERENCES mod_observability_planes (id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_plane_orgs_1 CHECK (org_handle IS NULL OR LEN(CONCAT(CAST(org_handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_observability_plane_orgs_plane_id ON mod_observability_plane_orgs (plane_id);
