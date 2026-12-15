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
