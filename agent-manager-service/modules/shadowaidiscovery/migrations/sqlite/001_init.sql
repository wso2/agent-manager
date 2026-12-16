-- Code generated from modules/shadowaidiscovery/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_shadow_ai_discovery_connections (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    name TEXT NOT NULL,
    name_key TEXT NOT NULL,
    provider TEXT NOT NULL,
    config TEXT NOT NULL,
    secret_hints TEXT NOT NULL,
    last_tested_at TIMESTAMP,
    last_test_result TEXT,
    last_upload_at TIMESTAMP,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_connections PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_connections_org_id_name_key UNIQUE (org_id, name_key),
    CONSTRAINT uq_mod_shadow_ai_discovery_connections_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_1 CHECK (json_valid(config)),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_2 CHECK (json_valid(secret_hints)),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_3 CHECK (last_test_result IS NULL OR json_valid(last_test_result))
);

CREATE TABLE mod_shadow_ai_discovery_scans (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    status TEXT NOT NULL,
    results TEXT NOT NULL,
    findings_count INTEGER NOT NULL,
    requested_by TEXT,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    attempts INTEGER NOT NULL,
    started_at TIMESTAMP,
    finished_at TIMESTAMP,
    options TEXT NOT NULL,
    inventory_upload INTEGER NOT NULL,
    end_reason TEXT,
    scan_token_sha256 BLOB,
    publish_body_sha256 BLOB,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scans PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_scans_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_1 CHECK (json_valid(results)),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_2 CHECK (json_valid(options)),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_3 CHECK (inventory_upload IN (0, 1)),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_4 CHECK (status IN ('pending', 'queued', 'running', 'succeeded', 'partial', 'failed')),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_5 CHECK (end_reason IN ('expired', 'cancelled', 'superseded'))
);
CREATE INDEX idx_mod_shadow_ai_discovery_scans_org_id_created_at ON mod_shadow_ai_discovery_scans (org_id, created_at);
CREATE INDEX idx_mod_shadow_ai_discovery_scans_status_claimed_until ON mod_shadow_ai_discovery_scans (status, claimed_until);

CREATE TABLE mod_shadow_ai_discovery_findings (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    connection_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    kind TEXT NOT NULL,
    external_id TEXT NOT NULL,
    display_name TEXT,
    scope TEXT,
    state TEXT,
    owner_hint TEXT NOT NULL,
    attributes TEXT NOT NULL,
    related TEXT NOT NULL,
    provider_created_at TIMESTAMP,
    first_seen_at TIMESTAMP NOT NULL,
    last_seen_at TIMESTAMP NOT NULL,
    last_scan_id TEXT,
    present INTEGER NOT NULL,
    linked_agent_id TEXT,
    onboarded_at TIMESTAMP,
    onboarded_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_findings PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_findings_org_id_connection__88ae4653 UNIQUE (org_id, connection_id, kind, external_id),
    CONSTRAINT uq_mod_shadow_ai_discovery_findings_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_shadow_ai_discovery_findings_org_id_connection_id FOREIGN KEY (org_id, connection_id) REFERENCES mod_shadow_ai_discovery_connections (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_1 CHECK (json_valid(owner_hint)),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_2 CHECK (json_valid(attributes)),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_3 CHECK (json_valid(related)),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_4 CHECK (present IN (0, 1))
);
CREATE INDEX idx_mod_shadow_ai_discovery_findings_org_id_provider_k_959c91e3 ON mod_shadow_ai_discovery_findings (org_id, provider, kind, external_id);
CREATE INDEX idx_mod_shadow_ai_discovery_findings_org_id_linked_agent_id ON mod_shadow_ai_discovery_findings (org_id, linked_agent_id);

CREATE TABLE mod_shadow_ai_discovery_finding_signals (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    finding_id TEXT NOT NULL,
    code TEXT NOT NULL,
    source TEXT NOT NULL,
    observed TEXT NOT NULL,
    scan_id TEXT,
    detected_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_finding_signals PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_finding_signals_finding_id__51a13bbc UNIQUE (finding_id, code, source),
    CONSTRAINT fk_mod_shadow_ai_discovery_finding_signals_org_id_finding_id FOREIGN KEY (org_id, finding_id) REFERENCES mod_shadow_ai_discovery_findings (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_shadow_ai_discovery_finding_signals_1 CHECK (json_valid(observed))
);

CREATE TABLE mod_shadow_ai_discovery_scan_findings (
    org_id TEXT NOT NULL,
    scan_id TEXT NOT NULL,
    finding_id TEXT NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scan_findings PRIMARY KEY (scan_id, finding_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_findings_org_id_finding_id FOREIGN KEY (org_id, finding_id) REFERENCES mod_shadow_ai_discovery_findings (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_findings_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id)
);
CREATE INDEX idx_mod_shadow_ai_discovery_scan_findings_finding_id ON mod_shadow_ai_discovery_scan_findings (finding_id);

CREATE TABLE mod_shadow_ai_discovery_scan_connections (
    org_id TEXT NOT NULL,
    scan_id TEXT NOT NULL,
    connection_id TEXT NOT NULL,
    position INTEGER NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scan_connections PRIMARY KEY (scan_id, connection_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_connections_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_shadow_ai_discovery_scan_connections_connection_id ON mod_shadow_ai_discovery_scan_connections (connection_id);

CREATE TABLE mod_shadow_ai_discovery_active_scans (
    org_id TEXT NOT NULL,
    scan_id TEXT NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_active_scans PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_active_scans_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id) ON DELETE CASCADE
);
