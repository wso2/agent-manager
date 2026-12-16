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

// The module's tables (schema/001_init.yaml). Text that is not set is NULL,
// never an empty string (schema rule 3), so optional text is a *string.
const (
	TableConnections     = "mod_shadow_ai_discovery_connections"
	TableScans           = "mod_shadow_ai_discovery_scans"
	TableFindings        = "mod_shadow_ai_discovery_findings"
	TableFindingSignals  = "mod_shadow_ai_discovery_finding_signals"
	TableScanFindings    = "mod_shadow_ai_discovery_scan_findings"
	TableScanConnections = "mod_shadow_ai_discovery_scan_connections"
	TableActiveScans     = "mod_shadow_ai_discovery_active_scans"
)

// Why a pending scan ended with no results, in a scan's end_reason, so a
// query can leave those scans out without reading their results.
const (
	ShadowScanEndExpired    = "expired"
	ShadowScanEndCancelled  = "cancelled"
	ShadowScanEndSuperseded = "superseded"
)

// ShadowConnection is one platform account an org scans: the credential and
// where to reach the platform. The secret itself is in the secret store
// (connections/<id>/secret), never in this row, and never returned by the API.
type ShadowConnection struct {
	ID    uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID string    `gorm:"column:org_id"`
	Name  string    `gorm:"column:name"`
	// NameKey is Name in lower case: names are unique in an org whatever
	// their case.
	NameKey  string                 `gorm:"column:name_key"`
	Provider string                 `gorm:"column:provider"`
	Config   ShadowConnectionConfig `gorm:"column:config;serializer:json"`
	// SecretHints are redacted hints of the stored secrets ("sk-a...wxyz"),
	// so the UI can say which credential is stored without revealing it.
	SecretHints    map[string]string         `gorm:"column:secret_hints;serializer:json"`
	LastTestedAt   *time.Time                `gorm:"column:last_tested_at"`
	LastTestResult *ShadowConnectionTestInfo `gorm:"column:last_test_result;serializer:json"`
	// LastUploadAt is when a Bring your own inventory file was last saved
	// for the connection; nil for other connections and before the first.
	LastUploadAt *time.Time `gorm:"column:last_upload_at"`
	CreatedBy    *string    `gorm:"column:created_by"`
	CreatedAt    time.Time  `gorm:"column:created_at"`
	UpdatedAt    time.Time  `gorm:"column:updated_at"`
}

func (ShadowConnection) TableName() string { return TableConnections }

// ShadowScan is one discovery run over some of an org's connections.
type ShadowScan struct {
	ID     uuid.UUID `gorm:"column:id;primaryKey"`
	OrgID  string    `gorm:"column:org_id"`
	Status string    `gorm:"column:status"`
	// ConnectionIDs are the connections the scan covers, in order. They are
	// rows of the scan_connections table, which the repository reads and
	// writes with the scan.
	ConnectionIDs []string                     `gorm:"-"`
	Options       ShadowScanOptions            `gorm:"column:options;serializer:json"`
	Results       []ShadowScanConnectionResult `gorm:"column:results;serializer:json"`
	FindingsCount int                          `gorm:"column:findings_count"`
	RequestedBy   *string                      `gorm:"column:requested_by"`
	// ClaimedBy and ClaimedUntil are a scan worker's lease on a running scan.
	ClaimedBy    *string    `gorm:"column:claimed_by"`
	ClaimedUntil *time.Time `gorm:"column:claimed_until"`
	Attempts     int        `gorm:"column:attempts"`
	StartedAt    *time.Time `gorm:"column:started_at"`
	FinishedAt   *time.Time `gorm:"column:finished_at"`
	// InventoryUpload is Options.InventoryUpload, as a column a query can
	// filter on (schema rule 1: no filtering inside JSON).
	InventoryUpload bool `gorm:"column:inventory_upload"`
	// EndReason is set when a pending scan ended with no results
	// (ShadowScanEnd*), and nil otherwise.
	EndReason *string `gorm:"column:end_reason"`
	// ScanTokenSHA256 is the SHA-256 of the scan token issued for a pending
	// source code scan, so a publish is accepted only with that scan's own
	// token. It is nil for every other scan, and is never sent to a client.
	ScanTokenSHA256 []byte `gorm:"column:scan_token_sha256" json:"-"`
	// PublishBodySHA256 is the SHA-256 of the request body of the scan
	// command's publish that finished the scan, so a repeat of that same
	// publish gets its saved outcome. It is nil for every other scan,
	// including one whose results file was uploaded from the console.
	PublishBodySHA256 []byte    `gorm:"column:publish_body_sha256" json:"-"`
	CreatedAt         time.Time `gorm:"column:created_at"`
	UpdatedAt         time.Time `gorm:"column:updated_at"`
}

