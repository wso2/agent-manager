-- Code generated from db_migrations/schema/001_baseline.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE projects (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_projects PRIMARY KEY (id),
    CONSTRAINT uq_projects_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_projects_org_id_id UNIQUE (org_id, id)
);

CREATE TABLE environments (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    is_production INTEGER NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_environments PRIMARY KEY (id),
    CONSTRAINT uq_environments_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_environments_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_environments_1 CHECK (is_production IN (0, 1))
);

CREATE TABLE agents (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    provisioning_type TEXT NOT NULL,
    deleting_at TIMESTAMP,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_agents PRIMARY KEY (id),
    CONSTRAINT uq_agents_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_agents_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_agents_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id),
    CONSTRAINT ck_agents_1 CHECK (provisioning_type IN ('external', 'internal'))
);
CREATE INDEX idx_agents_org_id_project_id ON agents (org_id, project_id);

CREATE TABLE agent_labels (
    agent_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    label_key TEXT NOT NULL,
    label_value TEXT,
    CONSTRAINT pk_agent_labels PRIMARY KEY (agent_id, label_key),
    CONSTRAINT fk_agent_labels_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_agent_labels_org_id_label_key_label_value ON agent_labels (org_id, label_key, label_value);

CREATE TABLE agent_identities (
    id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    thunder_agent_id TEXT,
    thunder_client_id TEXT,
    status TEXT NOT NULL,
    attempt_count INTEGER NOT NULL,
    last_error TEXT,
    next_retry_at TIMESTAMP,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    requested_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_agent_identities PRIMARY KEY (id),
    CONSTRAINT uq_agent_identities_agent_id_environment_id UNIQUE (agent_id, environment_id),
    CONSTRAINT fk_agent_identities_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_agent_identities_org_id_environment_id FOREIGN KEY (org_id, environment_id) REFERENCES environments (org_id, id),
    CONSTRAINT ck_agent_identities_1 CHECK (status IN ('pending', 'in_progress', 'completed', 'failed'))
);
CREATE INDEX idx_agent_identities_status_next_retry_at ON agent_identities (status, next_retry_at);

CREATE TABLE agent_external_identities (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    source TEXT NOT NULL,
    issuer TEXT NOT NULL,
    claims TEXT NOT NULL,
    claims_hash TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_agent_external_identities PRIMARY KEY (id),
    CONSTRAINT uq_agent_external_identities_agent_id UNIQUE (agent_id),
    CONSTRAINT uq_agent_external_identities_org_id_claims_hash UNIQUE (org_id, claims_hash),
    CONSTRAINT fk_agent_external_identities_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_agent_external_identities_1 CHECK (json_valid(claims)),
    CONSTRAINT ck_agent_external_identities_2 CHECK (source IN ('trusted_idp'))
);
CREATE INDEX idx_agent_external_identities_org_id_issuer ON agent_external_identities (org_id, issuer);

CREATE TABLE agent_external_identity_issuers (
    org_id TEXT NOT NULL,
    issuer TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_agent_external_identity_issuers PRIMARY KEY (org_id, issuer)
);

CREATE TABLE llm_provider_templates (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    metadata TEXT,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_llm_provider_templates PRIMARY KEY (id),
    CONSTRAINT uq_llm_provider_templates_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT ck_llm_provider_templates_1 CHECK (metadata IS NULL OR json_valid(metadata))
);

CREATE TABLE llm_providers (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    template_handle TEXT NOT NULL,
    upstream TEXT NOT NULL,
    model_providers TEXT,
    openapi TEXT,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_llm_providers PRIMARY KEY (id),
    CONSTRAINT uq_llm_providers_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT ck_llm_providers_1 CHECK (json_valid(upstream)),
    CONSTRAINT ck_llm_providers_2 CHECK (model_providers IS NULL OR json_valid(model_providers))
);
CREATE INDEX idx_llm_providers_org_id_template_handle ON llm_providers (org_id, template_handle);

CREATE TABLE mcp_servers (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    project_id TEXT,
    display_name TEXT NOT NULL,
    description TEXT,
    url TEXT NOT NULL,
    auth_type TEXT,
    auth_header TEXT,
    secret_id TEXT,
    spec_versions TEXT,
    tools TEXT,
    prompts TEXT,
    resources TEXT,
    server_info TEXT,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mcp_servers PRIMARY KEY (id),
    CONSTRAINT uq_mcp_servers_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT fk_mcp_servers_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id),
    CONSTRAINT ck_mcp_servers_1 CHECK (spec_versions IS NULL OR json_valid(spec_versions)),
    CONSTRAINT ck_mcp_servers_2 CHECK (tools IS NULL OR json_valid(tools)),
    CONSTRAINT ck_mcp_servers_3 CHECK (prompts IS NULL OR json_valid(prompts)),
    CONSTRAINT ck_mcp_servers_4 CHECK (resources IS NULL OR json_valid(resources)),
    CONSTRAINT ck_mcp_servers_5 CHECK (server_info IS NULL OR json_valid(server_info))
);
CREATE INDEX idx_mcp_servers_org_id_project_id ON mcp_servers (org_id, project_id);

