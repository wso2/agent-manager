-- Code generated from modules/observability/schema/003_planes.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_observability_planes (
    org_id UUID NOT NULL,
    otlp_endpoint VARCHAR(2048) NOT NULL,
    gateway_otlp_endpoint VARCHAR(2048) NOT NULL,
    query_url VARCHAR(2048) NOT NULL,
    credential_id UUID NOT NULL,
    subject VARCHAR(255) NOT NULL,
    connected_by VARCHAR(255),
    connected_at TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ,
    store VARCHAR(64),
    store_reachable BOOLEAN,
    newest_span TIMESTAMPTZ,
    report_error VARCHAR(32),
    CONSTRAINT pk_mod_observability_planes PRIMARY KEY (org_id)
);
