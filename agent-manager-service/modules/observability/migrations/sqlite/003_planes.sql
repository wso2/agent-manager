-- Code generated from modules/observability/schema/003_planes.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_planes (
    org_id TEXT NOT NULL,
    otlp_endpoint TEXT NOT NULL,
    gateway_otlp_endpoint TEXT NOT NULL,
    query_url TEXT NOT NULL,
    credential_id TEXT NOT NULL,
    subject TEXT NOT NULL,
    connected_by TEXT,
    connected_at TIMESTAMP NOT NULL,
    last_seen_at TIMESTAMP,
    store TEXT,
    store_reachable INTEGER,
    newest_span TIMESTAMP,
    report_error TEXT,
    CONSTRAINT pk_mod_observability_planes PRIMARY KEY (org_id),
    CONSTRAINT ck_mod_observability_planes_1 CHECK (store_reachable IS NULL OR store_reachable IN (0, 1))
);
