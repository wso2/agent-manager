-- Code generated from modules/aigateway/schema/005_gateway_budget_imports.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_imported_budgets (
    budget_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    dpid NVARCHAR(80) COLLATE Latin1_General_100_BIN2 NOT NULL,
    revision BIGINT NOT NULL,
    removed_at DATETIMEOFFSET(6) NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    updated_at DATETIMEOFFSET(6) NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_imported_budgets PRIMARY KEY (budget_id, gateway_id),
    CONSTRAINT fk_mod_ai_gateway_imported_budgets_org_id_budget_id FOREIGN KEY (org_id, budget_id) REFERENCES mod_ai_gateway_budgets (org_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_mod_ai_gateway_imported_budgets_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id),
    CONSTRAINT ck_mod_ai_gateway_imported_budgets_1 CHECK (LEN(CONCAT(CAST(dpid AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 40)
);
CREATE INDEX idx_mod_ai_gateway_imported_budgets_org_id_gateway_id ON mod_ai_gateway_imported_budgets (org_id, gateway_id);

CREATE TABLE mod_ai_gateway_import_refused_budgets (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    gateway_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    name NVARCHAR(510) COLLATE Latin1_General_100_BIN2 NOT NULL,
    created_at DATETIMEOFFSET(6) NOT NULL,
    cleared_at DATETIMEOFFSET(6) NULL,
    CONSTRAINT pk_mod_ai_gateway_import_refused_budgets PRIMARY KEY NONCLUSTERED (org_id, gateway_id, name),
    CONSTRAINT fk_mod_ai_gateway_import_refused_budgets_org_id_gateway_id FOREIGN KEY (org_id, gateway_id) REFERENCES mod_ai_gateway_gateways (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_import_refused_budgets_1 CHECK (LEN(CONCAT(CAST(name AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= 255)
);
