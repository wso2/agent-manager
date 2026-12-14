-- Code generated from modules/observability/schema/002_key_requests.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_key_requests (
    id TEXT NOT NULL,
    kind TEXT NOT NULL,
    org_id TEXT NOT NULL,
    slot INTEGER NOT NULL,
    project_id TEXT,
    agent_id TEXT,
    environment_id TEXT,
    gateway_id TEXT,
    key_id TEXT,
    organization TEXT NOT NULL,
    project TEXT NOT NULL,
    agent TEXT NOT NULL,
    lifetime_seconds INTEGER NOT NULL,
    seal_key TEXT NOT NULL,
    sealed_key TEXT,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_key_requests PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_key_requests_org_id_slot UNIQUE (org_id, slot)
);
CREATE INDEX idx_mod_observability_key_requests_org_id_created_at ON mod_observability_key_requests (org_id, created_at);
CREATE INDEX idx_mod_observability_key_requests_created_at ON mod_observability_key_requests (created_at);
