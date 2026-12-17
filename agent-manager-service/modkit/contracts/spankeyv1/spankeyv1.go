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

// Package spankeyv1 is the observability.span-keys/v1 capability: a span key
// for one agent, signed by the observability data plane, which the collector
// accepts with the agent's spans. The observability module provides it while
// it is on; with the module off there is none, and a caller carries on
// without a key.
package spankeyv1

import (
	"context"
	"errors"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the capability.
var ID = modkit.Cap[Issuer]("observability.span-keys/v1")

// AuditAction is the module's audit action for a span key. A caller that
// hands a key to a user records it, with the details agentName and expiresIn,
// before it returns the key.
const AuditAction = "observability:span_key:create"

var (
	// ErrNoAnswer means the data plane didn't return the key in time.
	ErrNoAnswer = errors.New("the observability data plane didn't answer")
	// ErrBusy means the organization has too many keys waiting; try again.
	ErrBusy = errors.New("too many span keys are waiting for this organization")
	// ErrNotFound means the organization, or the agent in its project, is not found.
	ErrNotFound = errors.New("agent not found")
	// ErrInvalid means the request can't be signed, such as a lifetime out of range.
	ErrInvalid = errors.New("invalid span key request")
)

// AgentKeyRequest asks for a span key for one agent. OrgID is the caller's
// organization, from its token; the module looks up its handle.
type AgentKeyRequest struct {
	OrgID   string
	Project string
	Agent   string
	// Lifetime is how long the key lasts; zero means the default, 90 days.
	Lifetime time.Duration
}

// Key is a signed span key. Token is shown once and stored nowhere.
type Key struct {
	Token     string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// Issuer makes span keys.
type Issuer interface {
	// AgentKey writes a key request and waits for the data plane's key, until
	// ctx ends or the module's own wait runs out.
	AgentKey(ctx context.Context, req AgentKeyRequest) (Key, error)
}
