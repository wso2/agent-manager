-- Code generated from modules/observability/schema/003_planes.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_planes (
    id UUID NOT NULL,
    name VARCHAR(128) NOT NULL,
    owner_org_id UUID NOT NULL,
    otlp_endpoint VARCHAR(2048) NOT NULL,
    gateway_otlp_endpoint VARCHAR(2048) NOT NULL,
    query_url VARCHAR(2048) NOT NULL,
    credential_id UUID NOT NULL,
    subject VARCHAR(255) NOT NULL,
    connected_by VARCHAR(255),
    connected_at TIMESTAMPTZ NOT NULL,
    first_opened_at TIMESTAMPTZ,
    join_code_hash VARCHAR(64),
    join_code_expires_at TIMESTAMPTZ,
    store VARCHAR(64),
    store_reachable BOOLEAN,
    newest_span TIMESTAMPTZ,
    report_error VARCHAR(32),
    reported_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_observability_planes PRIMARY KEY (id),
    CONSTRAINT uq_mod_observability_planes_owner_org_id UNIQUE (owner_org_id),
    CONSTRAINT uq_mod_observability_planes_subject UNIQUE (subject)
);

CREATE TABLE mod_observability_plane_orgs (
    org_id UUID NOT NULL,
    plane_id UUID NOT NULL,
    org_handle VARCHAR(255),
    joined_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_observability_plane_orgs PRIMARY KEY (org_id),
    CONSTRAINT fk_mod_observability_plane_orgs_plane_id FOREIGN KEY (plane_id) REFERENCES mod_observability_planes (id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_observability_plane_orgs_plane_id ON mod_observability_plane_orgs (plane_id);
