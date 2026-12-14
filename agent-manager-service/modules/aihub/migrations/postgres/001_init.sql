-- Code generated from modules/aihub/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_hub_subscription_plans (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    handle VARCHAR(40) NOT NULL,
    display_name VARCHAR(255) NOT NULL,
    description VARCHAR(1023),
    status VARCHAR(20) NOT NULL,
    expiry_time TIMESTAMPTZ,
    created_by VARCHAR(200),
    updated_by VARCHAR(200),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    source_changed_at TIMESTAMPTZ,
    origin VARCHAR(255) NOT NULL,
    deprecated_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_ai_hub_subscription_plans PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_subscription_plans_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_mod_ai_hub_subscription_plans_org_id_id UNIQUE (org_id, id)
);

CREATE TABLE mod_ai_hub_subscription_plan_conditions (
    org_id UUID NOT NULL,
    plan_id UUID NOT NULL,
    condition_id VARCHAR(63) NOT NULL,
    condition_type VARCHAR(40) NOT NULL,
    params BYTEA NOT NULL,
    sort_order INTEGER NOT NULL,
    CONSTRAINT pk_mod_ai_hub_subscription_plan_conditions PRIMARY KEY (plan_id, condition_id),
    CONSTRAINT fk_mod_ai_hub_subscription_plan_conditions_org_id_plan_id FOREIGN KEY (org_id, plan_id) REFERENCES mod_ai_hub_subscription_plans (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_ai_hub_subscriptions (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    source_id VARCHAR(64) NOT NULL,
    artifact_kind VARCHAR(32) NOT NULL,
    artifact_handle VARCHAR(255) NOT NULL,
    plan_id UUID NOT NULL,
    subscriber_id VARCHAR(255) NOT NULL,
    status VARCHAR(20) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    source_changed_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_hub_subscriptions PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_subscriptions_org_id_source_id UNIQUE (org_id, source_id),
    CONSTRAINT uq_mod_ai_hub_subscriptions_org_id_artifact_kind_artif_78ce39df UNIQUE (org_id, artifact_kind, artifact_handle, subscriber_id),
    CONSTRAINT uq_mod_ai_hub_subscriptions_org_id_id UNIQUE (org_id, id)
);

CREATE TABLE mod_ai_hub_webhook_secrets (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    handle VARCHAR(40) NOT NULL,
    display_name VARCHAR(255) NOT NULL,
    type VARCHAR(20) NOT NULL,
    reference_id VARCHAR(50),
    last_version INTEGER NOT NULL,
    created_by VARCHAR(200),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_hub_webhook_secrets PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_webhook_secrets_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_mod_ai_hub_webhook_secrets_org_id_id UNIQUE (org_id, id)
);
CREATE INDEX idx_mod_ai_hub_webhook_secrets_org_id_reference_id ON mod_ai_hub_webhook_secrets (org_id, reference_id);

CREATE TABLE mod_ai_hub_webhook_secret_versions (
    org_id UUID NOT NULL,
    secret_id UUID NOT NULL,
    version INTEGER NOT NULL,
    secret_hash VARCHAR(255) NOT NULL,
    masked_secret VARCHAR(255) NOT NULL,
    created_by VARCHAR(200),
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_hub_webhook_secret_versions PRIMARY KEY (secret_id, version),
    CONSTRAINT uq_mod_ai_hub_webhook_secret_versions_secret_hash UNIQUE (secret_hash),
    CONSTRAINT fk_mod_ai_hub_webhook_secret_versions_org_id_secret_id FOREIGN KEY (org_id, secret_id) REFERENCES mod_ai_hub_webhook_secrets (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_ai_hub_portals (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    handle VARCHAR(40) NOT NULL,
    display_name VARCHAR(255) NOT NULL,
    description VARCHAR(1023),
    url VARCHAR(500) NOT NULL,
    public_url VARCHAR(500),
    status VARCHAR(16) NOT NULL,
    created_by VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_hub_portals PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_portals_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_mod_ai_hub_portals_org_id_id UNIQUE (org_id, id),
    CONSTRAINT uq_mod_ai_hub_portals_org_id_url UNIQUE (org_id, url),
    CONSTRAINT ck_mod_ai_hub_portals_1 CHECK (status IN ('pending', 'active', 'failed'))
);

CREATE TABLE mod_ai_hub_publications (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    portal_id UUID NOT NULL,
    item_id UUID NOT NULL,
    kind VARCHAR(20) NOT NULL,
    is_draft BOOLEAN NOT NULL,
    status VARCHAR(16),
    portal_ref VARCHAR(255) NOT NULL,
    display_name VARCHAR(255) NOT NULL,
    version VARCHAR(30) NOT NULL,
    description VARCHAR(1023),
    endpoint_url VARCHAR(2048) NOT NULL,
    production_url VARCHAR(255),
    sandbox_url VARCHAR(255),
    card_url VARCHAR(2048),
    definition TEXT,
    synced_definition TEXT,
    agent_visibility VARCHAR(10) NOT NULL,
    tags JSONB,
    labels JSONB,
    subscription_plans JSONB,
    business_owner VARCHAR(255),
    business_owner_email VARCHAR(255),
    technical_owner VARCHAR(255),
    technical_owner_email VARCHAR(255),
    created_by VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL,
    updated_by VARCHAR(255),
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_hub_publications PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_publications_org_id_item_id_portal_id_is_draft UNIQUE (org_id, item_id, portal_id, is_draft),
    CONSTRAINT uq_mod_ai_hub_publications_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_hub_publications_org_id_portal_id FOREIGN KEY (org_id, portal_id) REFERENCES mod_ai_hub_portals (org_id, id),
    CONSTRAINT ck_mod_ai_hub_publications_1 CHECK (kind IN ('mcp-proxy', 'agent')),
    CONSTRAINT ck_mod_ai_hub_publications_2 CHECK (status IS NULL OR status IN ('PUBLISHED', 'DEPRECATED')),
    CONSTRAINT ck_mod_ai_hub_publications_3 CHECK (agent_visibility IN ('VISIBLE', 'HIDDEN'))
);
CREATE INDEX idx_mod_ai_hub_publications_portal_id ON mod_ai_hub_publications (portal_id);
CREATE INDEX idx_mod_ai_hub_publications_item_id ON mod_ai_hub_publications (item_id);

CREATE TABLE mod_ai_hub_publication_contents (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    publication_id UUID NOT NULL,
    kind VARCHAR(20) NOT NULL,
    media_type VARCHAR(64) NOT NULL,
    file_name VARCHAR(255),
    content BYTEA NOT NULL,
    updated_by VARCHAR(255),
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_hub_publication_contents PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_publication_contents_org_id_publication_id_kind UNIQUE (org_id, publication_id, kind),
    CONSTRAINT fk_mod_ai_hub_publication_contents_org_id_publication_id FOREIGN KEY (org_id, publication_id) REFERENCES mod_ai_hub_publications (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_hub_publication_contents_1 CHECK (kind IN ('THUMBNAIL', 'LANDING_PAGE'))
);
