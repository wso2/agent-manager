// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

// Shadow Agent Discovery platforms (the API calls them providers). The agent
// platforms are scanned through their agent listing APIs.
const (
	ShadowProviderOpenAI    = "openai"
	ShadowProviderAnthropic = "anthropic"
	ShadowProviderBedrock   = "bedrock"
	ShadowProviderGoogle    = "google"
	ShadowProviderFoundry   = "foundry"
	// ShadowProviderCustom is the customer's own agent inventory (Bring your
	// own inventory): files in the Agent Manager format the customer uploads.
	// Its connections hold no credential and no cloud scan reads them.
	ShadowProviderCustom = "custom"
	// Source repository hosts (Method 2). Their connections hold no
	// credential: the source code scan runs on the customer's machine and asks
	// for the Git token there.
	ShadowProviderGitHub = "github"
)

// ShadowProviders lists every supported platform, in display order.
var ShadowProviders = []string{
	ShadowProviderOpenAI, ShadowProviderAnthropic,
	ShadowProviderBedrock, ShadowProviderGoogle, ShadowProviderFoundry, ShadowProviderCustom,
	ShadowProviderGitHub,
}

// Finding kinds: what an agent is at its platform.
const (
	// ShadowKindPlatformAgent is an agent object the platform lists (OpenAI
	// agent, Anthropic Managed Agent, Bedrock classic agent or Agent Registry
	// agent record, Foundry agent, Google Agent Registry agent).
	ShadowKindPlatformAgent = "platform_agent"
	// ShadowKindRuntime is an AgentCore runtime or a Google Agent Runtime
	// engine (reasoning engine).
	ShadowKindRuntime = "runtime"
	// ShadowKindCodeAgent is an agent found in a repository's source code by
	// the source code scan.
	ShadowKindCodeAgent = "code_agent"
)

// Scan statuses. A pending scan is a source code scan waiting for its scan
// command to publish results: the worker never claims it, and it does not
// count as the org's active scan.
const (
	ShadowScanPending   = "pending"
	ShadowScanQueued    = "queued"
	ShadowScanRunning   = "running"
	ShadowScanSucceeded = "succeeded"
	ShadowScanPartial   = "partial"
	ShadowScanFailed    = "failed"
)

// ShadowScanExpiredMessage is the result of a pending scan that an earlier
// version failed because its scan command did not publish results within an
// hour. Pending scans no longer expire; scans failed so keep the message.
const ShadowScanExpiredMessage = "expired: no results within 1 hour"

// ShadowScanCancelledMessage is the result of a pending scan the user
// cancelled before any results were published or uploaded.
const ShadowScanCancelledMessage = "cancelled: no results uploaded"

// ShadowScanSupersededMessage is the result of a pending scan that a newer
// scan of the same connection made out of date by publishing its results:
// its own results would be refused.
const ShadowScanSupersededMessage = "superseded: a newer scan published results"

// ShadowScanPlatformDeletedMessage is the result of a pending scan whose
// connection was deleted before any results were published or uploaded.
const ShadowScanPlatformDeletedMessage = "platform deleted: no results uploaded"

// ShadowScanEndedWithoutResults reports whether message is the result of a
// pending scan that ended with no results: it expired, was cancelled, was
// superseded, or its connection was deleted.
func ShadowScanEndedWithoutResults(message string) bool {
	switch message {
	case ShadowScanExpiredMessage, ShadowScanCancelledMessage, ShadowScanSupersededMessage,
		ShadowScanPlatformDeletedMessage:
		return true
	}
	return false
}

// ShadowConnectionCancelledMessage is the result of a connection of a queued
// or running cloud scan the user cancelled before the connection finished.
const ShadowConnectionCancelledMessage = "cancelled"

// Outcomes of a connection while its cloud scan runs.
const (
	ShadowConnectionQueued  = "queued"
	ShadowConnectionRunning = "running"
)

// Outcomes of one provider call (or one connection) within a scan.
const (
	ShadowCallOK               = "ok"
	ShadowCallSkipped          = "skipped"
	ShadowCallAuthFailed       = "auth_failed"
	ShadowCallPermissionDenied = "permission_denied"
	ShadowCallNotFound         = "not_found"
	ShadowCallRateLimited      = "rate_limited"
	ShadowCallUnsupported      = "unsupported_response"
	ShadowCallFailed           = "failed"
)

