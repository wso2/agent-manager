// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// OAuth2Key is an OAuth2 client registered on, or recorded for, a key manager (the API Portal's
// OAuth2 consumer key). The consumer secret is returned once, when the key is created, and never
// stored.
type OAuth2Key struct {
	ID   uuid.UUID `gorm:"column:id;primaryKey"`
	OUID string    `gorm:"column:ou_id"`
	// Handle is the key's name, unique in the organization.
	Handle       string    `gorm:"column:handle"`
	KeyManagerID uuid.UUID `gorm:"column:key_manager_id"`
	DisplayName  string    `gorm:"column:display_name"`
	ConsumerKey  string    `gorm:"column:consumer_key"`
	// Config is everything apart from the registration access token, stored as JSON.
	Config OAuth2KeyConfig `gorm:"column:config;serializer:json"`
	// RegistrationTokenEncrypted is RegistrationToken, AES-GCM encrypted with the platform's encryption key.
	RegistrationTokenEncrypted []byte `gorm:"column:registration_token_encrypted" json:"-"`
	// RegistrationToken is the RFC 7592 registration access token, when the key manager issued one. Stored
	// only encrypted, never returned by the API.
	RegistrationToken string `gorm:"-" json:"-"`
	// RegisteredAt is the registration endpoint of the key manager the key's client was
	// registered at, set on create: the key is refused if the key manager has moved since.
	RegisteredAt string `gorm:"-" json:"-"`
	// TokenEndpointAt is the token endpoint of the key manager when the key was made, set on create:
	// developers send the client's consumer secret there, so the key is refused if it has moved since.
	TokenEndpointAt string    `gorm:"-" json:"-"`
	CreatedBy       *string   `gorm:"column:created_by"`
	UpdatedBy       *string   `gorm:"column:updated_by"`
	CreatedAt       time.Time `gorm:"column:created_at"`
	UpdatedAt       time.Time `gorm:"column:updated_at"`

	// KeyManagerHandle and KeyManagerName are read from the key's key manager.
	KeyManagerHandle string `gorm:"->;column:key_manager_handle"`
	KeyManagerName   string `gorm:"->;column:key_manager_name"`
}

// TableName returns the table name for the OAuth2Key model.
func (OAuth2Key) TableName() string { return "oauth2_keys" }

// OAuth2KeyConfig is an OAuth2 key's registration details apart from the access token.
type OAuth2KeyConfig struct {
	// RegistrationClientURI is the RFC 7592 client configuration endpoint the key manager returned.
	RegistrationClientURI string `json:"registrationClientUri,omitempty"`
}
