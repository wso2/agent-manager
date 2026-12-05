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

// Package obsproto is what the observability module's control part (inside
// amp) and its data plane (amp-observability, outside it) agree on. It
// imports only the standard library, so the data plane never links amp.
package obsproto

import (
	"strings"
	"time"
)

// Protocol is the version observability-query speaks in its heartbeats.
const Protocol = "amp-observability/v1"

// Module is the module's name, as tokens name it.
const Module = "observability"

// CredentialRefused is the core's heartbeat error for a credential it
// doesn't hold: unknown, revoked, or for a workload no longer declared.
const CredentialRefused = "invalid_credential"

// Scopes of the tokens the core issues for the module.
const (
	// ScopeTracesRead is a read token's: it reads one agent's traces from
	// observability-query. No internal route accepts it.
	ScopeTracesRead = "traces.read"
	// ScopeTracesDelete is observability-query's: it leases span deletes.
	ScopeTracesDelete = "traces.delete"
	// ScopeHealthReport is observability-query's: it reports the store's health.
	ScopeHealthReport = "health.report"
)

// The core's workload tokens, which read tokens are: observability-query
// checks each against the keys file.
const (
	// TokenIssuer is every workload token's iss.
	TokenIssuer = "agent-manager-service/workload"
	// TokenType is every workload token's typ header.
	TokenType = "amp-workload+jwt"
	// TokenAudience is the module's audience; a token for the module includes it.
	TokenAudience = "amp-module:" + Module
)

// The AI Gateway controller's workload token, which the collector's gateway
// intake accepts when it also carries ScopeSpansWrite.
const (
	// GatewayModule is the AI Gateway module's name, as tokens name it.
	GatewayModule = "ai-gateway"
	// GatewayTokenAudience is the AI Gateway module's audience.
	GatewayTokenAudience = "amp-module:" + GatewayModule
	// GatewayWorkload is the gateway controller's workload name.
	GatewayWorkload = "gateway-controller"
	// ScopeSpansWrite lets the gateway controller's token write gateway spans.
	ScopeSpansWrite = "spans.write"
)

// UserSubject is a read token's subject: the signed-in principal it was
// minted for, as user:<principal>.
func UserSubject(principal string) string { return "user:" + principal }

// IsUserSubject reports whether subject is a read token's, not a workload's.
func IsUserSubject(subject string) bool {
	p, ok := strings.CutPrefix(subject, "user:")
	return ok && p != ""
}

// Claims a read token carries besides the organization (the token's org_id):
// the IDs it reads and the names they resolved to.
const (
	ClaimProjectID     = "project_id"
	ClaimAgentID       = "agent_id"
	ClaimEnvironmentID = "environment_id"
	ClaimOrg           = "org"
	ClaimProject       = "project"
	ClaimAgent         = "agent"
	ClaimEnvironment   = "environment"
)

// The module's internal routes for observability-query, under the module's
// internal root. The heartbeat response gives each as an absolute URL by its
// endpoint name.
const (
	EndpointLease  = "deletes-lease"
	PathLease      = "/deletes/lease"
	EndpointDone   = "deletes-done"
	PathDone       = "/deletes/done"
	EndpointReport = "report"
	PathReport     = "/report"
)

// MaxLease is the most delete tasks one lease returns.
const MaxLease = 10

// LeaseRequest asks for up to Max of the delete tasks no live lease holds.
type LeaseRequest struct {
	Max int `json:"max"`
}

// DeleteTask is a leased task: delete one agent's spans in one
// organization, then report it done under LeaseID before LeaseExpires.
type DeleteTask struct {
	ID           string    `json:"id"`
	OrgID        string    `json:"orgId"`
	AgentID      string    `json:"agentId"`
	LeaseID      string    `json:"leaseId"`
	Attempt      int       `json:"attempt"`
	LeaseExpires time.Time `json:"leaseExpires"`
}

// LeaseResponse is the tasks leased, possibly none.
type LeaseResponse struct {
	Tasks []DeleteTask `json:"tasks"`
}

// DoneRequest marks a task done under the lease it was given with.
type DoneRequest struct {
	ID      string `json:"id"`
	LeaseID string `json:"leaseId"`
}

// Report is observability-query's view of the trace store: aggregates only.
type Report struct {
	// Store names the store, as its backend names itself.
	Store string `json:"store"`
	// StoreReachable is whether the store answered the last check; absent
	// when the store has none.
	StoreReachable *bool `json:"storeReachable,omitempty"`
	// NewestSpan is the start of the newest span of the last day, if the
	// store reports it and has one.
	NewestSpan *time.Time `json:"newestSpan,omitempty"`
	// KeysFileAgeSeconds is how old the keys file the key refresher writes is.
	KeysFileAgeSeconds int64 `json:"keysFileAgeSeconds"`
	// Error is a code when the store didn't answer: ErrorUnreachable or
	// ErrorTimeout. Never the store's own text.
	Error string `json:"error,omitempty"`
}

// Report error codes.
const (
	ErrorUnreachable = "unreachable"
	ErrorTimeout     = "timeout"
)
