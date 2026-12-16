-- Code generated from modules/aigateway/schema/003_mcp_proxy_issuers.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_mcp_proxy_issuers (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    mcp_proxy_id UUID NOT NULL,
    issuer VARCHAR(512) NOT NULL,
    audience VARCHAR(512),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_issuers PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_issuers_mcp_proxy_id_issuer UNIQUE (mcp_proxy_id, issuer),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_issuers_org_id_id UNIQUE (org_id, id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_issuers_org_id_mcp_proxy_id FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id) ON DELETE CASCADE
);

CREATE TABLE mod_ai_gateway_mcp_proxy_tool_rules (
    id UUID NOT NULL,
    org_id UUID NOT NULL,
    mcp_proxy_issuer_id UUID NOT NULL,
    tool_name VARCHAR(255) NOT NULL,
    tool_name_length INTEGER NOT NULL,
    claims JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_tool_rules PRIMARY KEY (id),
    CONSTRAINT uq_mod_ai_gateway_mcp_proxy_tool_rules_mcp_proxy_issue_e35a7658 UNIQUE (mcp_proxy_issuer_id, tool_name, tool_name_length),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_tool_rules_org_id_mcp_prox_e2f6556b FOREIGN KEY (org_id, mcp_proxy_issuer_id) REFERENCES mod_ai_gateway_mcp_proxy_issuers (org_id, id) ON DELETE CASCADE
);
