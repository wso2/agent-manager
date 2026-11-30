-- Code generated from modules/aigateway/schema/002_gateway_imports.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_gateway_imports (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    target_kind VARCHAR(16) NOT NULL,
    target_id UUID NOT NULL,
    deployed_artifact_id UUID,
    gateway_id UUID NOT NULL,
    config_hash VARCHAR(64) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_imports PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_gateway_imports_org_id_target_id UNIQUE (org_id, target_id),
    CONSTRAINT ck_mod_ai_gateway_gateway_imports_1 CHECK (target_kind IN ('artifact', 'template'))
);
CREATE INDEX idx_mod_ai_gateway_gateway_imports_deployed_artifact_id ON mod_ai_gateway_gateway_imports (deployed_artifact_id);
CREATE INDEX idx_mod_ai_gateway_gateway_imports_gateway_id ON mod_ai_gateway_gateway_imports (gateway_id);
