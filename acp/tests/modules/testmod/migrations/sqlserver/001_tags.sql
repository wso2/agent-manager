-- Code generated from tests/modules/testmod/schema/001_tags.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_testmod_agent_tags (
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    tag NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_mod_testmod_agent_tags PRIMARY KEY (agent_id),
    CONSTRAINT ck_mod_testmod_agent_tags_1 CHECK (LEN(CONCAT(CAST(tag AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64)
);

CREATE TABLE mod_testmod_received (
    event_id NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    event_type NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    subject NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    CONSTRAINT pk_mod_testmod_received PRIMARY KEY NONCLUSTERED (event_id, event_type),
    CONSTRAINT ck_mod_testmod_received_1 CHECK (LEN(CONCAT(CAST(event_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_testmod_received_2 CHECK (LEN(CONCAT(CAST(event_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_testmod_received_3 CHECK (subject IS NULL OR LEN(CONCAT(CAST(subject AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
