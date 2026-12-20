-- Code generated from db_migrations/schema/001_baseline.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE projects (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_projects PRIMARY KEY (id),
    CONSTRAINT uq_projects_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_projects_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_projects_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_projects_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_projects_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000),
    CONSTRAINT ck_projects_4 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE environments (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    is_production BIT NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_environments PRIMARY KEY (id),
    CONSTRAINT uq_environments_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_environments_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_environments_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_environments_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE agents (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    provisioning_type NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    deleting_at DATETIMEOFFSET(6) NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_agents PRIMARY KEY (id),
    CONSTRAINT uq_agents_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_agents_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_agents_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id),
    CONSTRAINT ck_agents_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_agents_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_agents_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000),
    CONSTRAINT ck_agents_4 CHECK (LEN(CONCAT(CAST(provisioning_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_agents_5 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_agents_6 CHECK (provisioning_type IN ('external', 'internal'))
);
CREATE INDEX idx_agents_org_id_project_id ON agents (org_id, project_id);

CREATE TABLE agent_labels (
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    label_key NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    label_value NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NULL,
    CONSTRAINT pk_agent_labels PRIMARY KEY (agent_id, label_key),
    CONSTRAINT fk_agent_labels_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_agent_labels_1 CHECK (LEN(CONCAT(CAST(label_key AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_agent_labels_2 CHECK (label_value IS NULL OR LEN(CONCAT(CAST(label_value AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63)
);
CREATE INDEX idx_agent_labels_org_id_label_key_label_value ON agent_labels (org_id, label_key, label_value);

CREATE TABLE agent_identities (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    thunder_agent_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    thunder_client_id NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    attempt_count INT NOT NULL,
    last_error NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    next_retry_at DATETIMEOFFSET(6) NULL,
    claimed_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    requested_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_agent_identities PRIMARY KEY (id),
    CONSTRAINT uq_agent_identities_agent_id_environment_id UNIQUE (agent_id, environment_id),
    CONSTRAINT fk_agent_identities_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_agent_identities_org_id_environment_id FOREIGN KEY (org_id, environment_id) REFERENCES environments (org_id, id),
    CONSTRAINT ck_agent_identities_1 CHECK (thunder_agent_id IS NULL OR LEN(CONCAT(CAST(thunder_agent_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_agent_identities_2 CHECK (thunder_client_id IS NULL OR LEN(CONCAT(CAST(thunder_client_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_agent_identities_3 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_agent_identities_4 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_agent_identities_5 CHECK (requested_by IS NULL OR LEN(CONCAT(CAST(requested_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_agent_identities_6 CHECK (status IN ('pending', 'in_progress', 'completed', 'failed'))
);
CREATE INDEX idx_agent_identities_status_next_retry_at ON agent_identities (status, next_retry_at);

CREATE TABLE agent_external_identities (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    issuer NVARCHAR(512) COLLATE Latin1_General_100_BIN2 NOT NULL,
    claims NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    claims_hash NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_agent_external_identities PRIMARY KEY (id),
    CONSTRAINT uq_agent_external_identities_agent_id UNIQUE (agent_id),
    CONSTRAINT uq_agent_external_identities_org_id_claims_hash UNIQUE (org_id, claims_hash),
    CONSTRAINT fk_agent_external_identities_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_agent_external_identities_1 CHECK (LEN(CONCAT(CAST(source AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_agent_external_identities_2 CHECK (ISJSON(claims, VALUE) = 1),
    CONSTRAINT ck_agent_external_identities_3 CHECK (LEN(CONCAT(CAST(claims_hash AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_agent_external_identities_4 CHECK (source IN ('trusted_idp'))
);
CREATE INDEX idx_agent_external_identities_org_id_issuer ON agent_external_identities (org_id, issuer);

CREATE TABLE agent_external_identity_issuers (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    issuer NVARCHAR(512) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_agent_external_identity_issuers PRIMARY KEY NONCLUSTERED (org_id, issuer)
);

CREATE TABLE llm_provider_templates (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2048) COLLATE Latin1_General_100_BIN2 NULL,
    metadata NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_llm_provider_templates PRIMARY KEY (id),
    CONSTRAINT uq_llm_provider_templates_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT ck_llm_provider_templates_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_llm_provider_templates_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_llm_provider_templates_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1024),
    CONSTRAINT ck_llm_provider_templates_4 CHECK (metadata IS NULL OR ISJSON(metadata, VALUE) = 1),
    CONSTRAINT ck_llm_provider_templates_5 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE llm_providers (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2048) COLLATE Latin1_General_100_BIN2 NULL,
    template_handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    upstream NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    model_providers NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    openapi NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_llm_providers PRIMARY KEY (id),
    CONSTRAINT uq_llm_providers_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT ck_llm_providers_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_llm_providers_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_llm_providers_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1024),
    CONSTRAINT ck_llm_providers_4 CHECK (LEN(CONCAT(CAST(template_handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_llm_providers_5 CHECK (ISJSON(upstream, VALUE) = 1),
    CONSTRAINT ck_llm_providers_6 CHECK (model_providers IS NULL OR ISJSON(model_providers, VALUE) = 1),
    CONSTRAINT ck_llm_providers_7 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_llm_providers_org_id_template_handle ON llm_providers (org_id, template_handle);

CREATE TABLE mcp_servers (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2048) COLLATE Latin1_General_100_BIN2 NULL,
    url NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    auth_type NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NULL,
    auth_header NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    secret_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    spec_versions NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    tools NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    prompts NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    resources NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    server_info NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mcp_servers PRIMARY KEY (id),
    CONSTRAINT uq_mcp_servers_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT fk_mcp_servers_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id),
    CONSTRAINT ck_mcp_servers_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mcp_servers_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mcp_servers_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1024),
    CONSTRAINT ck_mcp_servers_4 CHECK (LEN(CONCAT(CAST(url AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mcp_servers_5 CHECK (auth_type IS NULL OR LEN(CONCAT(CAST(auth_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_mcp_servers_6 CHECK (auth_header IS NULL OR LEN(CONCAT(CAST(auth_header AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mcp_servers_7 CHECK (spec_versions IS NULL OR ISJSON(spec_versions, VALUE) = 1),
    CONSTRAINT ck_mcp_servers_8 CHECK (tools IS NULL OR ISJSON(tools, VALUE) = 1),
    CONSTRAINT ck_mcp_servers_9 CHECK (prompts IS NULL OR ISJSON(prompts, VALUE) = 1),
    CONSTRAINT ck_mcp_servers_10 CHECK (resources IS NULL OR ISJSON(resources, VALUE) = 1),
    CONSTRAINT ck_mcp_servers_11 CHECK (server_info IS NULL OR ISJSON(server_info, VALUE) = 1),
    CONSTRAINT ck_mcp_servers_12 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mcp_servers_org_id_project_id ON mcp_servers (org_id, project_id);

CREATE TABLE models (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(200) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    version NVARCHAR(60) COLLATE Latin1_General_100_BIN2 NOT NULL,
    model_name NVARCHAR(512) COLLATE Latin1_General_100_BIN2 NOT NULL,
    routing NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_models PRIMARY KEY (id),
    CONSTRAINT uq_models_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_models_org_id_model_name UNIQUE (org_id, model_name),
    CONSTRAINT uq_models_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_models_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_models_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 100),
    CONSTRAINT ck_models_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000),
    CONSTRAINT ck_models_4 CHECK (LEN(CONCAT(CAST(version AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 30),
    CONSTRAINT ck_models_5 CHECK (LEN(CONCAT(CAST(model_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 256),
    CONSTRAINT ck_models_6 CHECK (routing IS NULL OR ISJSON(routing, VALUE) = 1),
    CONSTRAINT ck_models_7 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE model_targets (
    model_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    position INT NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    upstream_name NVARCHAR(512) COLLATE Latin1_General_100_BIN2 NOT NULL,
    alias NVARCHAR(200) COLLATE Latin1_General_100_BIN2 NULL,
    CONSTRAINT pk_model_targets PRIMARY KEY (model_id, position),
    CONSTRAINT fk_model_targets_org_id_model_id FOREIGN KEY (org_id, model_id) REFERENCES models (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_model_targets_1 CHECK (LEN(CONCAT(CAST(upstream_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 256),
    CONSTRAINT ck_model_targets_2 CHECK (alias IS NULL OR LEN(CONCAT(CAST(alias AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 100)
);
CREATE INDEX idx_model_targets_org_id_provider_id ON model_targets (org_id, provider_id);

CREATE TABLE model_endpoint_refs (
    model_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    position INT NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    endpoint_handle NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_model_endpoint_refs PRIMARY KEY (model_id, position),
    CONSTRAINT uq_model_endpoint_refs_model_id_endpoint_handle UNIQUE (model_id, endpoint_handle),
    CONSTRAINT fk_model_endpoint_refs_org_id_model_id FOREIGN KEY (org_id, model_id) REFERENCES models (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_model_endpoint_refs_1 CHECK (LEN(CONCAT(CAST(endpoint_handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63)
);
CREATE INDEX idx_model_endpoint_refs_org_id_endpoint_handle ON model_endpoint_refs (org_id, endpoint_handle);

CREATE TABLE model_endpoints (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(200) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    version NVARCHAR(60) COLLATE Latin1_General_100_BIN2 NOT NULL,
    context NVARCHAR(400) COLLATE Latin1_General_100_BIN2 NOT NULL,
    inbound_format NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_model_endpoints PRIMARY KEY (id),
    CONSTRAINT uq_model_endpoints_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_model_endpoints_org_id_context UNIQUE (org_id, context),
    CONSTRAINT ck_model_endpoints_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_model_endpoints_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 100),
    CONSTRAINT ck_model_endpoints_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000),
    CONSTRAINT ck_model_endpoints_4 CHECK (LEN(CONCAT(CAST(version AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 30),
    CONSTRAINT ck_model_endpoints_5 CHECK (LEN(CONCAT(CAST(context AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 200),
    CONSTRAINT ck_model_endpoints_6 CHECK (LEN(CONCAT(CAST(inbound_format AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_model_endpoints_7 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_model_endpoints_8 CHECK (inbound_format IN ('openai', 'anthropic', 'gemini'))
);

CREATE TABLE subscription_plans (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(80) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2046) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    expiry_time DATETIMEOFFSET(6) NULL,
    created_by NVARCHAR(400) COLLATE Latin1_General_100_BIN2 NULL,
    updated_by NVARCHAR(400) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    source_changed_at DATETIMEOFFSET(6) NULL,
    origin NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    deprecated_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_subscription_plans PRIMARY KEY (id),
    CONSTRAINT uq_subscription_plans_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_subscription_plans_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_subscription_plans_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 40),
    CONSTRAINT ck_subscription_plans_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_subscription_plans_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1023),
    CONSTRAINT ck_subscription_plans_4 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_subscription_plans_5 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 200),
    CONSTRAINT ck_subscription_plans_6 CHECK (updated_by IS NULL OR LEN(CONCAT(CAST(updated_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 200),
    CONSTRAINT ck_subscription_plans_7 CHECK (LEN(CONCAT(CAST(origin AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE subscription_plan_conditions (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    plan_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    condition_id NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    condition_type NVARCHAR(80) COLLATE Latin1_General_100_BIN2 NOT NULL,
    params VARBINARY(MAX) NOT NULL,
    sort_order INT NOT NULL,
    CONSTRAINT pk_subscription_plan_conditions PRIMARY KEY (plan_id, condition_id),
    CONSTRAINT fk_subscription_plan_conditions_org_id_plan_id FOREIGN KEY (org_id, plan_id) REFERENCES subscription_plans (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_subscription_plan_conditions_1 CHECK (LEN(CONCAT(CAST(condition_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_subscription_plan_conditions_2 CHECK (LEN(CONCAT(CAST(condition_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 40)
);

CREATE TABLE managed_resources (
    kind NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    resource_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    manager NVARCHAR(48) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source_label NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    revision BIGINT NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_managed_resources PRIMARY KEY (kind, resource_id),
    CONSTRAINT ck_managed_resources_1 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_managed_resources_2 CHECK (LEN(CONCAT(CAST(manager AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 24),
    CONSTRAINT ck_managed_resources_3 CHECK (LEN(CONCAT(CAST(source_label AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_managed_resources_org_id_kind_manager ON managed_resources (org_id, kind, manager);

CREATE TABLE secrets (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    owner_kind NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    owner_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    ciphertext VARBINARY(MAX) NULL,
    key_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    external_ref NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NULL,
    version INT NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_secrets PRIMARY KEY (id),
    CONSTRAINT uq_secrets_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_secrets_1 CHECK (LEN(CONCAT(CAST(owner_kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_secrets_2 CHECK (LEN(CONCAT(CAST(provider AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_secrets_3 CHECK (key_id IS NULL OR LEN(CONCAT(CAST(key_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_secrets_4 CHECK (external_ref IS NULL OR LEN(CONCAT(CAST(external_ref AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512)
);
CREATE INDEX idx_secrets_org_id_owner_kind_owner_id ON secrets (org_id, owner_kind, owner_id);

CREATE TABLE secret_jobs (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    secret_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    owner_kind NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    action NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider NVARCHAR(16) COLLATE Latin1_General_100_BIN2 NULL,
    external_ref NVARCHAR(512) COLLATE Latin1_General_100_BIN2 NULL,
    staged_provider NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NULL,
    staged_ref NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NULL,
    version INT NULL,
    attempts INT NOT NULL,
    last_error NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    available_at DATETIMEOFFSET(6) NOT NULL,
    claimed_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_secret_jobs PRIMARY KEY (id),
    CONSTRAINT ck_secret_jobs_1 CHECK (LEN(CONCAT(CAST(owner_kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_secret_jobs_2 CHECK (LEN(CONCAT(CAST(action AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_secret_jobs_3 CHECK (staged_provider IS NULL OR LEN(CONCAT(CAST(staged_provider AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_secret_jobs_4 CHECK (staged_ref IS NULL OR LEN(CONCAT(CAST(staged_ref AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512),
    CONSTRAINT ck_secret_jobs_5 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_secret_jobs_available_at_id ON secret_jobs (available_at, id);
CREATE INDEX idx_secret_jobs_secret_id ON secret_jobs (secret_id);
CREATE INDEX idx_secret_jobs_provider_external_ref ON secret_jobs (provider, external_ref);

CREATE TABLE identity_providers (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2048) COLLATE Latin1_General_100_BIN2 NULL,
    type NVARCHAR(80) COLLATE Latin1_General_100_BIN2 NOT NULL,
    config NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    credential_ref NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    updated_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_identity_providers PRIMARY KEY (id),
    CONSTRAINT uq_identity_providers_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_identity_providers_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_identity_providers_org_id_credential_ref FOREIGN KEY (org_id, credential_ref) REFERENCES secrets (org_id, id),
    CONSTRAINT ck_identity_providers_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_identity_providers_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_identity_providers_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1024),
    CONSTRAINT ck_identity_providers_4 CHECK (LEN(CONCAT(CAST(type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 40),
    CONSTRAINT ck_identity_providers_5 CHECK (ISJSON(config, VALUE) = 1),
    CONSTRAINT ck_identity_providers_6 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_identity_providers_7 CHECK (updated_by IS NULL OR LEN(CONCAT(CAST(updated_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_identity_providers_credential_ref ON identity_providers (credential_ref);

CREATE TABLE oauth2_keys (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    identity_provider_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    consumer_key NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    config NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    registration_token_ref NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    updated_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_oauth2_keys PRIMARY KEY (id),
    CONSTRAINT uq_oauth2_keys_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_oauth2_keys_org_id_identity_provider_id_consumer_key UNIQUE (org_id, identity_provider_id, consumer_key),
    CONSTRAINT fk_oauth2_keys_org_id_identity_provider_id FOREIGN KEY (org_id, identity_provider_id) REFERENCES identity_providers (org_id, id),
    CONSTRAINT fk_oauth2_keys_org_id_registration_token_ref FOREIGN KEY (org_id, registration_token_ref) REFERENCES secrets (org_id, id),
    CONSTRAINT ck_oauth2_keys_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_oauth2_keys_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_oauth2_keys_3 CHECK (LEN(CONCAT(CAST(consumer_key AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_oauth2_keys_4 CHECK (ISJSON(config, VALUE) = 1),
    CONSTRAINT ck_oauth2_keys_5 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_oauth2_keys_6 CHECK (updated_by IS NULL OR LEN(CONCAT(CAST(updated_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_oauth2_keys_registration_token_ref ON oauth2_keys (registration_token_ref);

CREATE TABLE event_destinations (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    kind NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    config NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    secret_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    availability NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_event_destinations PRIMARY KEY (id),
    CONSTRAINT uq_event_destinations_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_event_destinations_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_event_destinations_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_event_destinations_org_id_secret_id FOREIGN KEY (org_id, secret_id) REFERENCES secrets (org_id, id),
    CONSTRAINT ck_event_destinations_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_event_destinations_2 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_event_destinations_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000),
    CONSTRAINT ck_event_destinations_4 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_event_destinations_5 CHECK (ISJSON(config, VALUE) = 1),
    CONSTRAINT ck_event_destinations_6 CHECK (LEN(CONCAT(CAST(availability AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_event_destinations_7 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_event_destinations_8 CHECK (availability IN ('all', 'org', 'projects'))
);
CREATE INDEX idx_event_destinations_secret_id ON event_destinations (secret_id);

CREATE TABLE event_destination_projects (
    destination_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_event_destination_projects PRIMARY KEY (destination_id, project_id),
    CONSTRAINT fk_event_destination_projects_org_id_destination_id FOREIGN KEY (org_id, destination_id) REFERENCES event_destinations (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_event_destination_projects_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id)
);
CREATE INDEX idx_event_destination_projects_org_id_project_id ON event_destination_projects (org_id, project_id);

CREATE TABLE event_subscriptions (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    scope NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    destination_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    enabled BIT NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_event_subscriptions PRIMARY KEY (id),
    CONSTRAINT uq_event_subscriptions_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_event_subscriptions_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_event_subscriptions_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id),
    CONSTRAINT fk_event_subscriptions_org_id_destination_id FOREIGN KEY (org_id, destination_id) REFERENCES event_destinations (org_id, id),
    CONSTRAINT ck_event_subscriptions_1 CHECK (LEN(CONCAT(CAST(scope AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_event_subscriptions_2 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_event_subscriptions_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000),
    CONSTRAINT ck_event_subscriptions_4 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_event_subscriptions_5 CHECK (scope IN ('org', 'project', 'agent')),
    CONSTRAINT ck_event_subscriptions_6 CHECK ((scope = 'org' AND project_id IS NULL AND agent_id IS NULL) OR (scope = 'project' AND project_id IS NOT NULL AND agent_id IS NULL) OR (scope = 'agent' AND project_id IS NOT NULL AND agent_id IS NOT NULL))
);
CREATE INDEX idx_event_subscriptions_org_id_scope_project_id_agent_id ON event_subscriptions (org_id, scope, project_id, agent_id);
CREATE INDEX idx_event_subscriptions_destination_id ON event_subscriptions (destination_id);

CREATE TABLE event_subscription_types (
    subscription_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    event_type NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_event_subscription_types PRIMARY KEY (subscription_id, event_type),
    CONSTRAINT fk_event_subscription_types_org_id_subscription_id FOREIGN KEY (org_id, subscription_id) REFERENCES event_subscriptions (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_event_subscription_types_1 CHECK (LEN(CONCAT(CAST(event_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128)
);
CREATE INDEX idx_event_subscription_types_event_type ON event_subscription_types (event_type);

CREATE TABLE event_subscription_environments (
    subscription_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_event_subscription_environments PRIMARY KEY (subscription_id, environment_id),
    CONSTRAINT fk_event_subscription_environments_org_id_subscription_id FOREIGN KEY (org_id, subscription_id) REFERENCES event_subscriptions (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_event_subscription_environments_org_id_environment_id FOREIGN KEY (org_id, environment_id) REFERENCES environments (org_id, id)
);

CREATE TABLE event_outbox (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    body NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    available_at DATETIMEOFFSET(6) NOT NULL,
    claimed_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_event_outbox PRIMARY KEY (id),
    CONSTRAINT ck_event_outbox_1 CHECK (ISJSON(body, VALUE) = 1),
    CONSTRAINT ck_event_outbox_2 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_event_outbox_available_at_id ON event_outbox (available_at, id);

CREATE TABLE event_deliveries (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    destination_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    event_id NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    event_type NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    event_scope NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    attempts INT NOT NULL,
    response_code INT NULL,
    last_error NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    delivered_at DATETIMEOFFSET(6) NULL,
    claimed_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_event_deliveries PRIMARY KEY (id),
    CONSTRAINT uq_event_deliveries_destination_id_event_id UNIQUE (destination_id, event_id),
    CONSTRAINT fk_event_deliveries_org_id_destination_id FOREIGN KEY (org_id, destination_id) REFERENCES event_destinations (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_event_deliveries_1 CHECK (LEN(CONCAT(CAST(event_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_event_deliveries_2 CHECK (LEN(CONCAT(CAST(event_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_event_deliveries_3 CHECK (event_scope IS NULL OR LEN(CONCAT(CAST(event_scope AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_event_deliveries_4 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_event_deliveries_5 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_event_deliveries_org_id_created_at ON event_deliveries (org_id, created_at);
CREATE INDEX idx_event_deliveries_destination_id_created_at ON event_deliveries (destination_id, created_at);
CREATE INDEX idx_event_deliveries_status_claimed_until ON event_deliveries (status, claimed_until);

CREATE TABLE event_delivery_subscriptions (
    delivery_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    subscription_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_event_delivery_subscriptions PRIMARY KEY (delivery_id, subscription_id),
    CONSTRAINT fk_event_delivery_subscriptions_delivery_id FOREIGN KEY (delivery_id) REFERENCES event_deliveries (id) ON DELETE CASCADE
);
CREATE INDEX idx_event_delivery_subscriptions_subscription_id ON event_delivery_subscriptions (subscription_id);

CREATE TABLE audit_events (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    occurred_at DATETIMEOFFSET(6) NOT NULL,
    schema_version INT NOT NULL,
    action NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    action_class NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    severity INT NOT NULL,
    outcome NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    actor_type NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    actor_id NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    actor_display NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    actor_token_id NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    on_behalf_of NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    auth_method NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NULL,
    surface NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source_ip NVARCHAR(90) COLLATE Latin1_General_100_BIN2 NULL,
    user_agent NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NULL,
    correlation_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    request_method NVARCHAR(16) COLLATE Latin1_General_100_BIN2 NULL,
    request_path NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    resource_type NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    resource_id NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    resource_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    project_name NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NULL,
    environment_name NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NULL,
    status_code INT NULL,
    error_code NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    error_message NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    required_permission NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NULL,
    duration_ms INT NULL,
    details NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    CONSTRAINT pk_audit_events PRIMARY KEY (id),
    CONSTRAINT ck_audit_events_1 CHECK (LEN(CONCAT(CAST(action AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_audit_events_2 CHECK (LEN(CONCAT(CAST(action_class AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_audit_events_3 CHECK (LEN(CONCAT(CAST(outcome AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_audit_events_4 CHECK (LEN(CONCAT(CAST(actor_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_audit_events_5 CHECK (actor_id IS NULL OR LEN(CONCAT(CAST(actor_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_audit_events_6 CHECK (actor_display IS NULL OR LEN(CONCAT(CAST(actor_display AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_audit_events_7 CHECK (actor_token_id IS NULL OR LEN(CONCAT(CAST(actor_token_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_audit_events_8 CHECK (on_behalf_of IS NULL OR LEN(CONCAT(CAST(on_behalf_of AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_audit_events_9 CHECK (auth_method IS NULL OR LEN(CONCAT(CAST(auth_method AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_audit_events_10 CHECK (LEN(CONCAT(CAST(surface AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_audit_events_11 CHECK (source_ip IS NULL OR LEN(CONCAT(CAST(source_ip AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 45),
    CONSTRAINT ck_audit_events_12 CHECK (user_agent IS NULL OR LEN(CONCAT(CAST(user_agent AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512),
    CONSTRAINT ck_audit_events_13 CHECK (correlation_id IS NULL OR LEN(CONCAT(CAST(correlation_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_audit_events_14 CHECK (request_method IS NULL OR LEN(CONCAT(CAST(request_method AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 8),
    CONSTRAINT ck_audit_events_15 CHECK (resource_type IS NULL OR LEN(CONCAT(CAST(resource_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_audit_events_16 CHECK (resource_id IS NULL OR LEN(CONCAT(CAST(resource_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_audit_events_17 CHECK (resource_name IS NULL OR LEN(CONCAT(CAST(resource_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_audit_events_18 CHECK (project_name IS NULL OR LEN(CONCAT(CAST(project_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_audit_events_19 CHECK (environment_name IS NULL OR LEN(CONCAT(CAST(environment_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_audit_events_20 CHECK (error_code IS NULL OR LEN(CONCAT(CAST(error_code AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_audit_events_21 CHECK (required_permission IS NULL OR LEN(CONCAT(CAST(required_permission AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_audit_events_22 CHECK (details IS NULL OR ISJSON(details, VALUE) = 1),
    CONSTRAINT ck_audit_events_23 CHECK (outcome IN ('success', 'failure', 'deny', 'unknown'))
);
CREATE INDEX idx_audit_events_org_id_occurred_at_id ON audit_events (org_id, occurred_at, id);
CREATE INDEX idx_audit_events_org_id_actor_id_occurred_at ON audit_events (org_id, actor_id, occurred_at);
CREATE INDEX idx_audit_events_org_id_resource_type_resource_id_occurred_at ON audit_events (org_id, resource_type, resource_id, occurred_at);
CREATE INDEX idx_audit_events_org_id_action_occurred_at ON audit_events (org_id, action, occurred_at);

CREATE TABLE usage_events (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    occurred_at DATETIMEOFFSET(6) NOT NULL,
    source NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    feature_code NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    username NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    session_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    status_code INT NULL,
    product_version NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    dimensions NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    CONSTRAINT pk_usage_events PRIMARY KEY (id),
    CONSTRAINT ck_usage_events_1 CHECK (LEN(CONCAT(CAST(source AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_usage_events_2 CHECK (LEN(CONCAT(CAST(feature_code AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_usage_events_3 CHECK (username IS NULL OR LEN(CONCAT(CAST(username AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_usage_events_4 CHECK (session_id IS NULL OR LEN(CONCAT(CAST(session_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_usage_events_5 CHECK (LEN(CONCAT(CAST(product_version AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_usage_events_6 CHECK (dimensions IS NULL OR ISJSON(dimensions, VALUE) = 1)
);
CREATE INDEX idx_usage_events_org_id_occurred_at_id ON usage_events (org_id, occurred_at, id);
CREATE INDEX idx_usage_events_feature_code_occurred_at ON usage_events (feature_code, occurred_at);

CREATE TABLE locks (
    name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    owner NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    expires_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_locks PRIMARY KEY (name),
    CONSTRAINT ck_locks_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_locks_2 CHECK (owner IS NULL OR LEN(CONCAT(CAST(owner AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
INSERT INTO locks (name) VALUES (N'agent_identity.reconciler');

CREATE TABLE module_events (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    type NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    subject NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    data NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_module_events PRIMARY KEY (id),
    CONSTRAINT ck_module_events_1 CHECK (LEN(CONCAT(CAST(type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_module_events_2 CHECK (LEN(CONCAT(CAST(source AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_module_events_3 CHECK (subject IS NULL OR LEN(CONCAT(CAST(subject AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_module_events_4 CHECK (ISJSON(data, VALUE) = 1)
);

CREATE TABLE module_event_deliveries (
    event_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    module NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    attempts INT NOT NULL,
    available_at DATETIMEOFFSET(6) NOT NULL,
    claimed_by NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    last_error NVARCHAR(2048) COLLATE Latin1_General_100_BIN2 NULL,
    failed_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_module_event_deliveries PRIMARY KEY (event_id, module),
    CONSTRAINT fk_module_event_deliveries_event_id FOREIGN KEY (event_id) REFERENCES module_events (id) ON DELETE CASCADE,
    CONSTRAINT ck_module_event_deliveries_1 CHECK (LEN(CONCAT(CAST(module AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_module_event_deliveries_2 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_module_event_deliveries_3 CHECK (last_error IS NULL OR LEN(CONCAT(CAST(last_error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1024)
);
CREATE INDEX idx_module_event_deliveries_available_at ON module_event_deliveries (available_at);

CREATE TABLE workload_credentials (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    module NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    workload NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    subject NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    secret_hash NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    revoked_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_workload_credentials PRIMARY KEY (id),
    CONSTRAINT ck_workload_credentials_1 CHECK (LEN(CONCAT(CAST(module AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_workload_credentials_2 CHECK (LEN(CONCAT(CAST(workload AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_workload_credentials_3 CHECK (LEN(CONCAT(CAST(subject AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_workload_credentials_4 CHECK (LEN(CONCAT(CAST(secret_hash AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64)
);
CREATE INDEX idx_workload_credentials_module_workload ON workload_credentials (module, workload);

CREATE TABLE workload_instances (
    credential_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    instance NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    module NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    workload NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    protocol NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    version NVARCHAR(126) COLLATE Latin1_General_100_BIN2 NOT NULL,
    first_seen DATETIMEOFFSET(6) NOT NULL,
    last_seen DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_workload_instances PRIMARY KEY NONCLUSTERED (credential_id, instance),
    CONSTRAINT fk_workload_instances_credential_id FOREIGN KEY (credential_id) REFERENCES workload_credentials (id) ON DELETE CASCADE,
    CONSTRAINT ck_workload_instances_1 CHECK (LEN(CONCAT(CAST(instance AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_workload_instances_2 CHECK (LEN(CONCAT(CAST(module AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_workload_instances_3 CHECK (LEN(CONCAT(CAST(workload AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_workload_instances_4 CHECK (LEN(CONCAT(CAST(protocol AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63),
    CONSTRAINT ck_workload_instances_5 CHECK (LEN(CONCAT(CAST(version AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 63)
);
CREATE INDEX idx_workload_instances_module_workload_last_seen ON workload_instances (module, workload, last_seen);