// ShadowConnection is one platform account an org scans: the credential and
// where to reach the platform. The secret is AES-GCM encrypted and never
// returned by the API.
type ShadowConnection struct {
	ID       uuid.UUID              `gorm:"column:id;primaryKey;type:uuid;default:gen_random_uuid()"`
	OUID     string                 `gorm:"column:ou_id;not null"`
	Name     string                 `gorm:"column:name;not null"`
	Provider string                 `gorm:"column:provider;not null"`
	Config   ShadowConnectionConfig `gorm:"column:config;type:jsonb;serializer:json;not null"`
	// SecretEncrypted is the AES-GCM encrypted JSON of ShadowConnectionSecret.
	// It is NULL for a source host (GitHub), which stores no
	// secret.
	SecretEncrypted []byte `gorm:"column:secret_encrypted"`
	// SecretHints are redacted hints of the stored secrets ("sk-a...wxyz"),
	// so the UI can say which credential is stored without revealing it.
	SecretHints    map[string]string         `gorm:"column:secret_hints;type:jsonb;serializer:json;not null"`
	LastTestedAt   *time.Time                `gorm:"column:last_tested_at"`
	LastTestResult *ShadowConnectionTestInfo `gorm:"column:last_test_result;type:jsonb;serializer:json"`
	CreatedBy      string                    `gorm:"column:created_by;not null"`
	CreatedAt      time.Time                 `gorm:"column:created_at;not null;default:NOW()"`
	UpdatedAt      time.Time                 `gorm:"column:updated_at;not null;default:NOW()"`
	// LastUploadAt is when a Bring your own inventory file was last saved
	// for the connection; nil for other connections and before the first.
	LastUploadAt *time.Time `gorm:"column:last_upload_at"`
}

func (ShadowConnection) TableName() string { return "shadow_connections" }

// ShadowConnectionConfig is a connection's non-secret settings. Fields apply
// to the providers named in their comment; others leave them empty.
type ShadowConnectionConfig struct {
	// Endpoints holds the base URL of every provider endpoint the connector
	// calls, keyed by endpoint name. Values may contain placeholders such as
	// {region}, {location} or {account}; the user sees the official values
	// prefilled and may change them.
	Endpoints map[string]string `json:"endpoints"`

	// Foundry: the Entra app and the subscriptions to scan.
	TenantID         string   `json:"tenantId,omitempty"`
	ClientID         string   `json:"clientId,omitempty"`
	AllSubscriptions bool     `json:"allSubscriptions,omitempty"`
	SubscriptionIDs  []string `json:"subscriptionIds,omitempty"`
	// Foundry: also list classic (assistants-style) agents.
	IncludeClassicAgents bool `json:"includeClassicAgents,omitempty"`

	// Bedrock: regions, the role to assume and the access key that assumes it.
	// A connection stored with an external ID (no longer collected or sent)
	// still loads: the stored value is ignored, and dropped on the next save.
	Regions     []string `json:"regions,omitempty"`
	RoleARN     string   `json:"roleArn,omitempty"`
	AccessKeyID string   `json:"accessKeyId,omitempty"`

	// Google: projects and locations to scan.
	ProjectIDs []string `json:"projectIds,omitempty"`
	Locations  []string `json:"locations,omitempty"`
	// AllLocations lists each project's Agent Runtime and Agent Registry
	// locations instead of using Locations.
	AllLocations bool `json:"allLocations,omitempty"`
	// IncludeGlobalAndMultiRegion adds the "global" Agent Registry location
	// and the us/eu multi-region Agent Runtime locations.
	IncludeGlobalAndMultiRegion bool `json:"includeGlobalAndMultiRegion,omitempty"`

	// OpenAI project IDs / Anthropic workspace IDs that have a scoped key in
	// the secret (the keys themselves are in the secret).
	ScopedKeyIDs []string `json:"scopedKeyIds,omitempty"`

	// GitHub: the organization or user account whose
	// repositories are scanned.
	Organization string `json:"organization,omitempty"`
	// GitHub: every repository of the organization, or only Repositories.
	AllRepositories bool     `json:"allRepositories,omitempty"`
	Repositories    []string `json:"repositories,omitempty"`
	// GitHub: the repositories are private, so the scan command asks for a
	// token when it runs.
	PrivateRepositories bool `json:"privateRepositories,omitempty"`
	// GitHub: also read CI pipeline definitions.
	ReadCIFiles bool `json:"readCiFiles,omitempty"`

	// DisabledServices are the optional services (Bedrock, Google) the user
	// unticked: the scan does not call them. Listing the disabled ones keeps
	// every service on for connections saved before the option existed.
	DisabledServices []string `json:"disabledServices,omitempty"`
}

