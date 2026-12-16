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
	Regions     []string `json:"regions,omitempty"`
	RoleARN     string   `json:"roleArn,omitempty"`
	ExternalID  string   `json:"externalId,omitempty"`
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
