-- Code generated from modules/aigateway/schema/004_pricing.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_model_prices (
    org_id UUID NOT NULL,
    model VARCHAR(255) NOT NULL,
    provider VARCHAR(64),
    input_per_million VARCHAR(32),
    output_per_million VARCHAR(32),
    cached_input_per_million VARCHAR(32),
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_model_prices PRIMARY KEY (org_id, model)
);
CREATE INDEX idx_mod_ai_gateway_model_prices_org_id_provider ON mod_ai_gateway_model_prices (org_id, provider);
