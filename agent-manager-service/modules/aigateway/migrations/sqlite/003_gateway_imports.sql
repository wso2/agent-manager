-- Code generated from modules/aigateway/schema/003_gateway_imports.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_imported_artifacts (
    artifact_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    core_kind TEXT,
    core_id TEXT,
    source_label TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_imported_artifacts PRIMARY KEY (artifact_id),
    CONSTRAINT fk_mod_ai_gateway_imported_artifacts_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_imported_artifacts_1 CHECK (core_kind IN ('llm_provider', 'mcp_server', 'model_endpoint', 'model'))
);
CREATE INDEX idx_mod_ai_gateway_imported_artifacts_org_id_core_kind_core_id ON mod_ai_gateway_imported_artifacts (org_id, core_kind, core_id);

CREATE TABLE mod_ai_gateway_import_claims (
    org_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    handle TEXT NOT NULL,
    core_id TEXT NOT NULL,
    released INTEGER NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_import_claims PRIMARY KEY (org_id, kind, handle),
    CONSTRAINT ck_mod_ai_gateway_import_claims_1 CHECK (released IN (0, 1)),
    CONSTRAINT ck_mod_ai_gateway_import_claims_2 CHECK (kind IN ('llm_provider_template', 'llm_provider', 'mcp_server', 'model_endpoint', 'model'))
);
CREATE INDEX idx_mod_ai_gateway_import_claims_org_id_kind_core_id ON mod_ai_gateway_import_claims (org_id, kind, core_id);

CREATE TABLE mod_ai_gateway_import_refused_templates (
    org_id TEXT NOT NULL,
    gateway_id TEXT NOT NULL,
    template_handle TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_import_refused_templates PRIMARY KEY (org_id, gateway_id, template_handle),
    CONSTRAINT fk_mod_ai_gateway_import_refused_templates_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE
);
