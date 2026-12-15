-- Code generated from modules/aigateway/schema/002_gateway_span_keys.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_gateway_span_keys (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    public_key NVARCHAR(4000) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_span_keys PRIMARY KEY (id),
    CONSTRAINT fk_mod_ai_gateway_gateway_span_keys_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_gateway_span_keys_1 CHECK (LEN(CONCAT(CAST(public_key AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2000)
);
CREATE INDEX idx_mod_ai_gateway_gateway_span_keys_gateway_id ON mod_ai_gateway_gateway_span_keys (gateway_id);
