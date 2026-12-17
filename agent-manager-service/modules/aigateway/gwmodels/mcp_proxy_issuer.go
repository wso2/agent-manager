// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package gwmodels

import (
	"time"

	"github.com/google/uuid"
)

// MCPProxyIssuer is one external token issuer an MCP proxy's owner accepts. Issuer is the exact iss
// URL of an issuer of one of the organization's identity providers; a nil Audience means the proxy's public URL.
type MCPProxyIssuer struct {
	UUID         uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID        string    `gorm:"column:org_id"`
	MCPProxyUUID uuid.UUID `gorm:"column:mcp_proxy_id"`
	Issuer       string    `gorm:"column:issuer"`
	Audience     *string   `gorm:"column:audience"`
	// Rules are stored in mod_ai_gateway_mcp_proxy_tool_rules; the issuer repository reads and writes them.
	Rules     []MCPProxyToolRule `gorm:"-"`
	CreatedAt time.Time          `gorm:"column:created_at"`
	UpdatedAt time.Time          `gorm:"column:updated_at"`
}

// TableName returns the table name for the MCPProxyIssuer model.
func (MCPProxyIssuer) TableName() string { return "mod_ai_gateway_mcp_proxy_issuers" }

// MCPToolClaim is one claim a token must carry: any one of Values satisfies it.
type MCPToolClaim struct {
	Claim  string   `json:"claim"`
	Values []string `json:"values"`
}

// MCPProxyToolRule is the claims a token of one issuer needs to call one tool. A tool without a row is open.
type MCPProxyToolRule struct {
	UUID           uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID          string    `gorm:"column:org_id"`
	IssuerUUID     uuid.UUID `gorm:"column:mcp_proxy_issuer_id"`
	ToolName       string    `gorm:"column:tool_name"`
	ToolNameLength int       `gorm:"column:tool_name_length"`
	// Claims is JSON text, written and read as a string so every driver scans it alike.
	Claims    string    `gorm:"column:claims"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for the MCPProxyToolRule model.
func (MCPProxyToolRule) TableName() string { return "mod_ai_gateway_mcp_proxy_tool_rules" }

// MCPProxyIssuerInput carries an issuer create or update into the service layer. Issuer is read on create only.
type MCPProxyIssuerInput struct {
	Issuer   string
	Audience *string
	Tools    []MCPToolRuleInput
}

// MCPToolRuleInput is the claims one tool needs.
type MCPToolRuleInput struct {
	Name   string
	Claims []MCPToolClaim
}

// MCPAgentRef names an agent connected to a proxy.
type MCPAgentRef struct {
	Name    string
	Project string
}

// MCPEnvironmentAudience is the audience tokens must carry in one environment.
type MCPEnvironmentAudience struct {
	Environment string
	Audience    string
}

// MCPToolAccess is who may call a tool: Restricted when the issuer has a rule for it, open otherwise.
type MCPToolAccess struct {
	Name       string
	Restricted bool
}

// MCPProxyIssuerView is an issuer with what is derived from the rest of the system.
type MCPProxyIssuerView struct {
	Issuer             MCPProxyIssuer
	Rules              []MCPProxyToolRuleView
	ConnectedAgents    []MCPAgentRef
	EffectiveAudiences []MCPEnvironmentAudience
	Tools              []MCPToolAccess
	// Trusted is false when no gateway of the organization trusts the issuer any more.
	Trusted bool
}

// MCPProxyToolRuleView is a stored rule with its claims decoded.
type MCPProxyToolRuleView struct {
	ToolName string
	Claims   []MCPToolClaim
}

// MCPProxyExternalAuth keeps an owner-configured proxy out of legacy Thunder fallback.
// Removing its final issuer means no accepted issuers, rather than implicit Thunder trust.
type MCPProxyExternalAuth struct {
	OrgID        string    `gorm:"column:org_id;primaryKey"`
	MCPProxyUUID uuid.UUID `gorm:"column:mcp_proxy_id;primaryKey"`
}

func (MCPProxyExternalAuth) TableName() string { return "mod_ai_gateway_mcp_proxy_external_auth" }