// ShadowConnectionSecret is the secret part of a connection. It exists in
// plain text only in memory while a connector runs; it is stored encrypted
// and never returned, logged or audited.
type ShadowConnectionSecret struct {
	// ScopedKeys maps an OpenAI project ID or an Anthropic workspace ID to a
	// read-only key for it: each key lists its project's or workspace's agents.
	// (An Admin API key stored by an earlier version, as "apiKey", is not
	// decoded, so it is dropped when the platform is next saved.)
	ScopedKeys map[string]string `json:"scopedKeys,omitempty"`
	// ClientSecret is the Entra app's client secret (Foundry).
	ClientSecret string `json:"clientSecret,omitempty"`
	// SecretAccessKey and SessionToken complete the AWS access key.
	SecretAccessKey string `json:"secretAccessKey,omitempty"`
	SessionToken    string `json:"sessionToken,omitempty"`
	// ServiceAccountJSON is a Google service account key file.
	ServiceAccountJSON string `json:"serviceAccountJson,omitempty"`
}

// ShadowConnectionTestInfo is the outcome of a connection test: one entry
// per probed capability.
type ShadowConnectionTestInfo struct {
	OK     bool                    `json:"ok"`
	Checks []ShadowConnectionCheck `json:"checks"`
}

// ShadowConnectionCheck is one probed call of a connection test.
type ShadowConnectionCheck struct {
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
	Message string `json:"message,omitempty"`
	// Unlocks names the evidence this call provides, so a failed check says
	// which agents a scan will miss.
	Unlocks []string `json:"unlocks,omitempty"`
}

// ShadowScan is one discovery run over some of an org's connections.
type ShadowScan struct {
	ID            uuid.UUID                    `gorm:"column:id;primaryKey;type:uuid;default:gen_random_uuid()"`
	OUID          string                       `gorm:"column:ou_id;not null"`
	Status        string                       `gorm:"column:status;not null"`
	ConnectionIDs []string                     `gorm:"column:connection_ids;type:jsonb;serializer:json;not null"`
	Options       ShadowScanOptions            `gorm:"column:options;type:jsonb;serializer:json;not null"`
	Results       []ShadowScanConnectionResult `gorm:"column:results;type:jsonb;serializer:json;not null"`
	FindingsCount int                          `gorm:"column:findings_count;not null"`
	RequestedBy   string                       `gorm:"column:requested_by;not null"`
	ClaimedUntil  *time.Time                   `gorm:"column:claimed_until"`
	Attempts      int                          `gorm:"column:attempts;not null"`
	StartedAt     *time.Time                   `gorm:"column:started_at"`
	FinishedAt    *time.Time                   `gorm:"column:finished_at"`
	CreatedAt     time.Time                    `gorm:"column:created_at;not null;default:NOW()"`
	UpdatedAt     time.Time                    `gorm:"column:updated_at;not null;default:NOW()"`
	// ScanTokenSHA256 is the SHA-256 of the scan token issued for a pending
	// source code scan, so a publish is accepted only with that scan's own
	// token. It is nil for every other scan, and is never sent to a client.
	ScanTokenSHA256 []byte `gorm:"column:scan_token_sha256" json:"-"`
	// PublishBodySHA256 is the SHA-256 of the request body of the scan
	// command's publish that finished the scan, so a repeat of that same
	// publish gets its saved outcome. It is nil for every other scan,
	// including one whose results file was uploaded from the console.
	PublishBodySHA256 []byte `gorm:"column:publish_body_sha256" json:"-"`
	// PartsTotal, ResultsID and CoverageSHA256 are set by the first part
	// received of results split into parts: how many parts there are, the
	// run they come from, and the SHA-256 of their coverage (the repository
	// lists and complete), which every later part must repeat. Nil for
	// every other scan.
	PartsTotal     *int    `gorm:"column:parts_total"`
	ResultsID      *string `gorm:"column:results_id"`
	CoverageSHA256 []byte  `gorm:"column:coverage_sha256" json:"-"`
	// Parts are the parts of results split into parts received so far, in
	// the order they arrived. Empty for every other scan.
	Parts []ShadowScanPart `gorm:"column:parts;type:jsonb;serializer:json;not null;default:'[]'" json:"-"`
}

func (ShadowScan) TableName() string { return "shadow_scans" }

// PartsReceived is how many parts of the scan's results were received.
func (s *ShadowScan) PartsReceived() int { return len(s.Parts) }

