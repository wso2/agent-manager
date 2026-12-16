-- Code generated from modules/observability/schema/003_planes.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_planes (
    id TEXT NOT NULL,
    name TEXT NOT NULL,
    owner_org_id TEXT NOT NULL,
    otlp_endpoint TEXT NOT NULL,
    gateway_otlp_endpoint TEXT NOT NULL,
    query_url TEXT NOT NULL,
    credential_id TEXT NOT NULL,
    subject TEXT NOT NULL,
    connected_by TEXT,
    connected_at TIMESTAMP NOT NULL,
    first_opened_at TIMESTAMP,
    join_code_hash TEXT,
    join_code_expires_at TIMESTAMP,
    store TEXT,
    store_reachable INTEGER,
    newest_span TIMESTAMP,
    report_error TEXT,
    reported_at TIMESTAMP,
    CONSTRAINT pk_mod_observability_planes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_planes_owner_org_id UNIQUE (owner_org_id),
    CONSTRAINT uq_mod_observability_planes_subject UNIQUE (subject),
    CONSTRAINT ck_mod_observability_planes_1 CHECK (store_reachable IS NULL OR store_reachable IN (0, 1))
);

CREATE TABLE mod_observability_plane_orgs (
    org_id TEXT NOT NULL,
    plane_id TEXT NOT NULL,
    org_handle TEXT,
    joined_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_observability_plane_orgs PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_observability_plane_orgs_plane_id FOREIGN KEY (plane_id) REFERENCES mod_observability_planes (id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_observability_plane_orgs_plane_id ON mod_observability_plane_orgs (plane_id);
