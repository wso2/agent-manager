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

// Key managers: the OAuth2 authorization servers an organization registers, where the platform
// registers OAuth2 clients. The provisioning credential is stored AES-GCM encrypted.
var migration061 = migration{
	ID: 61,
	Migrate: func(db *gorm.DB) error {
		return db.Exec(`CREATE TABLE IF NOT EXISTS key_managers (
 id UUID PRIMARY KEY,
 ou_id TEXT NOT NULL,
 handle VARCHAR(255) NOT NULL,
 display_name VARCHAR(255) NOT NULL,
 description VARCHAR(1024),
 type VARCHAR(40) NOT NULL,
 config JSONB NOT NULL,
 credential_encrypted BYTEA,
 created_by VARCHAR(255),
 updated_by VARCHAR(255),
 created_at TIMESTAMPTZ NOT NULL,
 updated_at TIMESTAMPTZ NOT NULL,
 CONSTRAINT uq_key_managers_ou_id_handle UNIQUE (ou_id, handle),
 CONSTRAINT uq_key_managers_ou_id_id UNIQUE (ou_id, id));
 `).Error
	},
}