// Part returns the part of the scan's results received with number n, or nil.
func (s *ShadowScan) Part(n int) *ShadowScanPart {
	for i := range s.Parts {
		if s.Parts[i].Part == n {
			return &s.Parts[i]
		}
	}
	return nil
}

// ShadowScanPart is one received part of a scan's results split into parts,
// kept in the scan's parts list.
type ShadowScanPart struct {
	Part int `json:"part"`
	// BodySHA256 is the SHA-256 of the part's request body, so a repeat of
	// the same part is told apart from a different one.
	BodySHA256    []byte    `json:"bodySha256"`
	FindingsCount int       `json:"findingsCount"`
	ReceivedAt    time.Time `json:"receivedAt"`
}

// Scan task statuses.
const (
	ShadowScanTaskQueued  = "queued"
	ShadowScanTaskRunning = "running"
	ShadowScanTaskDone    = "done"
)

// ShadowScanTask is one connection's part of a queued or running cloud scan.
// Scan workers claim tasks, not scans, so the connections of one scan can run
// on several service replicas and organizations share the workers fairly.
type ShadowScanTask struct {
	ID     uuid.UUID `gorm:"column:id;primaryKey;type:uuid;default:gen_random_uuid()"`
	ScanID uuid.UUID `gorm:"column:scan_id;type:uuid;not null"`
	OUID   string    `gorm:"column:ou_id;not null"`
	// ConnectionID is the connection as the scan's connection_ids lists it.
	ConnectionID string `gorm:"column:connection_id;not null"`
	Status       string `gorm:"column:status;not null"`
	// Attempts counts the claims of the task. A worker passes the value of
	// its claim with every write, a fencing token, so a worker whose lease
	// ran out and was taken over changes nothing.
	Attempts int `gorm:"column:attempts;not null"`
	// Releases counts the claims a worker gave back when it stopped. They are
	// not counted when the task is given up after too many attempts.
	Releases     int        `gorm:"column:releases;not null"`
	ClaimedUntil *time.Time `gorm:"column:claimed_until"`
	CreatedAt    time.Time  `gorm:"column:created_at;not null"`
	StartedAt    *time.Time `gorm:"column:started_at"`
	FinishedAt   *time.Time `gorm:"column:finished_at"`
}

func (ShadowScanTask) TableName() string { return "shadow_scan_tasks" }

// ShadowScanOptions are the choices made in Generate command for a source
// code scan. Cloud scans have none.
type ShadowScanOptions struct {
	// AIReview sends the matches the rules cannot prove to the customer's LLM.
	AIReview bool `json:"aiReview,omitempty"`
	// DirectUpload gave the scan command a scan token to publish its results
	// with. Without it the results file is uploaded from the console.
	DirectUpload bool `json:"directUpload,omitempty"`
	// InventoryUpload marks a scan created by uploading a Bring your own
	// inventory file. It is finished when created, and is never the latest
	// scan of the org.
	InventoryUpload bool `json:"inventoryUpload,omitempty"`
}

// ShadowScanConnectionResult is how one connection fared in a scan.
type ShadowScanConnectionResult struct {
	ConnectionID   string                 `json:"connectionId"`
	ConnectionName string                 `json:"connectionName"`
	Provider       string                 `json:"provider"`
	Outcome        string                 `json:"outcome"`
	Message        string                 `json:"message,omitempty"`
	FindingsCount  int                    `json:"findingsCount"`
	Calls          []ShadowScanCallResult `json:"calls"`
	// StartedAt and FinishedAt are when the scan worker started and ended
	// this connection of a cloud scan.
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// ScannedRepositories and FailedRepositories are the repositories a
	// source code scan command scanned and could not scan. Cloud scans have
	// none.
	ScannedRepositories []string                     `json:"scannedRepositories,omitempty"`
	FailedRepositories  []ShadowScanFailedRepository `json:"failedRepositories,omitempty"`
}

// ShadowScanFailedRepository is a repository a source code scan command
// could not scan, with its scrubbed reason.
type ShadowScanFailedRepository struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// ShadowScanCallResult is the outcome of one provider call (all its pages
// and scopes) in a scan. Messages are sanitised: no bodies, no secrets.
type ShadowScanCallResult struct {
	Call    string `json:"call"`
	Outcome string `json:"outcome"`
	Message string `json:"message,omitempty"`
	Items   int    `json:"items"`
}

