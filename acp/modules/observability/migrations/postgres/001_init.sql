-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_plane_states (
    plane_id VARCHAR(64) NOT NULL,
    seq BIGINT NOT NULL,
    seen_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_plane_states PRIMARY KEY (plane_id)
);

CREATE TABLE mod_observability_plane_messages (
    id UUID NOT NULL,
    plane_id VARCHAR(64) NOT NULL,
    seq BIGINT NOT NULL,
    kind VARCHAR(64) NOT NULL,
    body JSONB NOT NULL,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_plane_messages PRIMARY KEY (id)
);
CREATE INDEX idx_mod_observability_plane_messages_plane_id_seq ON mod_observability_plane_messages (plane_id, seq);

CREATE TABLE mod_observability_key_requests (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    slot INTEGER NOT NULL,
    plane_id VARCHAR(64) NOT NULL,
    sealed_key TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_key_requests PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_key_requests_org_id_slot UNIQUE (org_id, slot)
);
CREATE INDEX idx_mod_observability_key_requests_created_at ON mod_observability_key_requests (created_at);

CREATE TABLE mod_observability_reports (
    instance VARCHAR(255) NOT NULL,
    store VARCHAR(64) NOT NULL,
    store_reachable BOOLEAN,
    newest_span TIMESTAMPTZ,
    keys_age_seconds INTEGER NOT NULL,
    error VARCHAR(32) NOT NULL,
    runner_asked_age_seconds INTEGER,
    runs_waiting INTEGER,
    reported_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_reports PRIMARY KEY (instance)
);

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
    name VARCHAR(63) NOT NULL,
    identifier VARCHAR(128) NOT NULL,
    display_name VARCHAR(128) NOT NULL,
    config JSONB NOT NULL,
    alert_below_ppm INTEGER,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_name UNIQUE (monitor_id, name),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_display_name UNIQUE (monitor_id, display_name),
    CONSTRAINT fk_mod_observability_monitor_evaluators_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_monitor_evaluators_1 CHECK (alert_below_ppm BETWEEN 1 AND 1000000)
);
CREATE INDEX idx_mod_observability_monitor_evaluators_org_id_identifier ON mod_observability_monitor_evaluators (org_id, identifier);

CREATE TABLE mod_observability_judge_connections (
    org_id UUID NOT NULL,
    base_url VARCHAR(2048) NOT NULL,
    model VARCHAR(255) NOT NULL,
    api_key_header VARCHAR(64) NOT NULL,
    has_api_key BOOLEAN NOT NULL,
    updated_by VARCHAR(255) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_judge_connections PRIMARY KEY (org_id)
);

CREATE TABLE mod_observability_last_runs (
    org_id UUID NOT NULL,
    monitor_id UUID NOT NULL,
    run_id UUID NOT NULL,
    state VARCHAR(16) NOT NULL,
    trace_start TIMESTAMPTZ NOT NULL,
    trace_end TIMESTAMPTZ NOT NULL,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ NOT NULL,
    error VARCHAR(1024),
    totals JSONB NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    next_run_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_observability_last_runs PRIMARY KEY (monitor_id),
    CONSTRAINT fk_mod_observability_last_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_last_runs_1 CHECK (state IN ('success', 'failed'))
);

CREATE TABLE mod_observability_planes (
    id UUID NOT NULL,
    name VARCHAR(128) NOT NULL,
    owner_org_id UUID NOT NULL,
    otlp_endpoint VARCHAR(2048) NOT NULL,
    gateway_otlp_endpoint VARCHAR(2048) NOT NULL,
    controller_url VARCHAR(2048) NOT NULL,
    credential_id UUID NOT NULL,
    subject VARCHAR(255) NOT NULL,
    connected_by VARCHAR(255),
    connected_at TIMESTAMPTZ NOT NULL,
    first_opened_at TIMESTAMPTZ,
    join_code_hash VARCHAR(64),
    join_code_expires_at TIMESTAMPTZ,
    store VARCHAR(64),
    store_reachable BOOLEAN,
    newest_span TIMESTAMPTZ,
    report_error VARCHAR(32),
    reported_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_observability_planes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_planes_owner_org_id UNIQUE (owner_org_id),
    CONSTRAINT uq_mod_observability_planes_subject UNIQUE (subject)
);

CREATE TABLE mod_observability_plane_orgs (
    org_id UUID NOT NULL,
    plane_id UUID NOT NULL,
    org_handle VARCHAR(255),
    joined_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_plane_orgs PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_observability_plane_orgs_plane_id FOREIGN KEY (plane_id) REFERENCES mod_observability_planes (id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_observability_plane_orgs_plane_id ON mod_observability_plane_orgs (plane_id);
