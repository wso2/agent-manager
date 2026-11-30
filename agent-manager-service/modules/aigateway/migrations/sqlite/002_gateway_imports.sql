-- Code generated from modules/aigateway/schema/002_gateway_imports.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_gateway_imports (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    target_kind TEXT NOT NULL,
    target_id TEXT NOT NULL,
    deployed_artifact_id TEXT,
    gateway_id TEXT NOT NULL,
    config_hash TEXT NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_imports PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_gateway_imports_org_id_target_id UNIQUE (org_id, target_id),
    CONSTRAINT ck_mod_ai_gateway_gateway_imports_1 CHECK (target_kind IN ('artifact', 'template'))
);
CREATE INDEX idx_mod_ai_gateway_gateway_imports_deployed_artifact_id ON mod_ai_gateway_gateway_imports (deployed_artifact_id);
CREATE INDEX idx_mod_ai_gateway_gateway_imports_gateway_id ON mod_ai_gateway_gateway_imports (gateway_id);
