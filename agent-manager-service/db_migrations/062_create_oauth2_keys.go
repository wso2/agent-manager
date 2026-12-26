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

package dbmigrations

import "gorm.io/gorm"

// OAuth2 keys: OAuth2 clients registered on, or recorded for, an organization's key managers. The
// consumer secret is never stored; the RFC 7592 registration access token is stored AES-GCM encrypted.
// A key manager that keys belong to cannot be deleted.
var migration062 = migration{
	ID: 62,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`CREATE TABLE IF NOT EXISTS oauth2_keys (
 id UUID PRIMARY KEY,
 ou_id TEXT NOT NULL,
 handle VARCHAR(255) NOT NULL,
 key_manager_id UUID NOT NULL,
 display_name VARCHAR(255) NOT NULL,
 consumer_key VARCHAR(255) NOT NULL,
 config JSONB NOT NULL,
 registration_token_encrypted BYTEA,
 created_by VARCHAR(255),
 updated_by VARCHAR(255),
 created_at TIMESTAMPTZ NOT NULL,
 updated_at TIMESTAMPTZ NOT NULL,
 CONSTRAINT uq_oauth2_keys_ou_id_handle UNIQUE (ou_id, handle),
 CONSTRAINT uq_oauth2_keys_ou_id_key_manager_id_consumer_key UNIQUE (ou_id, key_manager_id, consumer_key),
 CONSTRAINT fk_oauth2_keys_ou_id_key_manager_id FOREIGN KEY (ou_id, key_manager_id) REFERENCES key_managers (ou_id, id));
 CREATE INDEX IF NOT EXISTS idx_oauth2_keys_key_manager_id ON oauth2_keys (key_manager_id);
 `).Error
	},
}