func (ShadowScan) TableName() string { return TableScans }

// ShadowFinding is an agent a platform lists, as one connection found it:
// what the platform reports about it. The same agent found through two
// connections is two rows with the same provider, kind and external ID; the
// API shows them as one agent.
type ShadowFinding struct {
	ID                uuid.UUID               `gorm:"column:id;primaryKey"`
	OrgID             string                  `gorm:"column:org_id"`
	ConnectionID      uuid.UUID               `gorm:"column:connection_id"`
	Provider          string                  `gorm:"column:provider"`
	Kind              string                  `gorm:"column:kind"`
	ExternalID        string                  `gorm:"column:external_id"`
	DisplayName       *string                 `gorm:"column:display_name"`
	Scope             *string                 `gorm:"column:scope"`
	State             *string                 `gorm:"column:state"`
	OwnerHint         ShadowOwnerHint         `gorm:"column:owner_hint;serializer:json"`
	Attributes        map[string]any          `gorm:"column:attributes;serializer:json"`
	Related           []ShadowFindingRelation `gorm:"column:related;serializer:json"`
	ProviderCreatedAt *time.Time              `gorm:"column:provider_created_at"`
	FirstSeenAt       time.Time               `gorm:"column:first_seen_at"`
	LastSeenAt        time.Time               `gorm:"column:last_seen_at"`
	LastScanID        *uuid.UUID              `gorm:"column:last_scan_id"`
	// Present is false once a complete listing of its connection no longer
	// returns the agent: it was deleted at the platform, or is out of the
	// connection's scope now.
	Present bool `gorm:"column:present"`
	// LinkedAgentID is the Agent Manager agent the agent was onboarded as
	// (nil until it is onboarded); OnboardedAt and OnboardedBy say when and
	// by whom. Every connection's finding of the same agent carries the same
	// link. It is a plain ID with no foreign key, since a module never
	// references core tables: the agent delete hook clears it.
	LinkedAgentID *uuid.UUID `gorm:"column:linked_agent_id"`
	OnboardedAt   *time.Time `gorm:"column:onboarded_at"`
	OnboardedBy   *string    `gorm:"column:onboarded_by"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
}

func (ShadowFinding) TableName() string { return TableFindings }

// ShadowFindingSignal is one piece of evidence on a finding: the listing
// that returned the agent, and what was observed (flags and short labels
// only).
type ShadowFindingSignal struct {
	ID         uuid.UUID      `gorm:"column:id;primaryKey"`
	OrgID      string         `gorm:"column:org_id"`
	FindingID  uuid.UUID      `gorm:"column:finding_id"`
	Code       string         `gorm:"column:code"`
	Source     string         `gorm:"column:source"`
	Observed   map[string]any `gorm:"column:observed;serializer:json"`
	ScanID     *uuid.UUID     `gorm:"column:scan_id"`
	DetectedAt time.Time      `gorm:"column:detected_at"`
}

func (ShadowFindingSignal) TableName() string { return TableFindingSignals }

// ShadowScanFinding records that a scan found a finding.
type ShadowScanFinding struct {
	OrgID     string    `gorm:"column:org_id"`
	ScanID    uuid.UUID `gorm:"column:scan_id;primaryKey"`
	FindingID uuid.UUID `gorm:"column:finding_id;primaryKey"`
}

func (ShadowScanFinding) TableName() string { return TableScanFindings }

// ShadowScanConnection records that a scan covers a connection, at Position
// in the scan's order.
type ShadowScanConnection struct {
	OrgID        string    `gorm:"column:org_id"`
	ScanID       uuid.UUID `gorm:"column:scan_id;primaryKey"`
	ConnectionID uuid.UUID `gorm:"column:connection_id;primaryKey"`
	Position     int       `gorm:"column:position"`
}

func (ShadowScanConnection) TableName() string { return TableScanConnections }

// ShadowActiveScan is the org's queued or running cloud scan. The org is the
// primary key, so a second one cannot start while one is active.
type ShadowActiveScan struct {
	OrgID  string    `gorm:"column:org_id;primaryKey"`
	ScanID uuid.UUID `gorm:"column:scan_id"`
}

func (ShadowActiveScan) TableName() string { return TableActiveScans }
