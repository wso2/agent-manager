-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_span_deletes (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    attempts INTEGER NOT NULL,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_span_deletes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_span_deletes_org_id_agent_id UNIQUE (org_id, agent_id)
);
CREATE INDEX idx_mod_observability_span_deletes_created_at ON mod_observability_span_deletes (created_at);

CREATE TABLE mod_observability_reports (
    instance TEXT NOT NULL,
    store TEXT NOT NULL,
    store_reachable INTEGER,
    newest_span TIMESTAMP,
    keys_file_age_seconds INTEGER NOT NULL,
    error TEXT NOT NULL,
    reported_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_reports PRIMARY KEY (instance),
    CONSTRAINT ck_mod_observability_reports_1 CHECK (store_reachable IS NULL OR store_reachable IN (0, 1))
);
