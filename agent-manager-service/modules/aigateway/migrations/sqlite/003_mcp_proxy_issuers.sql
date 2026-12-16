-- Code generated from modules/aigateway/schema/003_mcp_proxy_issuers.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_mcp_proxy_issuers (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    mcp_proxy_id TEXT NOT NULL,
    issuer TEXT NOT NULL,
    audience TEXT,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_issuers PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_issuers_mcp_proxy_id_issuer UNIQUE (mcp_proxy_id, issuer),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_issuers_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_issuers_org_id_mcp_proxy_id FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_ai_gateway_mcp_proxy_tool_rules (
    id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    mcp_proxy_issuer_id TEXT NOT NULL,
    tool_name TEXT NOT NULL,
    tool_name_length INTEGER NOT NULL,
    claims TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_tool_rules PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_tool_rules_mcp_proxy_issue_e35a7658 UNIQUE (mcp_proxy_issuer_id, tool_name, tool_name_length),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_tool_rules_org_id_mcp_prox_e2f6556b FOREIGN KEY (org_id, mcp_proxy_issuer_id) REFERENCES mod_ai_gateway_mcp_proxy_issuers (org_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_mod_ai_gateway_mcp_proxy_tool_rules_1 CHECK (json_valid(claims))
);
