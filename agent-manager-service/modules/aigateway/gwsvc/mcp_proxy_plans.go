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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const planStatusActive = "ACTIVE"

// offeredPlans checks the subscription plans an MCP proxy is asked to offer and returns the handles to store:
// trimmed, without repeats, in the order given. A nil request is returned as nil, which on update keeps the
// stored list; an empty list offers none.
//   - Each added plan must exist in the organization, be active, not have expired and not be deprecated.
//   - A plan the proxy already offers is kept, even one since deactivated, expired or deprecated, whatever else the list
//     changes: it can be removed, but not added back.
//
// Plans are the core's (rt.Core()), so a proxy can offer them whether or not the AI Hub is on.
func (s *MCPProxyService) offeredPlans(ctx context.Context, orgUUID string, requested *[]string, current []string) ([]string, error) {
	if requested == nil {
		return nil, nil
	}
	handles := make([]string, 0, len(*requested))
	for _, h := range *requested {
		if h = strings.TrimSpace(h); h != "" && !slices.Contains(handles, h) {
			handles = append(handles, h)
		}
	}
	if len(handles) == 0 {
		if len(*requested) > 0 {
			return nil, fmt.Errorf("%w: subscriptionPlans must name a plan; send an empty list to offer none",
				httpx.ErrInvalidInput)
		}
		return handles, nil
	}
	if sameHandles(handles, current) {
		return handles, nil
	}
	added := slices.DeleteFunc(slices.Clone(handles), func(h string) bool { return slices.Contains(current, h) })
	for _, h := range added {
		p, err := s.coreAPI.GetSubscriptionPlan(ctx, orgUUID, h)
		if errors.Is(err, modkit.ErrNotFound) {
			return nil, fmt.Errorf("%w: subscription plan %q was not found or is not active", httpx.ErrInvalidInput, h)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read subscription plan %s: %w", h, err)
		}
		switch {
		case p.DeprecatedAt != nil:
			return nil, fmt.Errorf("%w: subscription plan %q is deprecated and can't be offered", httpx.ErrInvalidInput, h)
		case p.Status != planStatusActive:
			return nil, fmt.Errorf("%w: subscription plan %q was not found or is not active", httpx.ErrInvalidInput, h)
		case p.ExpiryTime != nil && !time.Now().Before(*p.ExpiryTime):
			return nil, fmt.Errorf("%w: subscription plan %q has expired and can't be offered", httpx.ErrInvalidInput, h)
		}
	}
	return handles, nil
}

// lockAddedPlans locks, in tx, each plan in handles that the proxy doesn't offer yet (current), and checks again
// that it still exists and isn't deprecated, so a deletion of the plan either counts this offer or has already
// removed the plan.
func (s *MCPProxyService) lockAddedPlans(ctx context.Context, tx *gorm.DB, orgUUID string, handles, current []string) error {
	if s.coreAPI == nil {
		return nil
	}
	// Locked in handle order, so two saves adding the same plans in another order don't deadlock.
	added := slices.DeleteFunc(slices.Clone(handles), func(h string) bool { return slices.Contains(current, h) })
	slices.Sort(added)
	for _, h := range added {
		p, err := s.coreAPI.LockSubscriptionPlan(ctx, tx, orgUUID, h)
		if errors.Is(err, modkit.ErrNotFound) {
			return fmt.Errorf("%w: subscription plan %q was not found or is not active", httpx.ErrInvalidInput, h)
		}
		if err != nil {
			return fmt.Errorf("failed to lock subscription plan %s: %w", h, err)
		}
		if p.DeprecatedAt != nil {
			return fmt.Errorf("%w: subscription plan %q is deprecated and can't be offered", httpx.ErrInvalidInput, h)
		}
	}
	return nil
}

// unretainablePlan returns a plan in handles that offeredPlans kept only because the proxy offered it when it was
// read (recorded), but that the proxy, read again under its row lock (locked), no longer offers: a concurrent
// update removed it. Such a plan wasn't checked as an addition, so it must not be written back. "" when there is none.
func unretainablePlan(handles, recorded, locked []string) string {
	for _, h := range handles {
		if slices.Contains(recorded, h) && !slices.Contains(locked, h) {
			return h
		}
	}
	return ""
}

// sameHandles reports whether two lists name the same plans, in any order.
func sameHandles(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, h := range a {
		if !slices.Contains(b, h) {
			return false
		}
	}
	return true
}

// offeredPlansDTO is the list a response shows: never nil, so a proxy that offers no plan shows [].
func offeredPlansDTO(handles []string) *[]string {
	out := append([]string{}, handles...)
	return &out
}

// PlanOffers counts the MCP proxies that offer a plan. The AI Gateway provides it as subplanv1.Offers, and the
// module that owns plans reports it as the plan's usage.
type PlanOffers struct{ db *gorm.DB }

// NewPlanOffers returns the counter over the module's MCP proxy table.
func NewPlanOffers(db *gorm.DB) PlanOffers { return PlanOffers{db: db} }

// ProxiesOffering counts the organization's MCP proxies whose configuration lists the plan. The list is in a
// JSON column, read the same way on every database.
func (o PlanOffers) ProxiesOffering(ctx context.Context, orgID, handle string) (int, error) {
	return o.ProxiesOfferingInTx(ctx, nil, orgID, handle)
}

// ProxiesOfferingInTx is ProxiesOffering read in tx, the caller's transaction (nil reads on its own).
func (o PlanOffers) ProxiesOfferingInTx(ctx context.Context, tx *gorm.DB, orgID, handle string) (int, error) {
	db := o.db
	if tx != nil {
		db = tx
	}
	var proxies []gwmodels.MCPProxy
	if err := db.WithContext(ctx).Select("id", "configuration").
		Where("org_id = ?", orgID).Find(&proxies).Error; err != nil {
		return 0, fmt.Errorf("failed to read MCP proxy plans: %w", err)
	}
	n := 0
	for _, p := range proxies {
		if slices.Contains(p.Configuration.SubscriptionPlans, handle) {
			n++
		}
	}
	return n, nil
}
