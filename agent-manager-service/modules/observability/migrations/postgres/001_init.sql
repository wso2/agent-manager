-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_plane_states (
    plane_id VARCHAR(64) NOT NULL,
    seq BIGINT NOT NULL,
    seen_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_plane_states PRIMARY KEY (plane_id)
);

CREATE TABLE mod_observability_plane_messages (
    id UUID NOT NULL,
    plane_id VARCHAR(64) NOT NULL,
    seq BIGINT NOT NULL,
    kind VARCHAR(64) NOT NULL,
    body JSONB NOT NULL,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_plane_messages PRIMARY KEY (id)
);
CREATE INDEX idx_mod_observability_plane_messages_plane_id_seq ON mod_observability_plane_messages (plane_id, seq);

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
