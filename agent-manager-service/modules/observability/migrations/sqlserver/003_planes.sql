-- Code generated from modules/observability/schema/003_planes.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_planes (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    owner_org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    otlp_endpoint NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_otlp_endpoint NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    query_url NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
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
    CONSTRAINT ck_mod_observability_planes_4 CHECK (LEN(CONCAT(CAST(query_url AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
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
