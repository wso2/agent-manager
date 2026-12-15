-- Code generated from modules/observability/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_plane_states (
    plane_id TEXT NOT NULL,
    seq INTEGER NOT NULL,
    seen_at TIMESTAMP,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_plane_states PRIMARY KEY (plane_id)
);

CREATE TABLE mod_observability_plane_messages (
    id TEXT NOT NULL,
    plane_id TEXT NOT NULL,
    seq INTEGER NOT NULL,
    kind TEXT NOT NULL,
    body TEXT NOT NULL,
    expires_at TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_plane_messages PRIMARY KEY (id),
    CONSTRAINT ck_mod_observability_plane_messages_1 CHECK (json_valid(body))
);
CREATE INDEX idx_mod_observability_plane_messages_plane_id_seq ON mod_observability_plane_messages (plane_id, seq);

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
