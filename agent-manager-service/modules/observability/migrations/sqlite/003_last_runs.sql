-- Code generated from modules/observability/schema/003_last_runs.yaml by `make schema`. DO NOT EDIT.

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
