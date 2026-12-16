-- Code generated from modules/aigateway/schema/003_mcp_proxy_issuers.yaml by `make schema`. DO NOT EDIT.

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
