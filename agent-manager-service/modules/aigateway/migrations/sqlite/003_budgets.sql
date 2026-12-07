-- Code generated from modules/aigateway/schema/003_budgets.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_budgets (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    name TEXT NOT NULL,
    budget_key TEXT NOT NULL,
    origin TEXT NOT NULL,
    display_name TEXT NOT NULL,
    description TEXT,
    status TEXT NOT NULL,
    limit_amount TEXT NOT NULL,
    limit_period TEXT NOT NULL,
    limit_action TEXT NOT NULL,
    limit_block_at INTEGER,
    split_by_type TEXT,
    split_by_expression TEXT,
    filters TEXT NOT NULL,
    exemptions TEXT NOT NULL,
    thresholds TEXT,
    channels TEXT,
    labels TEXT NOT NULL,
    created_by TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_budgets PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_budgets_org_id_name UNIQUE (org_id, name),
    CONSTRAINT uq_mod_ai_gateway_budgets_org_id_id UNIQUE (org_id, id),
    CONSTRAINT uq_mod_ai_gateway_budgets_org_id_budget_key UNIQUE (org_id, budget_key),
    CONSTRAINT ck_mod_ai_gateway_budgets_1 CHECK (json_valid(filters)),
    CONSTRAINT ck_mod_ai_gateway_budgets_2 CHECK (json_valid(exemptions)),
    CONSTRAINT ck_mod_ai_gateway_budgets_3 CHECK (thresholds IS NULL OR json_valid(thresholds)),
    CONSTRAINT ck_mod_ai_gateway_budgets_4 CHECK (channels IS NULL OR json_valid(channels)),
    CONSTRAINT ck_mod_ai_gateway_budgets_5 CHECK (json_valid(labels)),
    CONSTRAINT ck_mod_ai_gateway_budgets_6 CHECK (origin IN ('control_plane', 'gateway_api'))
);

CREATE TABLE mod_ai_gateway_budget_usage (
    budget_id TEXT NOT NULL,
    budget_usage_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    budget_usage TEXT NOT NULL,
    period_start TIMESTAMP NOT NULL,
    source TEXT NOT NULL,
    spent TEXT NOT NULL,
    unpriced_requests INTEGER NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_budget_usage PRIMARY KEY (budget_id, budget_usage_id, period_start, source),
    CONSTRAINT fk_mod_ai_gateway_budget_usage_org_id_budget_id FOREIGN KEY (org_id, budget_id) REFERENCES mod_ai_gateway_budgets (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_budget_usage_1 CHECK (json_valid(budget_usage))
);
CREATE INDEX idx_mod_ai_gateway_budget_usage_org_id_budget_id_period_start ON mod_ai_gateway_budget_usage (org_id, budget_id, period_start);

CREATE TABLE mod_ai_gateway_cost_usage (
    org_id TEXT NOT NULL,
    month TIMESTAMP NOT NULL,
    cost_key TEXT NOT NULL,
    source TEXT NOT NULL,
    dimensions TEXT NOT NULL,
    cost TEXT NOT NULL,
    missing_price_requests INTEGER NOT NULL,
    usage_unavailable_requests INTEGER NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_cost_usage PRIMARY KEY (org_id, month, cost_key, source),
    CONSTRAINT ck_mod_ai_gateway_cost_usage_1 CHECK (json_valid(dimensions))
);
CREATE INDEX idx_mod_ai_gateway_cost_usage_month ON mod_ai_gateway_cost_usage (month);
