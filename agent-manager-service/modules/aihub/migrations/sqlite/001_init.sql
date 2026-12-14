-- Code generated from modules/aihub/schema/001_init.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_hub_subscription_plans (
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
    CONSTRAINT pk_mod_ai_hub_subscription_plans PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_subscription_plans_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_mod_ai_hub_subscription_plans_org_id_id UNIQUE (org_id, id)
);

CREATE TABLE mod_ai_hub_subscription_plan_conditions (
    org_id TEXT NOT NULL,
    plan_id TEXT NOT NULL,
    condition_id TEXT NOT NULL,
    condition_type TEXT NOT NULL,
    params BLOB NOT NULL,
    sort_order INTEGER NOT NULL,
    CONSTRAINT pk_mod_ai_hub_subscription_plan_conditions PRIMARY KEY (plan_id, condition_id),
    CONSTRAINT fk_mod_ai_hub_subscription_plan_conditions_org_id_plan_id FOREIGN KEY (org_id, plan_id) REFERENCES mod_ai_hub_subscription_plans (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_ai_hub_subscriptions (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    artifact_kind TEXT NOT NULL,
    artifact_handle TEXT NOT NULL,
    plan_id TEXT NOT NULL,
    subscriber_id TEXT NOT NULL,
    status TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    source_changed_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_hub_subscriptions PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_subscriptions_org_id_source_id UNIQUE (org_id, source_id),
    CONSTRAINT uq_mod_ai_hub_subscriptions_org_id_artifact_kind_artif_78ce39df UNIQUE (org_id, artifact_kind, artifact_handle, subscriber_id),
    CONSTRAINT uq_mod_ai_hub_subscriptions_org_id_id UNIQUE (org_id, id)
);

CREATE TABLE mod_ai_hub_webhook_secrets (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    type TEXT NOT NULL,
    reference_id TEXT,
    last_version INTEGER NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_hub_webhook_secrets PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_webhook_secrets_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_mod_ai_hub_webhook_secrets_org_id_id UNIQUE (org_id, id)
);
CREATE INDEX idx_mod_ai_hub_webhook_secrets_org_id_reference_id ON mod_ai_hub_webhook_secrets (org_id, reference_id);

CREATE TABLE mod_ai_hub_webhook_secret_versions (
    org_id TEXT NOT NULL,
    secret_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    secret_hash TEXT NOT NULL,
    masked_secret TEXT NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_hub_webhook_secret_versions PRIMARY KEY (secret_id, version),
    CONSTRAINT uq_mod_ai_hub_webhook_secret_versions_secret_hash UNIQUE (secret_hash),
    CONSTRAINT fk_mod_ai_hub_webhook_secret_versions_org_id_secret_id FOREIGN KEY (org_id, secret_id) REFERENCES mod_ai_hub_webhook_secrets (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_ai_hub_portals (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    handle TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    url TEXT NOT NULL,
    public_url TEXT,
    status TEXT NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_hub_portals PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_portals_org_id_handle UNIQUE (org_id, handle),
    CONSTRAINT uq_mod_ai_hub_portals_org_id_id UNIQUE (org_id, id),
    CONSTRAINT uq_mod_ai_hub_portals_org_id_url UNIQUE (org_id, url),
    CONSTRAINT ck_mod_ai_hub_portals_1 CHECK (status IN ('pending', 'active', 'failed'))
);

CREATE TABLE mod_ai_hub_publications (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    portal_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    is_draft INTEGER NOT NULL,
    status TEXT,
    portal_ref TEXT NOT NULL,
    display_name TEXT NOT NULL,
    version TEXT NOT NULL,
    description TEXT,
    endpoint_url TEXT NOT NULL,
    production_url TEXT,
    sandbox_url TEXT,
    card_url TEXT,
    definition TEXT,
    synced_definition TEXT,
    agent_visibility TEXT NOT NULL,
    tags TEXT,
    labels TEXT,
    subscription_plans TEXT,
    business_owner TEXT,
    business_owner_email TEXT,
    technical_owner TEXT,
    technical_owner_email TEXT,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_by TEXT,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_hub_publications PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_publications_org_id_item_id_portal_id_is_draft UNIQUE (org_id, item_id, portal_id, is_draft),
    CONSTRAINT uq_mod_ai_hub_publications_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_hub_publications_org_id_portal_id FOREIGN KEY (org_id, portal_id) REFERENCES mod_ai_hub_portals (org_id, id),
    CONSTRAINT ck_mod_ai_hub_publications_1 CHECK (is_draft IN (0, 1)),
    CONSTRAINT ck_mod_ai_hub_publications_2 CHECK (tags IS NULL OR json_valid(tags)),
    CONSTRAINT ck_mod_ai_hub_publications_3 CHECK (labels IS NULL OR json_valid(labels)),
    CONSTRAINT ck_mod_ai_hub_publications_4 CHECK (subscription_plans IS NULL OR json_valid(subscription_plans)),
    CONSTRAINT ck_mod_ai_hub_publications_5 CHECK (kind IN ('mcp-proxy', 'agent')),
    CONSTRAINT ck_mod_ai_hub_publications_6 CHECK (status IS NULL OR status IN ('PUBLISHED', 'DEPRECATED')),
    CONSTRAINT ck_mod_ai_hub_publications_7 CHECK (agent_visibility IN ('VISIBLE', 'HIDDEN'))
);
CREATE INDEX idx_mod_ai_hub_publications_portal_id ON mod_ai_hub_publications (portal_id);
CREATE INDEX idx_mod_ai_hub_publications_item_id ON mod_ai_hub_publications (item_id);

CREATE TABLE mod_ai_hub_publication_contents (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    publication_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    media_type TEXT NOT NULL,
    file_name TEXT,
    content BLOB NOT NULL,
    updated_by TEXT,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_hub_publication_contents PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_hub_publication_contents_org_id_publication_id_kind UNIQUE (org_id, publication_id, kind),
    CONSTRAINT fk_mod_ai_hub_publication_contents_org_id_publication_id FOREIGN KEY (org_id, publication_id) REFERENCES mod_ai_hub_publications (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_hub_publication_contents_1 CHECK (kind IN ('THUMBNAIL', 'LANDING_PAGE'))
);
