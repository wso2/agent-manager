-- Code generated from modules/aigateway/schema/002_workload_credentials.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_workload_credentials (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    gateway_id UUID NOT NULL,
    token_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_workload_credentials PRIMARY KEY (id),
    CONSTRAINT fk_mod_ai_gateway_workload_credentials_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_ai_gateway_workload_credentials_gateway_id ON mod_ai_gateway_workload_credentials (gateway_id);
CREATE INDEX idx_mod_ai_gateway_workload_credentials_token_id ON mod_ai_gateway_workload_credentials (token_id);