CREATE TABLE models (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    version TEXT NOT NULL,
    model_name TEXT NOT NULL,
    routing TEXT,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_models PRIMARY KEY (id),
    CONSTRAINT uq_models_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_models_org_id_model_name UNIQUE (org_id, model_name),
    CONSTRAINT uq_models_org_id_id UNIQUE (org_id, id),
    CONSTRAINT ck_models_1 CHECK (routing IS NULL OR json_valid(routing))
);

CREATE TABLE model_targets (
    model_id TEXT NOT NULL,
    position INTEGER NOT NULL,
    org_id TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    upstream_name TEXT NOT NULL,
    alias TEXT,
    CONSTRAINT pk_model_targets PRIMARY KEY (model_id, position),
    CONSTRAINT fk_model_targets_org_id_model_id FOREIGN KEY (org_id, model_id) REFERENCES models (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_model_targets_org_id_provider_id ON model_targets (org_id, provider_id);

CREATE TABLE model_endpoint_refs (
    model_id TEXT NOT NULL,
    position INTEGER NOT NULL,
    org_id TEXT NOT NULL,
    endpoint_handle TEXT NOT NULL,
    CONSTRAINT pk_model_endpoint_refs PRIMARY KEY (model_id, position),
    CONSTRAINT uq_model_endpoint_refs_model_id_endpoint_handle UNIQUE (model_id, endpoint_handle),
    CONSTRAINT fk_model_endpoint_refs_org_id_model_id FOREIGN KEY (org_id, model_id) REFERENCES models (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_model_endpoint_refs_org_id_endpoint_handle ON model_endpoint_refs (org_id, endpoint_handle);

CREATE TABLE model_endpoints (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    version TEXT NOT NULL,
    context TEXT NOT NULL,
    inbound_format TEXT NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_model_endpoints PRIMARY KEY (id),
    CONSTRAINT uq_model_endpoints_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_model_endpoints_org_id_context UNIQUE (org_id, context),
    CONSTRAINT ck_model_endpoints_1 CHECK (inbound_format IN ('openai', 'anthropic', 'gemini'))
);

CREATE TABLE subscription_plans (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    status TEXT NOT NULL,
    expiry_time TIMESTAMP,
    created_by TEXT,
    updated_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    source_changed_at TIMESTAMP,
    origin TEXT NOT NULL,
    deprecated_at TIMESTAMP,
    CONSTRAINT pk_subscription_plans PRIMARY KEY (id),
    CONSTRAINT uq_subscription_plans_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_subscription_plans_org_id_id UNIQUE (org_id, id)
);

CREATE TABLE subscription_plan_conditions (
    org_id TEXT NOT NULL,
    plan_id TEXT NOT NULL,
    condition_id TEXT NOT NULL,
    condition_type TEXT NOT NULL,
    params BLOB NOT NULL,
    sort_order INTEGER NOT NULL,
    CONSTRAINT pk_subscription_plan_conditions PRIMARY KEY (plan_id, condition_id),
    CONSTRAINT fk_subscription_plan_conditions_org_id_plan_id FOREIGN KEY (org_id, plan_id) REFERENCES subscription_plans (org_id, id) ON DELETE CASCADE
);

CREATE TABLE managed_resources (
    kind TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    manager TEXT NOT NULL,
    source_label TEXT NOT NULL,
    revision INTEGER NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_managed_resources PRIMARY KEY (kind, resource_id)
);
CREATE INDEX idx_managed_resources_org_id_kind_manager ON managed_resources (org_id, kind, manager);

CREATE TABLE secrets (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    owner_kind TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    ciphertext BLOB,
    key_id TEXT,
    external_ref TEXT,
    version INTEGER NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_secrets PRIMARY KEY (id),
    CONSTRAINT uq_secrets_org_id_id UNIQUE (org_id, id)
);
CREATE INDEX idx_secrets_org_id_owner_kind_owner_id ON secrets (org_id, owner_kind, owner_id);

CREATE TABLE secret_jobs (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    secret_id TEXT NOT NULL,
    owner_kind TEXT NOT NULL,
    action TEXT NOT NULL,
    provider TEXT,
    external_ref TEXT,
    staged_provider TEXT,
    staged_ref TEXT,
    version INTEGER,
    attempts INTEGER NOT NULL,
    last_error TEXT,
    available_at TIMESTAMP NOT NULL,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_secret_jobs PRIMARY KEY (id)
);
CREATE INDEX idx_secret_jobs_available_at_id ON secret_jobs (available_at, id);
CREATE INDEX idx_secret_jobs_secret_id ON secret_jobs (secret_id);
CREATE INDEX idx_secret_jobs_provider_external_ref ON secret_jobs (provider, external_ref);

CREATE TABLE identity_providers (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    type TEXT NOT NULL,
    config TEXT NOT NULL,
    credential_ref TEXT,
    created_by TEXT,
    updated_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_identity_providers PRIMARY KEY (id),
    CONSTRAINT uq_identity_providers_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_identity_providers_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_identity_providers_org_id_credential_ref FOREIGN KEY (org_id, credential_ref) REFERENCES secrets (org_id, id),
    CONSTRAINT ck_identity_providers_1 CHECK (json_valid(config))
);
CREATE INDEX idx_identity_providers_credential_ref ON identity_providers (credential_ref);

CREATE TABLE oauth2_keys (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    identity_provider_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    consumer_key TEXT NOT NULL,
    config TEXT NOT NULL,
    registration_token_ref TEXT,
    created_by TEXT,
    updated_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_oauth2_keys PRIMARY KEY (id),
    CONSTRAINT uq_oauth2_keys_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_oauth2_keys_org_id_identity_provider_id_consumer_key UNIQUE (org_id, identity_provider_id, consumer_key),
    CONSTRAINT fk_oauth2_keys_org_id_identity_provider_id FOREIGN KEY (org_id, identity_provider_id) REFERENCES identity_providers (org_id, id),
    CONSTRAINT fk_oauth2_keys_org_id_registration_token_ref FOREIGN KEY (org_id, registration_token_ref) REFERENCES secrets (org_id, id),
    CONSTRAINT ck_oauth2_keys_1 CHECK (json_valid(config))
);
CREATE INDEX idx_oauth2_keys_registration_token_ref ON oauth2_keys (registration_token_ref);

CREATE TABLE event_destinations (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT,
    kind TEXT NOT NULL,
    config TEXT NOT NULL,
    secret_id TEXT,
    availability TEXT NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_event_destinations PRIMARY KEY (id),
    CONSTRAINT uq_event_destinations_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_event_destinations_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_event_destinations_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_event_destinations_org_id_secret_id FOREIGN KEY (org_id, secret_id) REFERENCES secrets (org_id, id),
    CONSTRAINT ck_event_destinations_1 CHECK (json_valid(config)),
    CONSTRAINT ck_event_destinations_2 CHECK (availability IN ('all', 'org', 'projects'))
);
CREATE INDEX idx_event_destinations_secret_id ON event_destinations (secret_id);

CREATE TABLE event_destination_projects (
    destination_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    CONSTRAINT pk_event_destination_projects PRIMARY KEY (destination_id, project_id),
    CONSTRAINT fk_event_destination_projects_org_id_destination_id FOREIGN KEY (org_id, destination_id) REFERENCES event_destinations (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_event_destination_projects_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id)
);
CREATE INDEX idx_event_destination_projects_org_id_project_id ON event_destination_projects (org_id, project_id);

CREATE TABLE event_subscriptions (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    scope TEXT NOT NULL,
    project_id TEXT,
    agent_id TEXT,
    name TEXT NOT NULL,
    description TEXT,
    destination_id TEXT NOT NULL,
    enabled INTEGER NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_event_subscriptions PRIMARY KEY (id),
    CONSTRAINT uq_event_subscriptions_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_event_subscriptions_org_id_agent_id FOREIGN KEY (org_id, agent_id) REFERENCES agents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_event_subscriptions_org_id_project_id FOREIGN KEY (org_id, project_id) REFERENCES projects (org_id, id),
    CONSTRAINT fk_event_subscriptions_org_id_destination_id FOREIGN KEY (org_id, destination_id) REFERENCES event_destinations (org_id, id),
    CONSTRAINT ck_event_subscriptions_1 CHECK (enabled IN (0, 1)),
    CONSTRAINT ck_event_subscriptions_2 CHECK (scope IN ('org', 'project', 'agent')),
    CONSTRAINT ck_event_subscriptions_3 CHECK ((scope = 'org' AND project_id IS NULL AND agent_id IS NULL) OR (scope = 'project' AND project_id IS NOT NULL AND agent_id IS NULL) OR (scope = 'agent' AND project_id IS NOT NULL AND agent_id IS NOT NULL))
);
CREATE INDEX idx_event_subscriptions_org_id_scope_project_id_agent_id ON event_subscriptions (org_id, scope, project_id, agent_id);
CREATE INDEX idx_event_subscriptions_destination_id ON event_subscriptions (destination_id);

CREATE TABLE event_subscription_types (
    subscription_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    org_id TEXT NOT NULL,
    CONSTRAINT pk_event_subscription_types PRIMARY KEY (subscription_id, event_type),
    CONSTRAINT fk_event_subscription_types_org_id_subscription_id FOREIGN KEY (org_id, subscription_id) REFERENCES event_subscriptions (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_event_subscription_types_event_type ON event_subscription_types (event_type);

CREATE TABLE event_subscription_environments (
    subscription_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    CONSTRAINT pk_event_subscription_environments PRIMARY KEY (subscription_id, environment_id),
    CONSTRAINT fk_event_subscription_environments_org_id_subscription_id FOREIGN KEY (org_id, subscription_id) REFERENCES event_subscriptions (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_event_subscription_environments_org_id_environment_id FOREIGN KEY (org_id, environment_id) REFERENCES environments (org_id, id)
);

CREATE TABLE event_outbox (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    body TEXT NOT NULL,
    available_at TIMESTAMP NOT NULL,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    CONSTRAINT pk_event_outbox PRIMARY KEY (id),
    CONSTRAINT ck_event_outbox_1 CHECK (json_valid(body))
);
CREATE INDEX idx_event_outbox_available_at_id ON event_outbox (available_at, id);

CREATE TABLE event_deliveries (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    destination_id TEXT NOT NULL,
    event_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    event_scope TEXT,
    project_id TEXT,
    agent_id TEXT,
    environment_id TEXT,
    status TEXT NOT NULL,
    attempts INTEGER NOT NULL,
    response_code INTEGER,
    last_error TEXT,
    delivered_at TIMESTAMP,
    claimed_by TEXT,
    claimed_until TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_event_deliveries PRIMARY KEY (id),
    CONSTRAINT uq_event_deliveries_destination_id_event_id UNIQUE (destination_id, event_id),
    CONSTRAINT fk_event_deliveries_org_id_destination_id FOREIGN KEY (org_id, destination_id) REFERENCES event_destinations (org_id, id) ON DELETE CASCADE
);
CREATE INDEX idx_event_deliveries_org_id_created_at ON event_deliveries (org_id, created_at);
CREATE INDEX idx_event_deliveries_destination_id_created_at ON event_deliveries (destination_id, created_at);
CREATE INDEX idx_event_deliveries_status_claimed_until ON event_deliveries (status, claimed_until);

CREATE TABLE event_delivery_subscriptions (
    delivery_id TEXT NOT NULL,
    subscription_id TEXT NOT NULL,
    CONSTRAINT pk_event_delivery_subscriptions PRIMARY KEY (delivery_id, subscription_id),
    CONSTRAINT fk_event_delivery_subscriptions_delivery_id FOREIGN KEY (delivery_id) REFERENCES event_deliveries (id) ON DELETE CASCADE
);
CREATE INDEX idx_event_delivery_subscriptions_subscription_id ON event_delivery_subscriptions (subscription_id);

CREATE TABLE audit_events (
    id TEXT NOT NULL,
    org_id TEXT,
    occurred_at TIMESTAMP NOT NULL,
    schema_version INTEGER NOT NULL,
    action TEXT NOT NULL,
    action_class TEXT NOT NULL,
    severity INTEGER NOT NULL,
    outcome TEXT NOT NULL,
    actor_type TEXT NOT NULL,
    actor_id TEXT,
    actor_display TEXT,
    actor_token_id TEXT,
    on_behalf_of TEXT,
    auth_method TEXT,
    surface TEXT NOT NULL,
    source_ip TEXT,
    user_agent TEXT,
    correlation_id TEXT,
    request_method TEXT,
    request_path TEXT,
    resource_type TEXT,
    resource_id TEXT,
    resource_name TEXT,
    project_name TEXT,
    environment_name TEXT,
    status_code INTEGER,
    error_code TEXT,
    error_message TEXT,
    required_permission TEXT,
    duration_ms INTEGER,
    details TEXT,
    CONSTRAINT pk_audit_events PRIMARY KEY (id),
    CONSTRAINT ck_audit_events_1 CHECK (details IS NULL OR json_valid(details)),
    CONSTRAINT ck_audit_events_2 CHECK (outcome IN ('success', 'failure', 'deny', 'unknown'))
);
CREATE INDEX idx_audit_events_org_id_occurred_at_id ON audit_events (org_id, occurred_at, id);
CREATE INDEX idx_audit_events_org_id_actor_id_occurred_at ON audit_events (org_id, actor_id, occurred_at);
CREATE INDEX idx_audit_events_org_id_resource_type_resource_id_occurred_at ON audit_events (org_id, resource_type, resource_id, occurred_at);
CREATE INDEX idx_audit_events_org_id_action_occurred_at ON audit_events (org_id, action, occurred_at);

CREATE TABLE usage_events (
    id TEXT NOT NULL,
    org_id TEXT,
    occurred_at TIMESTAMP NOT NULL,
    source TEXT NOT NULL,
    feature_code TEXT NOT NULL,
    username TEXT,
    session_id TEXT,
    status_code INTEGER,
    product_version TEXT NOT NULL,
    dimensions TEXT,
    CONSTRAINT pk_usage_events PRIMARY KEY (id),
    CONSTRAINT ck_usage_events_1 CHECK (dimensions IS NULL OR json_valid(dimensions))
);
CREATE INDEX idx_usage_events_org_id_occurred_at_id ON usage_events (org_id, occurred_at, id);
CREATE INDEX idx_usage_events_feature_code_occurred_at ON usage_events (feature_code, occurred_at);

CREATE TABLE locks (
    name TEXT NOT NULL,
    owner TEXT,
    expires_at TIMESTAMP,
    CONSTRAINT pk_locks PRIMARY KEY (name)
);
INSERT INTO locks (name) VALUES ('agent_identity.reconciler');

CREATE TABLE module_events (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    type TEXT NOT NULL,
    source TEXT NOT NULL,
    subject TEXT,
    data TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_module_events PRIMARY KEY (id),
    CONSTRAINT ck_module_events_1 CHECK (json_valid(data))
);

CREATE TABLE module_event_deliveries (
    event_id TEXT NOT NULL,
    module TEXT NOT NULL,
    attempts INTEGER NOT NULL,
    available_at TIMESTAMP NOT NULL,
    claimed_by TEXT,
    last_error TEXT,
    failed_at TIMESTAMP,
    CONSTRAINT pk_module_event_deliveries PRIMARY KEY (event_id, module),
    CONSTRAINT fk_module_event_deliveries_event_id FOREIGN KEY (event_id) REFERENCES module_events (id) ON DELETE CASCADE
);
CREATE INDEX idx_module_event_deliveries_available_at ON module_event_deliveries (available_at);

CREATE TABLE workload_credentials (
    id TEXT NOT NULL,
    module TEXT NOT NULL,
    workload TEXT NOT NULL,
    org_id TEXT,
    subject TEXT NOT NULL,
    secret_hash TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    revoked_at TIMESTAMP,
    CONSTRAINT pk_workload_credentials PRIMARY KEY (id)
);
CREATE INDEX idx_workload_credentials_module_workload ON workload_credentials (module, workload);

CREATE TABLE workload_instances (
    credential_id TEXT NOT NULL,
    instance TEXT NOT NULL,
    module TEXT NOT NULL,
    workload TEXT NOT NULL,
    protocol TEXT NOT NULL,
    version TEXT NOT NULL,
    first_seen TIMESTAMP NOT NULL,
    last_seen TIMESTAMP NOT NULL,
    CONSTRAINT pk_workload_instances PRIMARY KEY (credential_id, instance),
    CONSTRAINT fk_workload_instances_credential_id FOREIGN KEY (credential_id) REFERENCES workload_credentials (id) ON DELETE CASCADE
);
CREATE INDEX idx_workload_instances_module_workload_last_seen ON workload_instances (module, workload, last_seen);
