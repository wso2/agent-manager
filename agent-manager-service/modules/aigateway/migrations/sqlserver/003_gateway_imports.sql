-- Code generated from modules/aigateway/schema/003_gateway_imports.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_imported_artifacts (
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    core_kind NVARCHAR(60) COLLATE Latin1_General_100_BIN2 NULL,
    core_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    source_label NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_imported_artifacts PRIMARY KEY (artifact_id),
    CONSTRAINT fk_mod_ai_gateway_imported_artifacts_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_imported_artifacts_1 CHECK (core_kind IS NULL OR LEN(CONCAT(CAST(core_kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 30),
    CONSTRAINT ck_mod_ai_gateway_imported_artifacts_2 CHECK (LEN(CONCAT(CAST(source_label AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_imported_artifacts_3 CHECK (core_kind IN ('llm_provider', 'mcp_server', 'model_endpoint', 'model'))
);
CREATE INDEX idx_mod_ai_gateway_imported_artifacts_org_id_core_kind_core_id ON mod_ai_gateway_imported_artifacts (org_id, core_kind, core_id);

CREATE TABLE mod_ai_gateway_import_claims (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    kind NVARCHAR(60) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    core_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    released BIT NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_import_claims PRIMARY KEY NONCLUSTERED (org_id, kind, handle),
    CONSTRAINT ck_mod_ai_gateway_import_claims_1 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 30),
    CONSTRAINT ck_mod_ai_gateway_import_claims_2 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_import_claims_3 CHECK (kind IN ('llm_provider_template', 'llm_provider', 'mcp_server', 'model_endpoint', 'model'))
);
CREATE INDEX idx_mod_ai_gateway_import_claims_org_id_kind_core_id ON mod_ai_gateway_import_claims (org_id, kind, core_id);

CREATE TABLE mod_ai_gateway_import_refused_templates (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    template_handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_import_refused_templates PRIMARY KEY NONCLUSTERED (org_id, gateway_id, template_handle),
    CONSTRAINT fk_mod_ai_gateway_import_refused_templates_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_import_refused_templates_1 CHECK (LEN(CONCAT(CAST(template_handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
