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

	"github.com/wso2/agent-manager/acp/pkg/subscriptionplan"
)

// SubscriptionPlan is a stored subscription plan: a set of conditions (request, tool-call, token and custom) that
// MCP proxies offer and subscriptions are on. Plans belong to the organization; the core keeps them, and a
// developer portal's plans are copied in by the AI Hub module.
type SubscriptionPlan struct {
	UUID        string
	OrgID       string
	Handle      string
	Name        string
	Description string
	Status      string
	ExpiryTime  *time.Time
	Conditions  []subscriptionplan.Condition
	CreatedBy   string
	UpdatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// SourceChangedAt is when the plan last changed at the developer portal it was copied from, by the portal's
	// clock; nil for a plan made here.
	SourceChangedAt *time.Time
	// Origin is where the plan was made: subscriptionplan.OriginControlPlane, or the developer portal that
	// copied it in.
	Origin string
	// DeprecatedAt is when the plan was deprecated; nil while it is current.
	DeprecatedAt *time.Time
}

// Deprecated reports whether the plan is deprecated: kept for the subscriptions on it, but closed to changes,
// offers and new subscriptions.
func (p *SubscriptionPlan) Deprecated() bool { return p.DeprecatedAt != nil }

// SubscriptionPlanUpdate is a change to a plan. A nil field keeps the stored value.
type SubscriptionPlanUpdate struct {
	Name            *string
	Description     *string
	Conditions      *[]subscriptionplan.Condition
	RequestLimit    *subscriptionplan.Condition // from the old "limits" field: replaces the request-count condition
	ClearLimit      bool                        // "limits": [] removes the request-count condition
	ExpiryTime      *time.Time
	ClearExpiryTime bool // "expiryTime": null
	Status          *string
	// FromSource marks a change that came from where the plan was made (a developer portal, by the AI Hub's
	// webhook): the rule that a plan in use keeps its name, conditions and expiry does not apply to the source's
	// own changes.
	FromSource bool
	// SourceChangedAt is when the change was made at the source (FromSource): a change older than the
	// plan's last one there is out of date and is not applied (subscriptionplan.ErrStaleEvent).
	SourceChangedAt *time.Time
}

// SubscriptionPlanUsage is what offers or uses a plan. A plan in use (one with subscriptions, or one a developer
// portal listing offers, as a draft or published) keeps its name, conditions and expiry. Offering a plan on an MCP
// proxy alone doesn't lock it.
type SubscriptionPlanUsage struct {
	MCPProxies    int
	Subscriptions int
	Listings      int
}

// InUse reports whether the plan has subscriptions or a developer portal listing offers it.
func (u SubscriptionPlanUsage) InUse() bool { return u.Subscriptions > 0 || u.Listings > 0 }

// SubscriptionPlanListOptions pages and filters a plan list (GET /subscription-plans).
type SubscriptionPlanListOptions struct {
	Limit  int
	Offset int
	Search string // case-insensitive match on the name or handle
	Status string // "" for any
}
