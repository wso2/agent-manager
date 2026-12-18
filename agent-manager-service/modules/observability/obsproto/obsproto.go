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

// Protocol is the version observability-query speaks on the channel.
const Protocol = "amp-observability/v1"

// Module is the module's name, as tokens name it.
const Module = "observability"

// CredentialRefused is amp-api's error for a credential that opens no
// channel: unknown, revoked, or for a workload no longer declared.
const CredentialRefused = "invalid_credential"

// ProtocolRefused is amp-api's error for a protocol it doesn't speak.
const ProtocolRefused = "unsupported_protocol"

// UserTracesScope is the scope a user token needs to read traces.
const UserTracesScope = "amp:" + Module + ":trace:read"

// UserScoresScope is the scope a user token needs, besides UserTracesScope, to read scores.
const UserScoresScope = "amp:" + Module + ":score:read"

// UserMonitorReadScope is the scope a user token needs to read a monitor's runs: the permission amp-api checks to
// read monitors.
const UserMonitorReadScope = "amp:" + Module + ":monitor:read"

// ScopeChannel is observability-query's one scope: it opens the channel.
const ScopeChannel = "channel"

// AgentKeyIssuer is the issuer of the span keys observability-query signs
// for agents, which the collector's port 4318 accepts.
const AgentKeyIssuer = "amp-obs-plane"

// AgentKeyAudience is a span key's audience, which the collector's port 4318
// checks.
const AgentKeyAudience = "amp-agent-spans"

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
	// RunnerAskedAgeSeconds is how long ago an evaluation runner last asked this observability-query for work or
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
