-- Code generated from modules/aigateway/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_agent_gateway_settings (
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    api_key_security BIT NOT NULL,
    oauth_enabled BIT NOT NULL,
    oauth_issuers NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    oauth_audiences NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    oauth_header_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    oauth_header_prefix NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    oauth_forward_token BIT NOT NULL,
    cors_enabled BIT NOT NULL,
    cors_allow_origins NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    cors_allow_methods NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    cors_allow_headers NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    cors_allow_credentials BIT NOT NULL,
    timeout_seconds INT NULL,
    card_cors_enabled BIT NULL,
    card_cors_allow_origins NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    card_cors_allow_headers NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    card_cors_allow_credentials BIT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_gateway_settings PRIMARY KEY (agent_id, environment_id),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_1 CHECK (ISJSON(oauth_issuers, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_2 CHECK (ISJSON(oauth_audiences, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_3 CHECK (LEN(CONCAT(CAST(oauth_header_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_4 CHECK (LEN(CONCAT(CAST(oauth_header_prefix AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_5 CHECK (ISJSON(cors_allow_origins, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_6 CHECK (ISJSON(cors_allow_methods, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_7 CHECK (ISJSON(cors_allow_headers, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_8 CHECK (card_cors_allow_origins IS NULL OR ISJSON(card_cors_allow_origins, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_agent_gateway_settings_9 CHECK (card_cors_allow_headers IS NULL OR ISJSON(card_cors_allow_headers, VALUE) = 1)
);

CREATE TABLE mod_ai_gateway_agent_teardowns (
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    last_error NVARCHAR(4000) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_teardowns PRIMARY KEY (agent_id),
    CONSTRAINT ck_mod_ai_gateway_agent_teardowns_1 CHECK (last_error IS NULL OR LEN(CONCAT(CAST(last_error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2000)
);

CREATE TABLE mod_ai_gateway_gateways (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    functionality_type NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    hosting NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    vhost NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    runtime_url NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    is_critical BIT NOT NULL,
    is_active BIT NOT NULL,
    properties NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    manifest NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateways PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_gateways_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_mod_ai_gateway_gateways_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_gateways_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_gateways_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_gateways_3 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000),
    CONSTRAINT ck_mod_ai_gateway_gateways_4 CHECK (LEN(CONCAT(CAST(functionality_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_ai_gateway_gateways_5 CHECK (LEN(CONCAT(CAST(hosting AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_ai_gateway_gateways_6 CHECK (LEN(CONCAT(CAST(vhost AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_gateways_7 CHECK (runtime_url IS NULL OR LEN(CONCAT(CAST(runtime_url AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mod_ai_gateway_gateways_8 CHECK (ISJSON(properties, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_gateways_9 CHECK (manifest IS NULL OR ISJSON(manifest, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_gateways_10 CHECK (functionality_type IN ('ingress', 'egress', 'both')),
    CONSTRAINT ck_mod_ai_gateway_gateways_11 CHECK (hosting IN ('managed', 'self_hosted')),
    CONSTRAINT ck_mod_ai_gateway_gateways_12 CHECK (hosting <> 'self_hosted' OR functionality_type = 'egress')
);

CREATE TABLE mod_ai_gateway_gateway_environments (
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_environments PRIMARY KEY (gateway_id, environment_id),
    CONSTRAINT fk_mod_ai_gateway_gateway_environments_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_mod_ai_gateway_gateway_environments_environment_id ON mod_ai_gateway_gateway_environments (environment_id);

CREATE TABLE mod_ai_gateway_environment_default_gateways (
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    role NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_environment_default_gateways PRIMARY KEY (environment_id, role),
    CONSTRAINT fk_mod_ai_gateway_environment_default_gateways_gateway_a08bd891 FOREIGN KEY (gateway_id, environment_id) REFERENCES mod_ai_gateway_gateway_environments (gateway_id, environment_id),
    CONSTRAINT ck_mod_ai_gateway_environment_default_gateways_1 CHECK (LEN(CONCAT(CAST(role AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_ai_gateway_environment_default_gateways_2 CHECK (role IN ('ingress', 'egress'))
);
CREATE INDEX idx_mod_ai_gateway_environment_default_gateways_gateway_id ON mod_ai_gateway_environment_default_gateways (gateway_id);

CREATE TABLE mod_ai_gateway_gateway_tokens (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    token_hash NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    salt NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    token_prefix NVARCHAR(72) COLLATE Latin1_General_100_BIN2 NOT NULL,
    status NVARCHAR(20) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    revoked_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_tokens PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_gateway_tokens_token_prefix UNIQUE (token_prefix),
    CONSTRAINT fk_mod_ai_gateway_gateway_tokens_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_gateway_tokens_1 CHECK (LEN(CONCAT(CAST(token_hash AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_gateway_tokens_2 CHECK (LEN(CONCAT(CAST(salt AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_gateway_tokens_3 CHECK (LEN(CONCAT(CAST(token_prefix AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 36),
    CONSTRAINT ck_mod_ai_gateway_gateway_tokens_4 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 10),
    CONSTRAINT ck_mod_ai_gateway_gateway_tokens_5 CHECK (status IN ('active', 'revoked')),
    CONSTRAINT ck_mod_ai_gateway_gateway_tokens_6 CHECK (revoked_at IS NULL OR status = 'revoked')
);
CREATE INDEX idx_mod_ai_gateway_gateway_tokens_gateway_id_status ON mod_ai_gateway_gateway_tokens (gateway_id, status);

CREATE TABLE mod_ai_gateway_gateway_event_states (
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    version_id NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    seq BIGINT NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_event_states PRIMARY KEY (gateway_id),
    CONSTRAINT fk_mod_ai_gateway_gateway_event_states_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_gateway_event_states_1 CHECK (version_id IS NULL OR LEN(CONCAT(CAST(version_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64)
);

CREATE TABLE mod_ai_gateway_gateway_events (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    seq BIGINT NOT NULL,
    entity_type NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    action NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    entity_id NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    event_data NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    originated_at DATETIMEOFFSET(6) NOT NULL,
    processed_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_events PRIMARY KEY (id),
    CONSTRAINT fk_mod_ai_gateway_gateway_events_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_gateway_events_1 CHECK (LEN(CONCAT(CAST(entity_type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_ai_gateway_gateway_events_2 CHECK (LEN(CONCAT(CAST(action AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_mod_ai_gateway_gateway_events_3 CHECK (LEN(CONCAT(CAST(entity_id AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_gateway_events_4 CHECK (ISJSON(event_data, VALUE) = 1)
);
CREATE INDEX idx_mod_ai_gateway_gateway_events_gateway_id_seq ON mod_ai_gateway_gateway_events (gateway_id, seq);
CREATE INDEX idx_mod_ai_gateway_gateway_events_gateway_id_processed_at ON mod_ai_gateway_gateway_events (gateway_id, processed_at);

CREATE TABLE mod_ai_gateway_artifacts (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    kind NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    version NVARCHAR(60) COLLATE Latin1_General_100_BIN2 NOT NULL,
    in_catalog BIT NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_artifacts PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_artifacts_org_id_kind_handle UNIQUE (org_id, kind, handle),
    CONSTRAINT uq_mod_ai_gateway_artifacts_org_id_kind_name_version UNIQUE (org_id, kind, name, version),
    CONSTRAINT uq_mod_ai_gateway_artifacts_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_artifacts_1 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_artifacts_2 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_artifacts_3 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_artifacts_4 CHECK (LEN(CONCAT(CAST(version AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 30),
    CONSTRAINT ck_mod_ai_gateway_artifacts_5 CHECK (kind IN ('RestApi', 'WebSubAPI', 'LlmProvider', 'LlmProxy', 'Agent', 'McpProxy', 'McpProxyMapping', 'Model', 'ModelEndpoint'))
);
CREATE INDEX idx_mod_ai_gateway_artifacts_agent_id ON mod_ai_gateway_artifacts (agent_id);

CREATE TABLE mod_ai_gateway_artifact_deployments (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    base_deployment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    content VARBINARY(MAX) NOT NULL,
    metadata NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_artifact_deployments PRIMARY KEY (id),
    CONSTRAINT fk_mod_ai_gateway_artifact_deployments_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_artifact_deployments_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_artifact_deployments_base_deployment_id FOREIGN KEY (base_deployment_id) REFERENCES mod_ai_gateway_artifact_deployments (id),
    CONSTRAINT ck_mod_ai_gateway_artifact_deployments_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_artifact_deployments_2 CHECK (metadata IS NULL OR ISJSON(metadata, VALUE) = 1)
);
CREATE INDEX idx_mod_ai_gateway_artifact_deployments_artifact_id_ga_7efb6b0f ON mod_ai_gateway_artifact_deployments (artifact_id, gateway_id, created_at);
CREATE INDEX idx_mod_ai_gateway_artifact_deployments_gateway_id ON mod_ai_gateway_artifact_deployments (gateway_id);
CREATE INDEX idx_mod_ai_gateway_artifact_deployments_base_deployment_id ON mod_ai_gateway_artifact_deployments (base_deployment_id);

CREATE TABLE mod_ai_gateway_artifact_gateway_status (
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    deployment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    status_desired NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    status_reason NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    render_reason NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    performed_at DATETIMEOFFSET(6) NOT NULL,
    next_attempt_at DATETIMEOFFSET(6) NULL,
    attempt_count INT NOT NULL,
    claimed_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_artifact_gateway_status PRIMARY KEY (artifact_id, gateway_id),
    CONSTRAINT fk_mod_ai_gateway_artifact_gateway_status_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_artifact_gateway_status_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_artifact_gateway_status_deployment_id FOREIGN KEY (deployment_id) REFERENCES mod_ai_gateway_artifact_deployments (id),
    CONSTRAINT ck_mod_ai_gateway_artifact_gateway_status_1 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_artifact_gateway_status_2 CHECK (LEN(CONCAT(CAST(status_desired AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_artifact_gateway_status_3 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_artifact_gateway_status_4 CHECK (status IN ('PENDING', 'DEPLOYING', 'DEPLOYED', 'UNDEPLOYING', 'UNDEPLOYED', 'FAILED')),
    CONSTRAINT ck_mod_ai_gateway_artifact_gateway_status_5 CHECK (deployment_id IS NOT NULL OR status IN ('PENDING', 'UNDEPLOYED')),
    CONSTRAINT ck_mod_ai_gateway_artifact_gateway_status_6 CHECK ((status_desired = 'DEPLOYED' AND status IN ('PENDING', 'DEPLOYING', 'DEPLOYED', 'FAILED')) OR (status_desired = 'UNDEPLOYED' AND status IN ('UNDEPLOYING', 'UNDEPLOYED', 'FAILED')))
);
CREATE INDEX idx_mod_ai_gateway_artifact_gateway_status_gateway_id ON mod_ai_gateway_artifact_gateway_status (gateway_id);
CREATE INDEX idx_mod_ai_gateway_artifact_gateway_status_deployment_id ON mod_ai_gateway_artifact_gateway_status (deployment_id);
CREATE INDEX idx_mod_ai_gateway_artifact_gateway_status_next_attempt_at ON mod_ai_gateway_artifact_gateway_status (next_attempt_at);
CREATE INDEX idx_mod_ai_gateway_artifact_gateway_status_status ON mod_ai_gateway_artifact_gateway_status (status);

CREATE TABLE mod_ai_gateway_llm_provider_templates (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    template_handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    configuration NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_llm_provider_templates PRIMARY KEY NONCLUSTERED (org_id, template_handle),
    CONSTRAINT ck_mod_ai_gateway_llm_provider_templates_1 CHECK (LEN(CONCAT(CAST(template_handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_llm_provider_templates_2 CHECK (ISJSON(configuration, VALUE) = 1)
);

CREATE TABLE mod_ai_gateway_llm_providers (
    provider_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    context NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    vhost NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    resilience NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    access_control NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    rate_limiting NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    policies NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    security NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    exposure NVARCHAR(20) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_llm_providers PRIMARY KEY (provider_id),
    CONSTRAINT uq_mod_ai_gateway_llm_providers_org_id_provider_id UNIQUE (org_id, provider_id),
    CONSTRAINT fk_mod_ai_gateway_llm_providers_org_id_provider_id FOREIGN KEY (org_id, provider_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_llm_providers_1 CHECK (context IS NULL OR LEN(CONCAT(CAST(context AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_2 CHECK (vhost IS NULL OR LEN(CONCAT(CAST(vhost AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_3 CHECK (resilience IS NULL OR ISJSON(resilience, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_4 CHECK (access_control IS NULL OR ISJSON(access_control, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_5 CHECK (rate_limiting IS NULL OR ISJSON(rate_limiting, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_6 CHECK (policies IS NULL OR ISJSON(policies, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_7 CHECK (security IS NULL OR ISJSON(security, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_8 CHECK (exposure IS NULL OR LEN(CONCAT(CAST(exposure AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 10),
    CONSTRAINT ck_mod_ai_gateway_llm_providers_9 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_ai_gateway_llm_provider_teardowns (
    provider_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateways NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    last_error NVARCHAR(4000) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_llm_provider_teardowns PRIMARY KEY (provider_id),
    CONSTRAINT ck_mod_ai_gateway_llm_provider_teardowns_1 CHECK (ISJSON(gateways, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_llm_provider_teardowns_2 CHECK (last_error IS NULL OR LEN(CONCAT(CAST(last_error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2000)
);

CREATE TABLE mod_ai_gateway_models (
    model_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    policies NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    fault_policies NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_models PRIMARY KEY (model_id),
    CONSTRAINT uq_mod_ai_gateway_models_org_id_model_id UNIQUE (org_id, model_id),
    CONSTRAINT fk_mod_ai_gateway_models_org_id_model_id FOREIGN KEY (org_id, model_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_models_1 CHECK (policies IS NULL OR ISJSON(policies, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_models_2 CHECK (fault_policies IS NULL OR ISJSON(fault_policies, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_models_3 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_ai_gateway_model_endpoints (
    endpoint_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    security NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    transformers NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    policies NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_model_endpoints PRIMARY KEY (endpoint_id),
    CONSTRAINT uq_mod_ai_gateway_model_endpoints_org_id_endpoint_id UNIQUE (org_id, endpoint_id),
    CONSTRAINT fk_mod_ai_gateway_model_endpoints_org_id_endpoint_id FOREIGN KEY (org_id, endpoint_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_model_endpoints_1 CHECK (ISJSON(security, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_model_endpoints_2 CHECK (transformers IS NULL OR ISJSON(transformers, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_model_endpoints_3 CHECK (policies IS NULL OR ISJSON(policies, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_model_endpoints_4 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_ai_gateway_model_teardowns (
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    kind NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateways NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    last_error NVARCHAR(4000) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_model_teardowns PRIMARY KEY (artifact_id),
    CONSTRAINT ck_mod_ai_gateway_model_teardowns_1 CHECK (LEN(CONCAT(CAST(kind AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_model_teardowns_2 CHECK (ISJSON(gateways, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_model_teardowns_3 CHECK (last_error IS NULL OR LEN(CONCAT(CAST(last_error AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2000),
    CONSTRAINT ck_mod_ai_gateway_model_teardowns_4 CHECK (kind IN ('Model', 'ModelEndpoint'))
);

CREATE TABLE mod_ai_gateway_llm_proxies (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    openapi_spec NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    configuration NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    CONSTRAINT pk_mod_ai_gateway_llm_proxies PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_llm_proxies_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_llm_proxies_org_id_id FOREIGN KEY (org_id, id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_llm_proxies_1 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_llm_proxies_2 CHECK (ISJSON(configuration, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_llm_proxies_3 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_ai_gateway_llm_proxies_org_id_project_id ON mod_ai_gateway_llm_proxies (org_id, project_id);
CREATE INDEX idx_mod_ai_gateway_llm_proxies_provider_id ON mod_ai_gateway_llm_proxies (provider_id);

CREATE TABLE mod_ai_gateway_mcp_proxies (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    mcp_server_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    description NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    configuration NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxies PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxies_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxies_org_id_id FOREIGN KEY (org_id, id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_mcp_proxies_1 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxies_2 CHECK (ISJSON(configuration, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxies_3 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_ai_gateway_mcp_proxies_org_id_project_id ON mod_ai_gateway_mcp_proxies (org_id, project_id);
CREATE INDEX idx_mod_ai_gateway_mcp_proxies_org_id_mcp_server_id ON mod_ai_gateway_mcp_proxies (org_id, mcp_server_id);

CREATE TABLE mod_ai_gateway_mcp_proxy_mappings (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source_mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    configuration NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_mappings PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_mappings_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_mappings_org_id_id FOREIGN KEY (org_id, id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_mappings_org_id_source_mcp_proxy_id FOREIGN KEY (org_id, source_mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_mappings_1 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_mappings_2 CHECK (ISJSON(configuration, VALUE) = 1)
);
CREATE INDEX idx_mod_ai_gateway_mcp_proxy_mappings_source_mcp_proxy_id ON mod_ai_gateway_mcp_proxy_mappings (source_mcp_proxy_id);

CREATE TABLE mod_ai_gateway_mcp_proxy_scopes (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    action NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2000) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_scopes PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_scopes_mcp_proxy_id_action UNIQUE (mcp_proxy_id, action),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_scopes_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_scopes_org_id_mcp_proxy_id FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_scopes_1 CHECK (LEN(CONCAT(CAST(action AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_scopes_2 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1000)
);

CREATE TABLE mod_ai_gateway_mcp_proxy_scope_tools (
    scope_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    tool_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_scope_tools PRIMARY KEY NONCLUSTERED (scope_id, tool_name),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_scope_tools_org_id_scope_id FOREIGN KEY (org_id, scope_id) REFERENCES mod_ai_gateway_mcp_proxy_scopes (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_scope_tools_1 CHECK (LEN(CONCAT(CAST(tool_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_ai_gateway_mcp_proxy_scope_tools_org_id_tool_name ON mod_ai_gateway_mcp_proxy_scope_tools (org_id, tool_name);

CREATE TABLE mod_ai_gateway_mcp_proxy_endpoints (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    configuration NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_endpoints PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_endpoints_mcp_proxy_id_handle UNIQUE (mcp_proxy_id, handle),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_endpoints_mcp_proxy_id_id UNIQUE (mcp_proxy_id, id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_endpoints_org_id_mcp_proxy_id FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_endpoints_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_endpoints_2 CHECK (name IS NULL OR LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_endpoints_3 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_endpoints_4 CHECK (ISJSON(configuration, VALUE) = 1)
);

CREATE TABLE mod_ai_gateway_mcp_proxy_endpoint_environments (
    endpoint_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    status NVARCHAR(40) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_endpoint_environments PRIMARY KEY (endpoint_id, environment_id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_endpoint_environments_mcp__167b5681 UNIQUE (mcp_proxy_id, environment_id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_endpoint_environments_artifact_id UNIQUE (artifact_id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_endpoint_environments_mcp__898cb1ee FOREIGN KEY (mcp_proxy_id, endpoint_id) REFERENCES mod_ai_gateway_mcp_proxy_endpoints (mcp_proxy_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_endpoint_environments_org__850f3890 FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_endpoint_environments_1 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 20)
);

CREATE TABLE mod_ai_gateway_agent_model_configs (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    type NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_model_configs PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_agent_model_configs_agent_id_name UNIQUE (agent_id, name),
    CONSTRAINT uq_mod_ai_gateway_agent_model_configs_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_agent_model_configs_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_agent_model_configs_2 CHECK (LEN(CONCAT(CAST(type AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_ai_gateway_agent_model_configs_3 CHECK (type IN ('llm', 'mcp', 'agent'))
);

CREATE TABLE mod_ai_gateway_agent_model_config_llm (
    config_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    llm_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    policy_configuration NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_model_config_llm PRIMARY KEY (config_id, environment_id),
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_llm_org_id_config_id FOREIGN KEY (org_id, config_id) REFERENCES mod_ai_gateway_agent_model_configs (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_llm_org_id_llm_proxy_id FOREIGN KEY (org_id, llm_proxy_id) REFERENCES mod_ai_gateway_llm_proxies (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_agent_model_config_llm_1 CHECK (ISJSON(policy_configuration, VALUE) = 1)
);
CREATE INDEX idx_mod_ai_gateway_agent_model_config_llm_llm_proxy_id ON mod_ai_gateway_agent_model_config_llm (llm_proxy_id);

CREATE TABLE mod_ai_gateway_agent_model_config_mcp (
    config_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    scope_recorded_at DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_model_config_mcp PRIMARY KEY (config_id),
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_mcp_org_id_config_id FOREIGN KEY (org_id, config_id) REFERENCES mod_ai_gateway_agent_model_configs (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_mcp_org_id_mcp_proxy_id FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id)
);
CREATE INDEX idx_mod_ai_gateway_agent_model_config_mcp_mcp_proxy_id ON mod_ai_gateway_agent_model_config_mcp (mcp_proxy_id);

CREATE TABLE mod_ai_gateway_agent_model_config_mcp_envs (
    config_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mapping_artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NULL,
    excluded BIT NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_model_config_mcp_envs PRIMARY KEY (config_id, environment_id),
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_mcp_envs_org_id_config_id FOREIGN KEY (org_id, config_id) REFERENCES mod_ai_gateway_agent_model_configs (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_mcp_envs_org_id_m_72ed0dfb FOREIGN KEY (org_id, mapping_artifact_id) REFERENCES mod_ai_gateway_mcp_proxy_mappings (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_mcp_envs_org_id_m_3792f700 FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id)
);
CREATE INDEX idx_mod_ai_gateway_agent_model_config_mcp_envs_mapping_96cf89a6 ON mod_ai_gateway_agent_model_config_mcp_envs (mapping_artifact_id);
CREATE INDEX idx_mod_ai_gateway_agent_model_config_mcp_envs_mcp_proxy_id ON mod_ai_gateway_agent_model_config_mcp_envs (mcp_proxy_id);

CREATE TABLE mod_ai_gateway_agent_model_config_vars (
    config_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    variable_key NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    variable_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_model_config_vars PRIMARY KEY NONCLUSTERED (config_id, environment_id, variable_key),
    CONSTRAINT fk_mod_ai_gateway_agent_model_config_vars_org_id_config_id FOREIGN KEY (org_id, config_id) REFERENCES mod_ai_gateway_agent_model_configs (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_agent_model_config_vars_1 CHECK (LEN(CONCAT(CAST(variable_key AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_agent_model_config_vars_2 CHECK (LEN(CONCAT(CAST(variable_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_ai_gateway_ai_applications (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_ai_applications PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_ai_applications_agent_id_environment_id UNIQUE (agent_id, environment_id),
    CONSTRAINT ck_mod_ai_gateway_ai_applications_1 CHECK (LEN(CONCAT(CAST(handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_ai_applications_2 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_ai_gateway_api_keys (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    key_hash NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    masked_key NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    status NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    purpose INT NOT NULL,
    expires_at DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_api_keys PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_api_keys_artifact_id_name UNIQUE (artifact_id, name),
    CONSTRAINT fk_mod_ai_gateway_api_keys_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_api_keys_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_api_keys_2 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_api_keys_3 CHECK (LEN(CONCAT(CAST(key_hash AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_api_keys_4 CHECK (LEN(CONCAT(CAST(masked_key AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_api_keys_5 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16)
);
CREATE INDEX idx_mod_ai_gateway_api_keys_key_hash ON mod_ai_gateway_api_keys (key_hash);

CREATE TABLE mod_ai_gateway_agent_exposures (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    protocol NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_exposures PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_agent_exposures_agent_id_environment_id UNIQUE (agent_id, environment_id),
    CONSTRAINT uq_mod_ai_gateway_agent_exposures_artifact_id UNIQUE (artifact_id),
    CONSTRAINT fk_mod_ai_gateway_agent_exposures_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_agent_exposures_1 CHECK (LEN(CONCAT(CAST(protocol AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_ai_gateway_agent_exposures_2 CHECK (protocol IN ('a2a', 'rest'))
);

CREATE TABLE mod_ai_gateway_agent_cards (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source_url NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    card NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    card_hash NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    fetched_at DATETIMEOFFSET(6) NULL,
    status NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    attempt_count INT NOT NULL,
    last_error NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    next_attempt_at DATETIMEOFFSET(6) NULL,
    claimed_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    claimed_until DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_agent_cards PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_agent_cards_agent_id_environment_id UNIQUE (agent_id, environment_id),
    CONSTRAINT ck_mod_ai_gateway_agent_cards_1 CHECK (LEN(CONCAT(CAST(source AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_mod_ai_gateway_agent_cards_2 CHECK (source_url IS NULL OR LEN(CONCAT(CAST(source_url AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 2048),
    CONSTRAINT ck_mod_ai_gateway_agent_cards_3 CHECK (card IS NULL OR ISJSON(card, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_agent_cards_4 CHECK (card_hash IS NULL OR LEN(CONCAT(CAST(card_hash AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_ai_gateway_agent_cards_5 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_mod_ai_gateway_agent_cards_6 CHECK (claimed_by IS NULL OR LEN(CONCAT(CAST(claimed_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_ai_gateway_agent_cards_status_next_attempt_at ON mod_ai_gateway_agent_cards (status, next_attempt_at);

CREATE TABLE mod_ai_gateway_a2a_proxies (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    agent_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    environment_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    artifact_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    upstream_auth_header NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_a2a_proxies PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_a2a_proxies_agent_id_environment_id UNIQUE (agent_id, environment_id),
    CONSTRAINT uq_mod_ai_gateway_a2a_proxies_artifact_id UNIQUE (artifact_id),
    CONSTRAINT fk_mod_ai_gateway_a2a_proxies_org_id_artifact_id FOREIGN KEY (org_id, artifact_id) REFERENCES mod_ai_gateway_artifacts (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_a2a_proxies_1 CHECK (upstream_auth_header IS NULL OR LEN(CONCAT(CAST(upstream_auth_header AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);

CREATE TABLE mod_ai_gateway_locks (
    name NVARCHAR(256) COLLATE Latin1_General_100_BIN2 NOT NULL,
    owner NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    expires_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_mod_ai_gateway_locks PRIMARY KEY (name),
    CONSTRAINT ck_mod_ai_gateway_locks_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 128),
    CONSTRAINT ck_mod_ai_gateway_locks_2 CHECK (owner IS NULL OR LEN(CONCAT(CAST(owner AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
INSERT INTO mod_ai_gateway_locks (name) VALUES (N'drift_scan');

CREATE TABLE mod_ai_gateway_budgets (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    budget_key NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    origin NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    display_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    description NVARCHAR(2046) COLLATE Latin1_General_100_BIN2 NULL,
    status NVARCHAR(32) COLLATE Latin1_General_100_BIN2 NOT NULL,
    limit_config NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    filters NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    exemptions NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    thresholds NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    channels NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NULL,
    labels NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_by NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_budgets PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_budgets_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_mod_ai_gateway_budgets_org_id_id UNIQUE (org_id, id),
    CONSTRAINT uq_mod_ai_gateway_budgets_org_id_budget_key UNIQUE (org_id, budget_key),
    CONSTRAINT ck_mod_ai_gateway_budgets_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_budgets_2 CHECK (LEN(CONCAT(CAST(budget_key AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_ai_gateway_budgets_3 CHECK (LEN(CONCAT(CAST(origin AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_ai_gateway_budgets_4 CHECK (LEN(CONCAT(CAST(display_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_budgets_5 CHECK (description IS NULL OR LEN(CONCAT(CAST(description AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 1023),
    CONSTRAINT ck_mod_ai_gateway_budgets_6 CHECK (LEN(CONCAT(CAST(status AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 16),
    CONSTRAINT ck_mod_ai_gateway_budgets_7 CHECK (ISJSON(limit_config, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_budgets_8 CHECK (ISJSON(filters, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_budgets_9 CHECK (ISJSON(exemptions, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_budgets_10 CHECK (thresholds IS NULL OR ISJSON(thresholds, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_budgets_11 CHECK (channels IS NULL OR ISJSON(channels, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_budgets_12 CHECK (ISJSON(labels, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_budgets_13 CHECK (created_by IS NULL OR LEN(CONCAT(CAST(created_by AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_budgets_14 CHECK (origin IN ('control_plane', 'gateway_api'))
);

CREATE TABLE mod_ai_gateway_budget_usage (
    budget_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    budget_usage_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    budget_usage NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    period_start DATETIMEOFFSET(6) NOT NULL,
    source NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    spent NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    unpriced_requests BIGINT NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_budget_usage PRIMARY KEY (budget_id, budget_usage_id, period_start, source),
    CONSTRAINT fk_mod_ai_gateway_budget_usage_org_id_budget_id FOREIGN KEY (org_id, budget_id) REFERENCES mod_ai_gateway_budgets (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_budget_usage_1 CHECK (ISJSON(budget_usage, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_budget_usage_2 CHECK (LEN(CONCAT(CAST(source AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_ai_gateway_budget_usage_3 CHECK (LEN(CONCAT(CAST(spent AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32)
);
CREATE INDEX idx_mod_ai_gateway_budget_usage_org_id_budget_id_period_start ON mod_ai_gateway_budget_usage (org_id, budget_id, period_start);

CREATE TABLE mod_ai_gateway_cost_usage (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    month DATETIMEOFFSET(6) NOT NULL,
    cost_key NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    source NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    dimensions NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    cost NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NOT NULL,
    missing_price_requests BIGINT NOT NULL,
    usage_unavailable_requests BIGINT NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_cost_usage PRIMARY KEY (org_id, month, cost_key, source),
    CONSTRAINT ck_mod_ai_gateway_cost_usage_1 CHECK (LEN(CONCAT(CAST(source AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_ai_gateway_cost_usage_2 CHECK (ISJSON(dimensions, VALUE) = 1),
    CONSTRAINT ck_mod_ai_gateway_cost_usage_3 CHECK (LEN(CONCAT(CAST(cost AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32)
);
CREATE INDEX idx_mod_ai_gateway_cost_usage_month ON mod_ai_gateway_cost_usage (month);

CREATE TABLE mod_ai_gateway_model_prices (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    model NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NULL,
    input_per_million NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NULL,
    output_per_million NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NULL,
    cached_input_per_million NVARCHAR(64) COLLATE Latin1_General_100_BIN2 NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_model_prices PRIMARY KEY NONCLUSTERED (org_id, model),
    CONSTRAINT ck_mod_ai_gateway_model_prices_1 CHECK (LEN(CONCAT(CAST(model AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_model_prices_2 CHECK (provider IS NULL OR LEN(CONCAT(CAST(provider AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 64),
    CONSTRAINT ck_mod_ai_gateway_model_prices_3 CHECK (input_per_million IS NULL OR LEN(CONCAT(CAST(input_per_million AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_mod_ai_gateway_model_prices_4 CHECK (output_per_million IS NULL OR LEN(CONCAT(CAST(output_per_million AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32),
    CONSTRAINT ck_mod_ai_gateway_model_prices_5 CHECK (cached_input_per_million IS NULL OR LEN(CONCAT(CAST(cached_input_per_million AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 32)
);
CREATE INDEX idx_mod_ai_gateway_model_prices_org_id_provider ON mod_ai_gateway_model_prices (org_id, provider);

CREATE TABLE mod_ai_gateway_gateway_span_keys (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    sent BIT NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_gateway_span_keys PRIMARY KEY (id)
);
CREATE INDEX idx_mod_ai_gateway_gateway_span_keys_org_id_gateway_id ON mod_ai_gateway_gateway_span_keys (org_id, gateway_id);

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
    detached BIT NOT NULL,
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

CREATE TABLE mod_ai_gateway_mcp_proxy_issuers (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    issuer NVARCHAR(512) COLLATE Latin1_General_100_BIN2 NOT NULL,
    audience NVARCHAR(1024) COLLATE Latin1_General_100_BIN2 NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_issuers PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_issuers_mcp_proxy_id_issuer UNIQUE (mcp_proxy_id, issuer),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_issuers_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_issuers_org_id_mcp_proxy_id FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_issuers_1 CHECK (audience IS NULL OR LEN(CONCAT(CAST(audience AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 512)
);

CREATE TABLE mod_ai_gateway_mcp_proxy_tool_rules (
    id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mcp_proxy_issuer_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    tool_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    tool_name_length INT NOT NULL,
    claims NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_tool_rules PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_tool_rules_mcp_proxy_issue_e35a7658 UNIQUE (mcp_proxy_issuer_id, tool_name, tool_name_length),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_tool_rules_org_id_mcp_prox_e2f6556b FOREIGN KEY (org_id, mcp_proxy_issuer_id) REFERENCES mod_ai_gateway_mcp_proxy_issuers (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_tool_rules_1 CHECK (LEN(CONCAT(CAST(tool_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255),
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_tool_rules_2 CHECK (ISJSON(claims, VALUE) = 1)
);

CREATE TABLE mod_ai_gateway_llm_proxy_providers (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    key_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NULL,
    releasing BIT NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_llm_proxy_providers PRIMARY KEY (proxy_id, provider_id),
    CONSTRAINT fk_mod_ai_gateway_llm_proxy_providers_org_id_proxy_id FOREIGN KEY (org_id, proxy_id) REFERENCES mod_ai_gateway_llm_proxies (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_llm_proxy_providers_1 CHECK (key_name IS NULL OR LEN(CONCAT(CAST(key_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_ai_gateway_llm_proxy_providers_provider_id ON mod_ai_gateway_llm_proxy_providers (provider_id);

CREATE TABLE mod_ai_gateway_llm_provider_key_revocations (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    provider_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    key_name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_llm_provider_key_revocations PRIMARY KEY NONCLUSTERED (provider_id, key_name),
    CONSTRAINT ck_mod_ai_gateway_llm_provider_key_revocations_1 CHECK (LEN(CONCAT(CAST(key_name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_ai_gateway_llm_provider_key_revocations_org_id ON mod_ai_gateway_llm_provider_key_revocations (org_id);

CREATE TABLE mod_ai_gateway_llm_proxy_retirements (
    proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    proxy_handle NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_llm_proxy_retirements PRIMARY KEY (proxy_id),
    CONSTRAINT ck_mod_ai_gateway_llm_proxy_retirements_1 CHECK (LEN(CONCAT(CAST(proxy_handle AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
CREATE INDEX idx_mod_ai_gateway_llm_proxy_retirements_org_id ON mod_ai_gateway_llm_proxy_retirements (org_id);
