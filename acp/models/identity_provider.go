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
	"time"

	"github.com/google/uuid"
)

// IdentityProviderTypeProvision is the type of an identity provider whose OAuth2 applications are created
// in the identity server: its driver registers nothing and records the consumer keys given to it. Every
// other type names the identity server product, and the driver the platform registers applications with.
const IdentityProviderTypeProvision = "provision"

// IdentityProvider is an OAuth2 authorization server that issues tokens for an organization's
// applications (the API Portal's key manager).
type IdentityProvider struct {
	ID          uuid.UUID `gorm:"column:id;primaryKey"`
	OUID        string    `gorm:"column:org_id"`
	Handle      string    `gorm:"column:handle"`
	DisplayName string    `gorm:"column:display_name"`
	Description *string   `gorm:"column:description"`
	// Type is the identity server product, the driver that manages its applications (the API Portal's key
	// manager type), or IdentityProviderTypeProvision. Fixed at creation.
	Type string `gorm:"column:type"`
	// Config is the identity provider's configuration apart from the credential, stored as JSON.
	Config IdentityProviderConfig `gorm:"column:config;serializer:json"`
	// CredentialRef is the secrets row holding Credential.
	CredentialRef *uuid.UUID `gorm:"column:credential_ref"`
	// Credential is the provisioning credential (the client secret, password or API key, by
	// AuthMethod). Kept in the secrets table, never returned by the API.
	Credential string    `gorm:"-" json:"-"`
	CreatedBy  *string   `gorm:"column:created_by"`
	UpdatedBy  *string   `gorm:"column:updated_by"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for the IdentityProvider model.
func (IdentityProvider) TableName() string { return "identity_providers" }

// IdentityProviderConfig is an identity provider's endpoints, how gateways trust its tokens and, when the
// platform registers applications on it, how the platform authenticates itself to do so, apart from the
// secret. RegistrationEndpoint and AuthMethod are set exactly when it is not provision; which of the
// provisioning fields after them apply depends on the auth method.
type IdentityProviderConfig struct {
	TokenEndpoint         string `json:"tokenEndpoint"`
	AuthorizationEndpoint string `json:"authorizationEndpoint,omitempty"`
	RegistrationEndpoint  string `json:"registrationEndpoint,omitempty"`
	// Issuer, JWKSURI and JWKSSkipTLSVerify are how a gateway trusts its tokens.
	Issuer            string `json:"issuer,omitempty"`
	JWKSURI           string `json:"jwksUri,omitempty"`
	JWKSSkipTLSVerify bool   `json:"jwksSkipTlsVerify,omitempty"`
	// SupportedGrantTypes limits the grants its keys may choose; empty allows every grant its type offers.
	SupportedGrantTypes []string `json:"supportedGrantTypes,omitempty"`
	AuthMethod          string   `json:"authMethod,omitempty"`
	ClientID            string   `json:"clientId,omitempty"`
	Scopes              []string `json:"scopes,omitempty"`
	Resource            string   `json:"resource,omitempty"`
	Username            string   `json:"username,omitempty"`
	HeaderName          string   `json:"headerName,omitempty"`
	Scheme              string   `json:"scheme,omitempty"`
	// AgentID is set when agents take their identity from this identity provider. Absent on a row written
	// before it existed, which reads as not used for agent identity.
	AgentID *IdentityProviderAgentID `json:"agentId,omitempty"`
}

// IdentityProviderAgentID says an identity provider issues the tokens agents are identified by, and which
// claims name an agent in them. Enabled needs an issuer and at least one claim.
type IdentityProviderAgentID struct {
	Enabled bool `json:"enabled"`
	// Claims are the claim names an agent identity carries, each with a value, sorted.
	Claims []string `json:"claims,omitempty"`
}

// AgentIDClaims returns the claim names agents of this identity provider are identified by, and whether
// it is used for agent identity at all.
func (c IdentityProviderConfig) AgentIDClaims() ([]string, bool) {
	if c.AgentID == nil || !c.AgentID.Enabled {
		return nil, false
	}
	return c.AgentID.Claims, true
}

// RegistersClients reports whether the platform registers OAuth2 clients on the identity provider, as on
// every type but provision, whose clients are created in the identity server and only recorded here.
func (idp *IdentityProvider) RegistersClients() bool {
	return idp.Type != IdentityProviderTypeProvision
}
