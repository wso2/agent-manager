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

import "time"

// Protocol is the version observability-query speaks in its heartbeats.
const Protocol = "amp-observability/v1"

// Module is the module's name, as tokens name it.
const Module = "observability"

// CredentialRefused is the core's heartbeat error for a credential it
// doesn't hold: unknown, revoked, or for a workload no longer declared.
const CredentialRefused = "invalid_credential"

// ModuleInactive is the core's heartbeat and internal-route error while the
// module is off.
const ModuleInactive = "module_inactive"

// UserTracesScope is the scope a user token needs to read traces.
const UserTracesScope = "amp:" + Module + ":trace:read"

// Scopes of the tokens the core issues for the module.
const (
	// ScopeTracesDelete is observability-query's: it leases span deletes.
	ScopeTracesDelete = "traces.delete"
	// ScopeHealthReport is observability-query's: it reports the store's health.
	ScopeHealthReport = "health.report"
	// ScopeKeysSign is observability-query's: it leases key requests and
	// returns the keys it signs.
	ScopeKeysSign = "keys.sign"
)

// AgentKeyIssuer is the issuer of the span keys observability-query signs
// for agents, which the collector's port 4318 accepts.
const AgentKeyIssuer = "amp-obs-plane"

// PathKeys is where observability-query serves its public keys, with no
// sign-in: the collector's keys URL.
const PathKeys = "/keys"

// MaxKeyLifetime caps a span key's lifetime, as the core caps an agent key's.
const MaxKeyLifetime = 10 * 365 * 24 * time.Hour

// The gateway keys observability-query signs, which the collector's port 4319
// accepts: each names its gateway and organization.
const (
	// GatewayKeyIssuer is a gateway key's issuer.
	GatewayKeyIssuer = "agent-manager-ai-gateway"
	// GatewayKeyAudience is a gateway key's audience.
	GatewayKeyAudience = "amp-gateway-spans"
)

// The module's internal routes for observability-query, under the module's
// internal root. The heartbeat response gives each as an absolute URL by its
// endpoint name.
const (
	EndpointLease     = "deletes-lease"
	PathLease         = "/deletes/lease"
	EndpointDone      = "deletes-done"
	PathDone          = "/deletes/done"
	EndpointReport    = "report"
	PathReport        = "/report"
	EndpointKeysLease = "key-requests-lease"
	PathKeysLease     = "/key-requests/lease"
	EndpointKeysDone  = "key-requests-done"
	PathKeysDone      = "/key-requests/done"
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
	// KeysFileAgeSeconds is how long ago the public keys that check user
	// tokens, amp-api's or the identity provider's, were last fetched good;
	// before the first good fetch, how long ago observability-query started.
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
