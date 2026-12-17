-- Code generated from modules/aigateway/schema/003_gateway_imports.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_imported_artifacts (
    artifact_id UUID NOT NULL,
    org_id UUID NOT NULL,
    core_kind VARCHAR(30),
    core_id UUID,
    source_label VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_imported_artifacts PRIMARY KEY (artifact_id),
    CONSTRAINT fk_mod_ai_gateway_imported_artifacts_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_imported_artifacts_1 CHECK (core_kind IN ('llm_provider', 'mcp_server', 'model_endpoint', 'model'))
);
CREATE INDEX idx_mod_ai_gateway_imported_artifacts_org_id_core_kind_core_id ON mod_ai_gateway_imported_artifacts (org_id, core_kind, core_id);

CREATE TABLE mod_ai_gateway_import_claims (
    org_id UUID NOT NULL,
    kind VARCHAR(30) NOT NULL,
    handle VARCHAR(255) NOT NULL,
    core_id UUID NOT NULL,
    detached BOOLEAN NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_import_claims PRIMARY KEY (org_id, kind, handle),
    CONSTRAINT ck_mod_ai_gateway_import_claims_1 CHECK (kind IN ('llm_provider_template', 'llm_provider', 'mcp_server', 'model_endpoint', 'model'))
);
CREATE INDEX idx_mod_ai_gateway_import_claims_org_id_kind_core_id ON mod_ai_gateway_import_claims (org_id, kind, core_id);

CREATE TABLE mod_ai_gateway_import_refused_templates (
    org_id UUID NOT NULL,
    gateway_id UUID NOT NULL,
    template_handle VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_import_refused_templates PRIMARY KEY (org_id, gateway_id, template_handle),
    CONSTRAINT fk_mod_ai_gateway_import_refused_templates_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE
);
