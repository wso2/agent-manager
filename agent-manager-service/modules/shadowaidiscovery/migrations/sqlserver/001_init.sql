-- Code generated from modules/shadowaidiscovery/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_shadow_ai_discovery_connections (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name_key NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    config NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    secret_hints NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    last_tested_at DATETIMEOFFSET(6) NULL,
    last_test_result NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    last_upload_at DATETIMEOFFSET(6) NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_connections PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_connections_org_id_name_key UNIQUE (org_id, name_key),
    CONSTRAINT uq_mod_shadow_ai_discovery_connections_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_2 CHECK (LEN(CONCAT(CAST(name_key AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_3 CHECK (LEN(CONCAT(CAST(provider AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_4 CHECK (ISJSON(config, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_5 CHECK (ISJSON(secret_hints, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_6 CHECK (last_test_result IS NULL OR ISJSON(last_test_result, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_connections_7 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_shadow_ai_discovery_scans (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    results NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    findings_count INT NOT NULL,
    requested_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    attempts INT NOT NULL,
    started_at DATETIMEOFFSET(6) NULL,
    finished_at DATETIMEOFFSET(6) NULL,
    options NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    inventory_upload BIT NOT NULL,
    end_reason NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NULL,
    scan_token_sha256 VARBINARY(MAX) NULL,
    publish_body_sha256 VARBINARY(MAX) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scans PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_scans_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_1 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_2 CHECK (ISJSON(results, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_3 CHECK (requested_by IS NULL OR LEN(CONCAT(CAST(requested_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_4 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_5 CHECK (ISJSON(options, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_6 CHECK (end_reason IS NULL OR LEN(CONCAT(CAST(end_reason AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_7 CHECK (status IN ('pending', 'queued', 'running', 'succeeded', 'partial', 'failed')),
    CONSTRAINT ck_mod_shadow_ai_discovery_scans_8 CHECK (end_reason IN ('expired', 'cancelled', 'superseded'))
);
CREATE INDEX idx_mod_shadow_ai_discovery_scans_org_id_created_at ON mod_shadow_ai_discovery_scans (org_id, created_at);
CREATE INDEX idx_mod_shadow_ai_discovery_scans_status_claimed_until ON mod_shadow_ai_discovery_scans (status, claimed_until);

CREATE TABLE mod_shadow_ai_discovery_findings (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    connection_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    kind NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    external_id NVARCHAR(700) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NULL,
    scope NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NULL,
    state NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    owner_hint NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    attributes NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    related NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider_created_at DATETIMEOFFSET(6) NULL,
    first_seen_at DATETIMEOFFSET(6) NOT NULL,
    last_seen_at DATETIMEOFFSET(6) NOT NULL,
    last_scan_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    present BIT NOT NULL,
    linked_agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    onboarded_at DATETIMEOFFSET(6) NULL,
    onboarded_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_findings PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_findings_org_id_connection__88ae4653 UNIQUE (org_id, connection_id, kind, external_id),
    CONSTRAINT uq_mod_shadow_ai_discovery_findings_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_shadow_ai_discovery_findings_org_id_connection_id FOREIGN KEY (org_id, connection_id) REFERENCES mod_shadow_ai_discovery_connections (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_1 CHECK (display_name IS NULL OR LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_2 CHECK (scope IS NULL OR LEN(CONCAT(CAST(scope AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_3 CHECK (state IS NULL OR LEN(CONCAT(CAST(state AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_4 CHECK (ISJSON(owner_hint, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_5 CHECK (ISJSON(attributes, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_6 CHECK (ISJSON(related, VALUE) = 1),
    CONSTRAINT ck_mod_shadow_ai_discovery_findings_7 CHECK (onboarded_by IS NULL OR LEN(CONCAT(CAST(onboarded_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_shadow_ai_discovery_findings_org_id_provider_k_959c91e3 ON mod_shadow_ai_discovery_findings (org_id, provider, kind, external_id);
CREATE INDEX idx_mod_shadow_ai_discovery_findings_org_id_linked_agent_id ON mod_shadow_ai_discovery_findings (org_id, linked_agent_id);

CREATE TABLE mod_shadow_ai_discovery_finding_signals (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    finding_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    code NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    observed NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    scan_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    detected_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_finding_signals PRIMARY KEY (id),
    CONSTRAINT uq_mod_shadow_ai_discovery_finding_signals_finding_id__51a13bbc UNIQUE (finding_id, code, source),
    CONSTRAINT fk_mod_shadow_ai_discovery_finding_signals_org_id_finding_id FOREIGN KEY (org_id, finding_id) REFERENCES mod_shadow_ai_discovery_findings (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_shadow_ai_discovery_finding_signals_1 CHECK (LEN(CONCAT(CAST(code AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_shadow_ai_discovery_finding_signals_2 CHECK (LEN(CONCAT(CAST(source AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_shadow_ai_discovery_finding_signals_3 CHECK (ISJSON(observed, VALUE) = 1)
);

CREATE TABLE mod_shadow_ai_discovery_scan_findings (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    scan_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    finding_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scan_findings PRIMARY KEY (scan_id, finding_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_findings_org_id_finding_id FOREIGN KEY (org_id, finding_id) REFERENCES mod_shadow_ai_discovery_findings (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_findings_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id)
);
CREATE INDEX idx_mod_shadow_ai_discovery_scan_findings_finding_id ON mod_shadow_ai_discovery_scan_findings (finding_id);

CREATE TABLE mod_shadow_ai_discovery_scan_connections (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    scan_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    connection_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    position INT NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_scan_connections PRIMARY KEY (scan_id, connection_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_scan_connections_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_shadow_ai_discovery_scan_connections_connection_id ON mod_shadow_ai_discovery_scan_connections (connection_id);

CREATE TABLE mod_shadow_ai_discovery_active_scans (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    scan_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_mod_shadow_ai_discovery_active_scans PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_shadow_ai_discovery_active_scans_org_id_scan_id FOREIGN KEY (org_id, scan_id) REFERENCES mod_shadow_ai_discovery_scans (org_id, id) ON DELETE CASCADE
);
