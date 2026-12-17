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

// Package subplanv1 holds the subscription plan capabilities between the core, which owns plans, the module that
// keeps the subscriptions to them (ai-hub) and the gateway, which call each other through them and import neither
// the other:
//   - "subscription.plans/v1" (ID), provided by the subscriptions module: an organization's plans (read from the
//     core) and the subscriptions to them. The provider publishes SubscriptionChanged, with a SubscriptionChange,
//     when a subscription changes; the gateway module pushes each change, after its plan, to the organization's
//     gateways, and gateways pull the subscriptions and the plans they are on when they connect. A plan change
//     alone isn't pushed.
//   - "subscription.plan-offers/v1" (Offers), provided by the gateway: how many MCP proxies offer a plan, which the
//     core reports as the plan's usage.
//   - "subscription.plan-subscriptions/v1" (Subscriptions), provided by the subscriptions module: how many
//     subscriptions are on a plan, which the core reports as the plan's usage and which keep a plan's name,
//     conditions and expiry from changing.
//   - "subscription.plan-publications/v1" (Publications), provided by the subscriptions module: how many developer
//     portal listings, drafts and published, offer a plan. A plan that any of these counts finds in use isn't
//     deleted (deprecate it instead).
//
// Each side looks the other up when it needs it, and carries on without it when that module is off.
package subplanv1

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the capability of the module that owns subscription plans.
var ID = modkit.Cap[Source]("subscription.plans/v1")

// Offers is the gateway's capability that counts what offers a plan.
var Offers = modkit.Cap[OfferCounter]("subscription.plan-offers/v1")

// OffersInTx is the gateway's capability that counts what offers a plan inside the caller's transaction, so a count
// made while the plan is locked (deleting it) sees every offer committed before the lock.
var OffersInTx = modkit.Cap[OfferCounterInTx]("subscription.plan-offers-tx/v1")

// Subscriptions is the subscriptions module's capability that counts the subscriptions on a plan.
var Subscriptions = modkit.Cap[SubscriptionCounter]("subscription.plan-subscriptions/v1")

// Publications is the subscriptions module's capability that counts the developer portal listings, drafts and
// published, that offer a plan.
var Publications = modkit.Cap[PublicationCounter]("subscription.plan-publications/v1")

// SubscriptionChanged is the event the subscriptions module (ai-hub) declares and publishes, with a SubscriptionChange,
// whenever a subscription is created, changed or deleted.
var SubscriptionChanged = modkit.ContractTopic[SubscriptionChange]("ai-hub.subscription_changed")

// Action is what happened to a subscription.
type Action string

const (
	Created Action = "created"
	Updated Action = "updated"
	Deleted Action = "deleted"
)

// Condition is one condition of a plan: a built-in limit type (request-count, tool-call-count,
// token-count) with its windows, or a custom condition a policy reads.
type Condition struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params"`
}

// Plan is a subscription plan as gateways see it. The conditions are the plan; the single throttle limit
// (from the first request-count window of length one) and StopOnQuotaReach are for gateways that read
// only that limit.
type Plan struct {
	ID     string
	Handle string
	Name   string
	Status string // ACTIVE or INACTIVE
	// Deprecated marks a plan that can't be offered or subscribed to any more. Gateways still get it, for the
	// subscriptions already on it.
	Deprecated         bool
	ExpiryTime         *time.Time
	Conditions         []Condition
	StopOnQuotaReach   bool
	ThrottleLimitCount *int
	ThrottleLimitUnit  string // MINUTE, HOUR, DAY or MONTH; empty without a throttle limit
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Source lists an organization's subscription plans, and the subscriptions to them.
type Source interface {
	// ListPlans lists every plan of the organization, deprecated ones included.
	ListPlans(ctx context.Context, orgID string) ([]Plan, error)
	// GetPlan reads one plan by its ID. found is false when the organization has no such plan.
	GetPlan(ctx context.Context, orgID, planID string) (plan Plan, found bool, err error)

	// ListSubscriptions lists the subscriptions to one artifact (an MCP proxy: kind ArtifactKindMCP and its
	// handle), with their tokens, for gateways to pull.
	ListSubscriptions(ctx context.Context, orgID, artifactKind, artifactHandle string) ([]Subscription, error)
	// SubscribedPlanIDs lists the IDs of the plans that a subscription to one of these artifacts (all of
	// artifactKind) is on, subscriptions of every status included, without reading any subscription key.
	SubscribedPlanIDs(ctx context.Context, orgID, artifactKind string, artifactHandles []string) ([]string, error)
	// GetSubscription reads one subscription by its ID. found is false when it is gone.
	GetSubscription(ctx context.Context, orgID, subscriptionID string) (sub Subscription, found bool, err error)
}

// ArtifactKindMCP is the kind of an MCP proxy in a subscription, as developer portals and gateways name it.
const ArtifactKindMCP = "Mcp"

// Subscription statuses.
const (
	SubscriptionActive   = "ACTIVE"
	SubscriptionInactive = "INACTIVE"
)

// Subscription is a subscriber's subscription to an artifact on a plan. Token is the subscription key the
// subscriber sends (the Subscription-Key header); gateways keep only its hash.
type Subscription struct {
	ID             string
	ArtifactKind   string // ArtifactKindMCP
	ArtifactHandle string // the MCP proxy's handle
	PlanID         string // the plan's ID, as gateways know it
	PlanHandle     string
	SubscriberID   string
	Token          string
	Status         string // SubscriptionActive or SubscriptionInactive
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// SubscriptionChange is what the provider's subscription event carries. A deleted subscription is named
// by its ID and artifact only; read the others back with GetSubscription.
type SubscriptionChange struct {
	OrgID          string `json:"orgId"`
	SubscriptionID string `json:"subscriptionId"`
	ArtifactKind   string `json:"artifactKind"`
	ArtifactHandle string `json:"artifactHandle"`
	Action         Action `json:"action"`
}

// OfferCounter counts what in an organization offers the plan with this handle.
type OfferCounter func(ctx context.Context, orgID, handle string) (int, error)

// OfferCounterInTx counts, in tx (nil reads on its own), what in an organization offers the plan with this handle.
type OfferCounterInTx func(ctx context.Context, tx *gorm.DB, orgID, handle string) (int, error)

// SubscriptionCounter counts the subscriptions, of every status, on the plan with this id. tx is the caller's
// transaction to read in, so a count made while the plan is locked sees what the lock holds still; nil reads on
// its own.
type SubscriptionCounter func(ctx context.Context, tx *gorm.DB, orgID, planID string) (int, error)

// PublicationCounter counts the developer portal listings, drafts and published, that offer the plan with this id.
// tx is the caller's transaction to read in, as for SubscriptionCounter; nil reads on its own.
type PublicationCounter func(ctx context.Context, tx *gorm.DB, orgID, planID string) (int, error)
