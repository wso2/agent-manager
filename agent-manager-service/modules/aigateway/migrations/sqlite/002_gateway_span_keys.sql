-- Code generated from modules/aigateway/schema/002_gateway_span_keys.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_gateway_span_keys (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    gateway_id TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    sent_seq INTEGER NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_span_keys PRIMARY KEY (id)
);
CREATE INDEX idx_mod_ai_gateway_gateway_span_keys_org_id_gateway_id ON mod_ai_gateway_gateway_span_keys (org_id, gateway_id);
