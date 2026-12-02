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

import "strings"

// Protocol is the version observability-query speaks in its heartbeats.
const Protocol = "amp-observability/v1"

// Module is the module's name, as tokens name it.
const Module = "observability"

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

// UserSubject is a read token's subject: the signed-in principal it was
// minted for, as user:<principal>.
func UserSubject(principal string) string { return "user:" + principal }

// IsUserSubject reports whether subject is a read token's, not a workload's.
func IsUserSubject(subject string) bool {
	p, ok := strings.CutPrefix(subject, "user:")
	return ok && p != ""
}

// UserPrincipal is the principal a read token's subject names, or "".
func UserPrincipal(subject string) string {
	if p, ok := strings.CutPrefix(subject, "user:"); ok {
		return p
	}
	return ""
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
