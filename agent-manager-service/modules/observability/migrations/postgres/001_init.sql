-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_span_deletes (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    agent_id UUID NOT NULL,
    attempts INTEGER NOT NULL,
    claimed_by VARCHAR(64),
    claimed_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_span_deletes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_span_deletes_org_id_agent_id UNIQUE (org_id, agent_id)
);
CREATE INDEX idx_mod_observability_span_deletes_created_at ON mod_observability_span_deletes (created_at);

CREATE TABLE mod_observability_reports (
    instance VARCHAR(255) NOT NULL,
    store VARCHAR(64) NOT NULL,
    store_reachable BOOLEAN,
    newest_span TIMESTAMPTZ,
    keys_file_age_seconds INTEGER NOT NULL,
    error VARCHAR(32) NOT NULL,
    reported_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_reports PRIMARY KEY (instance)
);
