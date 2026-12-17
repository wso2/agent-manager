-- Code generated from modules/observability/schema/003_last_runs.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_last_runs (
    org_id UUID NOT NULL,
    monitor_id UUID NOT NULL,
    run_id UUID NOT NULL,
    state VARCHAR(16) NOT NULL,
    trace_start TIMESTAMPTZ NOT NULL,
    trace_end TIMESTAMPTZ NOT NULL,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ NOT NULL,
    error VARCHAR(1024),
    totals JSONB NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    next_run_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_observability_last_runs PRIMARY KEY (monitor_id),
    CONSTRAINT fk_mod_observability_last_runs_org_id_monitor_id FOREIGN KEY (org_id, monitor_id) REFERENCES mod_observability_monitors (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_observability_last_runs_1 CHECK (state IN ('success', 'failed'))
);
