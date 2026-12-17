-- Code generated from modules/aigateway/schema/004_mcp_proxy_external_auth.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_ai_gateway_mcp_proxy_external_auth (
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    mcp_proxy_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_mod_ai_gateway_mcp_proxy_external_auth PRIMARY KEY (org_id, mcp_proxy_id),
    CONSTRAINT fk_mod_ai_gateway_mcp_proxy_external_auth_org_id_mcp_proxy_id FOREIGN KEY (org_id, mcp_proxy_id) REFERENCES mod_ai_gateway_mcp_proxies (org_id, id) ON DELETE CASCADE
);
