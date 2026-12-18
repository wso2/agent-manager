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

package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// MCPServer is an organization's MCP server as stored.
type MCPServer struct {
	ID     uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID  uuid.UUID `gorm:"column:org_id"`
	Handle string    `gorm:"column:handle"`
	// ProjectID is the project the server lives in; nil for an organization-level server.
	ProjectID   *uuid.UUID `gorm:"column:project_id"`
	DisplayName string     `gorm:"column:display_name"`
	Description *string    `gorm:"column:description"`
	URL         string     `gorm:"column:url"`
	AuthType    *string    `gorm:"column:auth_type"`
	AuthHeader  *string    `gorm:"column:auth_header"`
	// SecretID names the credential in the secrets store, or is nil when the server has none.
	SecretID     *uuid.UUID      `gorm:"column:secret_id"`
	SpecVersions json.RawMessage `gorm:"column:spec_versions;serializer:json"`
	Tools        json.RawMessage `gorm:"column:tools;serializer:json"`
	Prompts      json.RawMessage `gorm:"column:prompts;serializer:json"`
	Resources    json.RawMessage `gorm:"column:resources;serializer:json"`
	ServerInfo   json.RawMessage `gorm:"column:server_info;serializer:json"`
	CreatedBy    *string         `gorm:"column:created_by"`
	CreatedAt    time.Time       `gorm:"column:created_at"`
	UpdatedAt    time.Time       `gorm:"column:updated_at"`
}

func (MCPServer) TableName() string { return "mcp_servers" }

// MCPServerUpstream is where an MCP server is and how to authenticate to it.
type MCPServerUpstream struct {
	URL  string
	Auth *MCPServerAuth
}

// MCPServerAuth is how an MCP server authenticates its callers. The credential is a secret: stored, it is named by
// SecretID; Value carries it only on its way in.
type MCPServerAuth struct {
	Type     string
	Header   string
	SecretID *uuid.UUID
	Value    *string
}

// MCPServerResponse is an MCP server as the API and modules see it. Tools, Prompts, Resources and ServerInfo are
// as the server reported them, or nil.
type MCPServerResponse struct {
	UUID        string
	OrgID       string
	Handle      string
	DisplayName string
	Description string
	// ProjectID and ProjectName are the project the server lives in; both empty for an organization-level server.
	ProjectID    string
	ProjectName  string
	Upstream     MCPServerUpstream
	SpecVersions []string
	Tools        json.RawMessage
	Prompts      json.RawMessage
	Resources    json.RawMessage
	ServerInfo   json.RawMessage
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// MCPServerInfo is what an MCP server reported it offers. A list the server did not answer is nil.
type MCPServerInfo struct {
	Tools             []map[string]any
	Prompts           []map[string]any
	Resources         []map[string]any
	ServerInfo        map[string]any
	SupportedVersions []string
	// Listed says which lists the server answered, so an empty list can be told from one that failed.
	Listed MCPServerListed
}

// MCPServerListed says, per list, whether the server answered its list request.
type MCPServerListed struct {
	Tools, Prompts, Resources bool
}
