-- Code generated from modules/aigateway/schema/005_gateway_budget_imports.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_imported_budgets (
    budget_id UUID NOT NULL,
    org_id UUID NOT NULL,
    gateway_id UUID NOT NULL,
    dpid VARCHAR(40) NOT NULL,
    revision BIGINT NOT NULL,
    removed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_imported_budgets PRIMARY KEY (budget_id, gateway_id),
    CONSTRAINT fk_mod_ai_gateway_imported_budgets_org_id_budget_id FOREIGN KEY (org_id, budget_id) REFERENCES mod_ai_gateway_budgets (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_imported_budgets_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id)
);
CREATE INDEX idx_mod_ai_gateway_imported_budgets_org_id_gateway_id ON mod_ai_gateway_imported_budgets (org_id, gateway_id);

CREATE TABLE mod_ai_gateway_import_refused_budgets (
    org_id UUID NOT NULL,
    gateway_id UUID NOT NULL,
    name VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    cleared_at TIMESTAMPTZ,
    CONSTRAINT pk_mod_ai_gateway_import_refused_budgets PRIMARY KEY (org_id, gateway_id, name),
    CONSTRAINT fk_mod_ai_gateway_import_refused_budgets_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE
);