// ShadowOwnerHint is the minimised personal data kept to say who created an
// agent, only when the platform's agent listing says so: no more than a
// name, an email and a username or principal.
type ShadowOwnerHint struct {
	Name      string     `json:"name,omitempty"`
	Email     string     `json:"email,omitempty"`
	Username  string     `json:"username,omitempty"`
	Type      string     `json:"type,omitempty"`
	Source    string     `json:"source,omitempty"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
}

// ShadowFindingRelation links a finding to another one that may be the same
// agent.
type ShadowFindingRelation struct {
	FindingID string `json:"findingId"`
	// Relation is "possible_duplicate".
	Relation string `json:"relation"`
	Reason   string `json:"reason,omitempty"`
	// Source is "correlation" for relations found across connections.
	Source string `json:"source,omitempty"`
}

// ShadowFinding is an agent a platform lists, as one connection found it:
// what the platform reports about it. The same agent
// found through two connections is two rows with the same provider, kind
// and external ID; the API shows them as one agent.
type ShadowFinding struct {
	ID                uuid.UUID               `gorm:"column:id;primaryKey;type:uuid;default:gen_random_uuid()"`
	OUID              string                  `gorm:"column:ou_id;not null"`
	ConnectionID      uuid.UUID               `gorm:"column:connection_id;type:uuid;not null"`
	Provider          string                  `gorm:"column:provider;not null"`
	Kind              string                  `gorm:"column:kind;not null"`
	ExternalID        string                  `gorm:"column:external_id;not null"`
	DisplayName       string                  `gorm:"column:display_name;not null"`
	Scope             string                  `gorm:"column:scope;not null"`
	State             string                  `gorm:"column:state;not null"`
	OwnerHint         ShadowOwnerHint         `gorm:"column:owner_hint;type:jsonb;serializer:json;not null"`
	Attributes        map[string]any          `gorm:"column:attributes;type:jsonb;serializer:json;not null"`
	Related           []ShadowFindingRelation `gorm:"column:related;type:jsonb;serializer:json;not null"`
	ProviderCreatedAt *time.Time              `gorm:"column:provider_created_at"`
	FirstSeenAt       time.Time               `gorm:"column:first_seen_at;not null"`
	LastSeenAt        time.Time               `gorm:"column:last_seen_at;not null"`
	LastScanID        *uuid.UUID              `gorm:"column:last_scan_id;type:uuid"`
	// Present is false once a complete listing of its connection no longer
	// returns the agent: it was deleted at the platform, or is out of the
	// connection's scope now. Such a finding keeps its name, scope, sightings,
	// onboarding link and reviewedBy attribute only, and no evidence.
	Present bool `gorm:"column:present;not null"`
	// LinkedProject and LinkedAgent name the externally-hosted agent the
	// agent was onboarded as (empty until it is onboarded); OnboardedAt and
	// OnboardedBy say when and by whom. Every connection's finding of the
	// same agent carries the same link.
	LinkedProject string     `gorm:"column:linked_project;not null"`
	LinkedAgent   string     `gorm:"column:linked_agent;not null"`
	OnboardedAt   *time.Time `gorm:"column:onboarded_at"`
	OnboardedBy   string     `gorm:"column:onboarded_by;not null"`
	// DeletedAt is when an admin deleted the agent while a scan still lists
	// it (nil otherwise). A deleted finding stays on those scans' pages with
	// its name, scope, sightings and reviewedBy attribute only; Present is
	// false. A finding no scan lists is removed instead.
	DeletedAt *time.Time `gorm:"column:deleted_at"`
	CreatedAt time.Time  `gorm:"column:created_at;not null;default:NOW()"`
	UpdatedAt time.Time  `gorm:"column:updated_at;not null;default:NOW()"`
}

func (ShadowFinding) TableName() string { return "shadow_findings" }

// ShadowFindingSignal is one piece of evidence on a finding: the listing
// that returned the agent, the exact condition, and what was observed
// (flags and short labels only).
type ShadowFindingSignal struct {
	ID         uuid.UUID      `gorm:"column:id;primaryKey;type:uuid;default:gen_random_uuid()"`
	OUID       string         `gorm:"column:ou_id;not null"`
	FindingID  uuid.UUID      `gorm:"column:finding_id;type:uuid;not null"`
	Code       string         `gorm:"column:code;not null"`
	Source     string         `gorm:"column:source;not null"`
	Condition  string         `gorm:"column:condition;not null"`
	Observed   map[string]any `gorm:"column:observed;type:jsonb;serializer:json;not null"`
	ScanID     *uuid.UUID     `gorm:"column:scan_id;type:uuid"`
	DetectedAt time.Time      `gorm:"column:detected_at;not null"`
}

func (ShadowFindingSignal) TableName() string { return "shadow_finding_signals" }
