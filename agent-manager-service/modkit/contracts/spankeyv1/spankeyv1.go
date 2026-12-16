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

// Package spankeyv1 holds the observability module's key capabilities, signed
// by the observability data plane: observability.span-keys/v1, a span key for
// one agent, which the collector accepts with the agent's spans, and
// observability.gateway-keys/v1, a gateway key for one gateway, which it
// accepts with the gateway's spans. The observability module provides both
// while it is on; with the module off there is neither, and a caller carries
// on without a key.
package spankeyv1

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the span key capability.
var ID = modkit.Cap[Issuer]("observability.span-keys/v1")

// GatewayKeys is the gateway key capability.
var GatewayKeys = modkit.Cap[GatewayIssuer]("observability.gateway-keys/v1")

// PlaneChange names an organization that moved to another observability plane.
type PlaneChange struct {
	OrgID string `json:"orgId"`
}

// PlaneChanged is published by the observability module, with a PlaneChange, when an organization moves to another
// plane: a connected plane first opens its channel, the organization joins or leaves one, or it is removed from one or
// the plane is disconnected. Its gateways then need the new plane's address and a key that plane signed; the plane it
// left was asked to cancel the organization's gateway keys.
var PlaneChanged = modkit.ContractTopic[PlaneChange]("observability.plane_changed")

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
	// ErrNoPlane means no observability plane serves the organization: there is no shared plane and it is on no
	// connected plane.
	ErrNoPlane = errors.New("no observability plane serves the organization")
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

// GatewayKeyRequest asks for a gateway key: the pass one gateway sends its
// spans with. The caller takes both IDs from the gateway's own row.
type GatewayKeyRequest struct {
	OrgID     string
	GatewayID string
}

// GatewayKey is a signed gateway key. ID names it for a cancel; Token is
// shown once and stored nowhere. It doesn't run out by itself.
type GatewayKey struct {
	ID       string
	Token    string
	IssuedAt time.Time
}

// GatewayKeyCancel cancels the gateway's key KeyID, or all of the gateway's
// keys when KeyID is empty.
type GatewayKeyCancel struct {
	OrgID     string
	GatewayID string
	KeyID     string
}

// GatewayIssuer makes and cancels gateway keys, and says where gateways send
// their spans.
type GatewayIssuer interface {
	// GatewayKey writes a key request for the gateway and waits for the data
	// plane's key, until ctx ends or the module's own wait runs out.
	GatewayKey(ctx context.Context, req GatewayKeyRequest) (GatewayKey, error)
	// CancelGatewayKeys queues the cancel in tx, or on its own when tx is nil.
	// The data plane stops serving the keys' public halves once it takes the
	// cancel, which it does as soon as it runs.
	CancelGatewayKeys(ctx context.Context, tx *gorm.DB, c GatewayKeyCancel) error
	// GatewayEndpoint is the collector's OTLP/gRPC address the organization's
	// gateways send their spans to, http(s)://<host>:<port>: that of the plane
	// that serves the organization, or "" when that plane names none and
	// gateways keep their own settings. It is ErrNoPlane when no plane serves
	// the organization.
	GatewayEndpoint(ctx context.Context, orgID string) (string, error)
}
