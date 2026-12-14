-- Code generated from modules/aigateway/schema/002_gateway_span_keys.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_gateway_span_keys (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    gateway_id TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    sent INTEGER NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_span_keys PRIMARY KEY (id),
    CONSTRAINT ck_mod_ai_gateway_gateway_span_keys_1 CHECK (sent IN (0, 1))
);
CREATE INDEX idx_mod_ai_gateway_gateway_span_keys_org_id_gateway_id ON mod_ai_gateway_gateway_span_keys (org_id, gateway_id);
