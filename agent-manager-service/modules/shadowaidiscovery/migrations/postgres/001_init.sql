-- Code generated from modules/shadowaidiscovery/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_shadow_ai_discovery_connections (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    name VARCHAR(255) NOT NULL,
    name_key VARCHAR(255) NOT NULL,
    provider VARCHAR(32) NOT NULL,
    config JSONB NOT NULL,
    secret_hints JSONB NOT NULL,
    last_tested_at TIMESTAMPTZ,
    last_test_result JSONB,
    last_upload_at TIMESTAMPTZ,
    created_by VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_connections PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_connections_org_id_name_key UNIQUE (org_id, name_key),
    CONSTRAINT uq_mod_shadow_ai_discovery_connections_org_id_id UNIQUE (org_id, id)
);

CREATE TABLE mod_shadow_ai_discovery_scans (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    status VARCHAR(20) NOT NULL,
    results JSONB NOT NULL,
    findings_count INTEGER NOT NULL,
    requested_by VARCHAR(255),
    claimed_by VARCHAR(255),
    claimed_until TIMESTAMPTZ,
    attempts INTEGER NOT NULL,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    options JSONB NOT NULL,
    inventory_upload BOOLEAN NOT NULL,
    end_reason VARCHAR(20),
    scan_token_sha256 BYTEA,
    publish_body_sha256 BYTEA,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scans PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_scans_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_1 CHECK (status IN ('pending', 'queued', 'running', 'succeeded', 'partial', 'failed')),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_2 CHECK (end_reason IN ('expired', 'cancelled', 'superseded'))
);
CREATE INDEX idx_mod_shadow_ai_discovery_scans_org_id_created_at ON mod_shadow_ai_discovery_scans (org_id, created_at);
CREATE INDEX idx_mod_shadow_ai_discovery_scans_status_claimed_until ON mod_shadow_ai_discovery_scans (status, claimed_until);

CREATE TABLE mod_shadow_ai_discovery_findings (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    connection_id UUID NOT NULL,
    provider VARCHAR(32) NOT NULL,
    kind VARCHAR(32) NOT NULL,
    external_id VARCHAR(700) NOT NULL,
    display_name VARCHAR(512),
    scope VARCHAR(512),
    state VARCHAR(64),
    owner_hint JSONB NOT NULL,
    attributes JSONB NOT NULL,
    related JSONB NOT NULL,
    provider_created_at TIMESTAMPTZ,
    first_seen_at TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    last_scan_id UUID,
    present BOOLEAN NOT NULL,
    linked_agent_id UUID,
    onboarded_at TIMESTAMPTZ,
    onboarded_by VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_findings PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_findings_org_id_connection__88ae4653 UNIQUE (org_id, connection_id, kind, external_id),
    CONSTRAINT uq_mod_shadow_ai_discovery_findings_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_shadow_ai_discovery_findings_org_id_connection_id FOREIGN KEY (org_id, connection_id) REFERENCES mod_shadow_ai_discovery_connections (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_shadow_ai_discovery_findings_org_id_provider_k_959c91e3 ON mod_shadow_ai_discovery_findings (org_id, provider, kind, external_id);
CREATE INDEX idx_mod_shadow_ai_discovery_findings_org_id_linked_agent_id ON mod_shadow_ai_discovery_findings (org_id, linked_agent_id);

CREATE TABLE mod_shadow_ai_discovery_finding_signals (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    finding_id UUID NOT NULL,
    code VARCHAR(128) NOT NULL,
    source VARCHAR(255) NOT NULL,
    observed JSONB NOT NULL,
    scan_id UUID,
    detected_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_finding_signals PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_finding_signals_finding_id__51a13bbc UNIQUE (finding_id, code, source),
    CONSTRAINT fk_mod_shadow_ai_discovery_finding_signals_org_id_finding_id FOREIGN KEY (org_id, finding_id) REFERENCES mod_shadow_ai_discovery_findings (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_shadow_ai_discovery_scan_findings (
    org_id UUID NOT NULL,
    scan_id UUID NOT NULL,
    finding_id UUID NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scan_findings PRIMARY KEY (scan_id, finding_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_findings_org_id_finding_id FOREIGN KEY (org_id, finding_id) REFERENCES mod_shadow_ai_discovery_findings (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_findings_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id)
);
CREATE INDEX idx_mod_shadow_ai_discovery_scan_findings_finding_id ON mod_shadow_ai_discovery_scan_findings (finding_id);

CREATE TABLE mod_shadow_ai_discovery_scan_connections (
    org_id UUID NOT NULL,
    scan_id UUID NOT NULL,
    connection_id UUID NOT NULL,
    position INTEGER NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scan_connections PRIMARY KEY (scan_id, connection_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_connections_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_shadow_ai_discovery_scan_connections_connection_id ON mod_shadow_ai_discovery_scan_connections (connection_id);

CREATE TABLE mod_shadow_ai_discovery_active_scans (
    org_id UUID NOT NULL,
    scan_id UUID NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_active_scans PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_active_scans_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id) ON DELETE CASCADE
);
