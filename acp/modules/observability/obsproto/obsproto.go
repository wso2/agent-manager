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
// acp) and its data plane (acp-observability, outside it) agree on. It
// imports only the standard library, so the data plane never links acp.
package obsproto

import "time"

// Protocol is the version observability-controller speaks on the channel.
const Protocol = "acp-observability/v1"

// Module is the module's name, as tokens name it.
const Module = "observability"

// CredentialRefused is acp-api's error for a credential that opens no
// channel: unknown, revoked, or for a workload no longer declared.
const CredentialRefused = "invalid_credential"

// ProtocolRefused is acp-api's error for a protocol it doesn't speak.
const ProtocolRefused = "unsupported_protocol"

// UserTracesScope is the scope a user token needs to read traces.
const UserTracesScope = "acp:" + Module + ":trace:read"

// UserScoresScope is the scope a user token needs, besides UserTracesScope, to read scores.
const UserScoresScope = "acp:" + Module + ":score:read"

// UserMonitorReadScope is the scope a user token needs to read a monitor's runs: the permission acp-api checks to
// read monitors.
const UserMonitorReadScope = "acp:" + Module + ":monitor:read"

// ScopeChannel is observability-controller's one scope: it opens the channel.
const ScopeChannel = "channel"

// KeyIssuer is the issuer of every span key observability-controller signs,
// agents' and gateways'; their audiences tell them apart.
const KeyIssuer = "acp-obs-plane"

// AgentKeyAudience is a span key's audience, which the collector's port 4318
// checks.
const AgentKeyAudience = "acp-agent-spans"

// PathKeys is where observability-controller serves its public keys, with no
// sign-in: the collector's keys URL.
const PathKeys = "/keys"

// MaxKeyLifetime caps a span key's lifetime, as the core caps an agent key's.
const MaxKeyLifetime = 10 * 365 * 24 * time.Hour

// GatewayKeyAudience is the audience of the gateway keys observability-controller
// signs, which the collector's port 4319 accepts: each names its gateway and
// organization.
const GatewayKeyAudience = "acp-gateway-spans"

// Report is observability-controller's view of the trace store: aggregates
// only.
type Report struct {
	// Store names the store, as its backend names itself.
	Store string `json:"store"`
	// StoreReachable is whether the store answered the last check; absent
	// when the store has none.
	StoreReachable *bool `json:"storeReachable,omitempty"`
	// NewestSpan is the start of the newest span of the last day, if the
	// store reports it and has one.
	NewestSpan *time.Time `json:"newestSpan,omitempty"`
	// KeysAgeSeconds is how long ago the public keys that check user
	// tokens, acp-api's or the identity provider's, were last fetched good;
	// before the first good fetch, how long ago observability-controller started.
	KeysAgeSeconds int64 `json:"keysAgeSeconds"`
	// Error is a code when the store didn't answer: ErrorUnreachable or
	// ErrorTimeout. Never the store's own text.
	Error string `json:"error,omitempty"`
	// RunnerAskedAgeSeconds is how long ago an evaluation runner last asked this observability-controller for work or
	// renewed a job; absent when none has since it started.
	RunnerAskedAgeSeconds *int64 `json:"runnerAskedAgeSeconds,omitempty"`
	// RunsWaiting is how many monitor runs wait for a runner; absent when it could not be counted.
	RunsWaiting *int64 `json:"runsWaiting,omitempty"`
}

// Report error codes.
const (
	ErrorUnreachable = "unreachable"
	ErrorTimeout     = "timeout"
)
