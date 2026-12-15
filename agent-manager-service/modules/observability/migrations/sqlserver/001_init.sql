-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_span_deletes (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    attempts INT NOT NULL,
    claimed_by NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_span_deletes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_span_deletes_org_id_agent_id UNIQUE (org_id, agent_id),
    CONSTRAINT ck_mod_observability_span_deletes_1 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64)
);
CREATE INDEX idx_mod_observability_span_deletes_created_at ON mod_observability_span_deletes (created_at);

CREATE TABLE mod_observability_reports (
    instance NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    store NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    store_reachable BIT NULL,
    newest_span DATETIMEOFFSET(6) NULL,
    keys_file_age_seconds INT NOT NULL,
    error NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    reported_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_observability_reports PRIMARY KEY NONCLUSTERED (instance),
    CONSTRAINT ck_mod_observability_reports_1 CHECK (LEN(CONCAT(CAST(instance AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_observability_reports_2 CHECK (LEN(CONCAT(CAST(store AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_observability_reports_3 CHECK (LEN(CONCAT(CAST(error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32)
);
