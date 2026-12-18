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

// OAuth2Key is an OAuth2 client registered on, or recorded for, an identity provider (the API Portal's
// OAuth2 consumer key). The consumer secret is returned once, when the key is created, and never
// stored.
type OAuth2Key struct {
	ID   uuid.UUID `gorm:"column:id;primaryKey"`
	OUID string    `gorm:"column:org_id"`
	// Handle is the key's document metadata.name, unique in the organization.
	Handle             string    `gorm:"column:handle"`
	IdentityProviderID uuid.UUID `gorm:"column:identity_provider_id"`
	DisplayName        string    `gorm:"column:display_name"`
	ConsumerKey        string    `gorm:"column:consumer_key"`
	// Config is everything apart from the registration access token, stored as JSON.
	Config OAuth2KeyConfig `gorm:"column:config;serializer:json"`
	// RegistrationTokenRef is the secrets row holding RegistrationToken.
	RegistrationTokenRef *uuid.UUID `gorm:"column:registration_token_ref"`
	// RegistrationToken is the RFC 7592 registration access token, when the identity provider issued one. Kept in the
	// secrets table, never returned by the API.
	RegistrationToken string `gorm:"-" json:"-"`
	// RegisteredAt is the registration endpoint of the identity provider the key's client was
	// registered at, set on create: the key is refused if the identity provider has moved since.
	RegisteredAt string    `gorm:"-" json:"-"`
	CreatedBy    *string   `gorm:"column:created_by"`
	UpdatedBy    *string   `gorm:"column:updated_by"`
	CreatedAt    time.Time `gorm:"column:created_at"`
	UpdatedAt    time.Time `gorm:"column:updated_at"`

	// IdentityProviderHandle and IdentityProviderName are read from the key's identity provider.
	IdentityProviderHandle string `gorm:"->;column:identity_provider_handle"`
	IdentityProviderName   string `gorm:"->;column:identity_provider_name"`
}

// TableName returns the table name for the OAuth2Key model.
func (OAuth2Key) TableName() string { return "oauth2_keys" }

// OAuth2KeyConfig is an OAuth2 key's registration details apart from the access token.
type OAuth2KeyConfig struct {
	// RegistrationClientURI is the RFC 7592 client configuration endpoint the identity provider returned.
	RegistrationClientURI string `json:"registrationClientUri,omitempty"`
}
