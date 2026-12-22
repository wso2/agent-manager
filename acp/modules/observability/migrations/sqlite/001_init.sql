-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_plane_states (
    plane_id TEXT NOT NULL,
    seq INTEGER NOT NULL,
    seen_at TIMESTAMP,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_plane_states PRIMARY KEY (plane_id)
);

CREATE TABLE mod_observability_plane_messages (
    id TEXT NOT NULL,
    plane_id TEXT NOT NULL,
    seq INTEGER NOT NULL,
    kind TEXT NOT NULL,
    body TEXT NOT NULL,
    expires_at TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_plane_messages PRIMARY KEY (id),
    CONSTRAINT ck_mod_observability_plane_messages_1 CHECK (json_valid(body))
);
CREATE INDEX idx_mod_observability_plane_messages_plane_id_seq ON mod_observability_plane_messages (plane_id, seq);

CREATE TABLE mod_observability_key_requests (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    slot INTEGER NOT NULL,
    plane_id TEXT NOT NULL,
    sealed_key TEXT,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_key_requests PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_key_requests_org_id_slot UNIQUE (org_id, slot)
);
CREATE INDEX idx_mod_observability_key_requests_created_at ON mod_observability_key_requests (created_at);

CREATE TABLE mod_observability_reports (
    instance TEXT NOT NULL,
    store TEXT NOT NULL,
    store_reachable INTEGER,
    newest_span TIMESTAMP,
    keys_age_seconds INTEGER NOT NULL,
    error TEXT NOT NULL,
    runner_asked_age_seconds INTEGER,
    runs_waiting INTEGER,
    reported_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_reports PRIMARY KEY (instance),
    CONSTRAINT ck_mod_observability_reports_1 CHECK (store_reachable IS NULL OR store_reachable IN (0, 1))
);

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
    name TEXT NOT NULL,
    identifier TEXT NOT NULL,
    display_name TEXT NOT NULL,
    config TEXT NOT NULL,
    alert_below_ppm INTEGER,
    CONSTRAINT pk_mod_observability_monitor_evaluators PRIMARY KEY (monitor_id, sort_order),
    CONSTRAINT uq_mod_observability_monitor_evaluators_monitor_id_name UNIQUE (monitor_id, name),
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
    api_key_header TEXT NOT NULL,
    has_api_key INTEGER NOT NULL,
    updated_by TEXT NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_judge_connections PRIMARY KEY (org_id),
    CONSTRAINT ck_mod_observability_judge_connections_1 CHECK (has_api_key IN (0, 1))
);

CREATE TABLE mod_observability_last_runs (
    org_id TEXT NOT NULL,
    monitor_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    state TEXT NOT NULL,
    trace_start TIMESTAMP NOT NULL,
    trace_end TIMESTAMP NOT NULL,
    started_at TIMESTAMP,
    completed_at TIMESTAMP NOT NULL,
    error TEXT,
    totals TEXT NOT NULL,
    received_at TIMESTAMP NOT NULL,
    next_run_at TIMESTAMP,
    CONSTRAINT pk_mod_observability_last_runs PRIMARY KEY (monitor_id),
    CONSTRAINT fk_mod_observability_last_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_last_runs_1 CHECK (json_valid(totals)),
    CONSTRAINT ck_mod_observability_last_runs_2 CHECK (state IN ('success', 'failed'))
);

CREATE TABLE mod_observability_planes (
    id TEXT NOT NULL,
    name TEXT NOT NULL,
    owner_org_id TEXT NOT NULL,
    otlp_endpoint TEXT NOT NULL,
    gateway_otlp_endpoint TEXT NOT NULL,
    controller_url TEXT NOT NULL,
    credential_id TEXT NOT NULL,
    subject TEXT NOT NULL,
    connected_by TEXT,
    connected_at TIMESTAMP NOT NULL,
    first_opened_at TIMESTAMP,
    join_code_hash TEXT,
    join_code_expires_at TIMESTAMP,
    store TEXT,
    store_reachable INTEGER,
    newest_span TIMESTAMP,
    report_error TEXT,
    reported_at TIMESTAMP,
    CONSTRAINT pk_mod_observability_planes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_planes_owner_org_id UNIQUE (owner_org_id),
    CONSTRAINT uq_mod_observability_planes_subject UNIQUE (subject),
    CONSTRAINT ck_mod_observability_planes_1 CHECK (store_reachable IS NULL OR store_reachable IN (0, 1))
);

CREATE TABLE mod_observability_plane_orgs (
    org_id TEXT NOT NULL,
    plane_id TEXT NOT NULL,
    org_handle TEXT,
    joined_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_plane_orgs PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_observability_plane_orgs_plane_id FOREIGN KEY (plane_id) REFERENCES mod_observability_planes (id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_observability_plane_orgs_plane_id ON mod_observability_plane_orgs (plane_id);
