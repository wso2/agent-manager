-- Code generated from modules/observability/schema/002_key_requests.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_key_requests (
    id UUID NOT NULL,
    kind VARCHAR(16) NOT NULL,
    org_id UUID NOT NULL,
    slot INTEGER NOT NULL,
    project_id UUID,
    agent_id UUID,
    environment_id UUID,
    gateway_id UUID,
    key_id UUID,
    organization VARCHAR(255) NOT NULL,
    project VARCHAR(255) NOT NULL,
    agent VARCHAR(255) NOT NULL,
    lifetime_seconds BIGINT NOT NULL,
    seal_key VARCHAR(64) NOT NULL,
    sealed_key TEXT,
    claimed_by VARCHAR(64),
    claimed_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_key_requests PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_key_requests_org_id_slot UNIQUE (org_id, slot)
);
CREATE INDEX idx_mod_observability_key_requests_org_id_created_at ON mod_observability_key_requests (org_id, created_at);
CREATE INDEX idx_mod_observability_key_requests_created_at ON mod_observability_key_requests (created_at);
