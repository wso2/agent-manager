-- Code generated from modules/observability/schema/003_last_runs.yaml by `make schema`. DO NOT EDIT.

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
