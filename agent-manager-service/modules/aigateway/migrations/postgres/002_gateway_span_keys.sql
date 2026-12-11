-- Code generated from modules/aigateway/schema/002_gateway_span_keys.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_gateway_span_keys (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    gateway_id UUID NOT NULL,
    public_key VARCHAR(2000) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_span_keys PRIMARY KEY (id),
    CONSTRAINT fk_mod_ai_gateway_gateway_span_keys_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_ai_gateway_gateway_span_keys_gateway_id ON mod_ai_gateway_gateway_span_keys (gateway_id);
