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

package aihub

import (
	"time"

	"github.com/google/uuid"
)

// Portal registration statuses. Only an active portal can be published to. A
// portal registered through the API is active at once; a portal provisioned
// elsewhere (Cloud) starts pending and is moved on by whoever provisions it.
const (
	PortalStatusPending = "pending"
	PortalStatusActive  = "active"
	PortalStatusFailed  = "failed"
)

// Portal is an API portal registered for an organization: where it is and
// how it trusts this control plane: by a shared key, kept in the secret
// store at sharedKeyPath(ID).
type Portal struct {
	ID          uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID       string    `gorm:"column:org_id"`
	Handle      string    `gorm:"column:handle"`
	DisplayName string    `gorm:"column:display_name"`
	Description *string   `gorm:"column:description"`
	// URL is the portal root as this service reaches it; listings are pushed here.
	URL string `gorm:"column:url"`
	// PublicURL is the portal organization's URL as browsers reach it, e.g.
	// https://portal.example.com/api-portal/acme. Nil means the default
	// organization under URL.
	PublicURL *string   `gorm:"column:public_url"`
	Status    string    `gorm:"column:status"`
	CreatedBy *string   `gorm:"column:created_by"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for Portal.
func (Portal) TableName() string { return "mod_ai_hub_portals" }
