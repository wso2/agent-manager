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

package aihub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2/agent-manager/acp/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
	"github.com/wso2/agent-manager/acp/pkg/subscriptionplan"
)

// A listing offers subscription plans as Platform API's publications do: the draft selects them by handle
// (subscriptionPlanIds), and a publish first makes sure the portal has each one as it is here (syncPlans), then
// sends the listing naming them. Developers subscribe to the listing in the portal, and the subscription comes
// back by webhook (subscription_service.go). An MCP proxy's listing can offer only the plans the proxy offers
// (its Plans tab), since those are the plans its subscriptions are meant for.

// ListingPlan is a subscription plan as a listing offers it.
type ListingPlan struct {
	// ID is the plan's id in the core.
	ID     string
	Handle string
	Name   string
	// Usable: active and not deprecated, so it can be published.
	Usable bool
	// Deprecated: never published again, even by a listing that offers it (as Platform API).
	Deprecated bool
	// Expired: past its expiry time, so it can't be added to a listing (as an MCP proxy's plans).
	Expired bool
	// Limits are its request-count windows in the portal's limit shape, for portals that predate conditions.
	Limits []portalclient.PlanLimit
	// Conditions are all of its conditions, sent to the portal as Platform API sends them; none means unlimited.
	Conditions []subscriptionplan.Condition
}

// PlanLookup reads the organization's plans with the handles; a handle with no plan is absent.
type PlanLookup func(ctx context.Context, orgID string, handles []string) (map[string]ListingPlan, error)

// PlanRef is a plan a listing offers, with its name now ("" when the plan is gone).
type PlanRef struct {
	Handle string
	Name   string
}

// listingPlans implements PlanLookup with the plans the core keeps.
func (c corePlans) listingPlans(ctx context.Context, orgID string, handles []string) (map[string]ListingPlan, error) {
	out := make(map[string]ListingPlan, len(handles))
	for _, h := range handles {
		p, err := c.get(ctx, orgID, h)
		if errors.Is(err, errPlanNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read subscription plan %s: %w", h, err)
		}
		out[h] = ListingPlan{
			ID: p.ID, Handle: p.Handle, Name: p.DisplayName,
			Usable:     planUsable(p),
			Deprecated: p.DeprecatedAt != nil,
			Expired:    planExpired(p, time.Now()),
			Limits:     requestLimits(planConditions(p)),
			Conditions: planConditions(p),
		}
	}
	return out, nil
}

// requestLimits maps a plan's request-count windows to the portal's REQUEST_COUNT limits.
func requestLimits(conditions []subscriptionplan.Condition) []portalclient.PlanLimit {
	limits := []portalclient.PlanLimit{}
	for _, c := range conditions {
		if c.Type != subscriptionplan.ConditionTypeRequestCount {
			continue
		}
		var params subscriptionplan.Limits
		if err := json.Unmarshal(c.Params, &params); err != nil {
			continue
		}
		for _, w := range params.Limits {
			limits = append(limits, portalclient.PlanLimit{
				LimitType: portalclient.LimitTypeRequestCount, LimitCount: w.Count,
				TimeUnit: w.TimeUnit, TimeAmount: max(w.TimeAmount, 1),
			})
		}
	}
	return limits
}

// findPlansTimeout bounds reading the portal's plans, all pages (Platform API: 11s).
const findPlansTimeout = 11 * time.Second

// SetPlans gives the service the organization's plans. Without them a listing offers no plans.
func (s *publishingService) SetPlans(lookup PlanLookup) { s.plans = lookup }

func (s *publishingService) lookupPlans(ctx context.Context, orgID string, handles []string) (map[string]ListingPlan, error) {
	if s.plans == nil || len(handles) == 0 {
		return map[string]ListingPlan{}, nil
	}
	return s.plans(ctx, orgID, handles)
}

// maxPlanHandle is a plan handle's column size.
const maxPlanHandle = 40

// cleanPlanHandles trims the handles and drops blanks and repeats in one pass, as Platform API's dedupe,
// keeping the order given. A handle no plan could have (too long, not text) is refused before any read.
func cleanPlanHandles(handles []string) ([]string, error) {
	out := make([]string, 0, len(handles))
	seen := make(map[string]struct{}, len(handles))
	for _, h := range handles {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if _, dup := seen[h]; dup {
			continue
		}
		if !utf8.ValidString(h) || utf8.RuneCountInString(h) > maxPlanHandle {
			return nil, fmt.Errorf("%w: subscription plan handles are text of at most %d characters", httpx.ErrInvalidInput, maxPlanHandle)
		}
		if err := checkText(h); err != nil {
			return nil, err
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out, nil
}

// draftPlans decides the plans a saved draft offers. keep leaves the current ones, none for a
// new draft. A requested list must name plans the proxy offers that are usable; a plan in kept that the proxy still offers may stay as
// it is although since deactivated, expired or deprecated (as Platform API: the plans the live listing
// offers and, once it is published, those the draft selects; a first draft keeps none). Publishing then
// decides (publishPlans).
func (s *publishingService) draftPlans(
	ctx context.Context, orgID string, offered []string, current []PublicationPlan, kept, requested []string, keep bool,
) ([]PublicationPlan, error) {
	if keep {
		return current, nil
	}
	handles, err := cleanPlanHandles(requested)
	if err != nil {
		return nil, err
	}
	// Only plans the proxy offers are read, so the reads are bounded by the proxy's own list.
	var notOffered, unusable, deprecated, toRead []string
	for _, h := range handles {
		if slices.Contains(offered, h) {
			toRead = append(toRead, h)
		} else {
			notOffered = append(notOffered, h)
		}
	}
	plans, err := s.lookupPlans(ctx, orgID, toRead)
	if err != nil {
		return nil, err
	}
	for _, h := range toRead {
		p, ok := plans[h]
		switch {
		case !ok:
			unusable = append(unusable, h)
		case slices.Contains(kept, h):
		case p.Deprecated:
			deprecated = append(deprecated, h)
		case !p.Usable || p.Expired:
			unusable = append(unusable, h)
		}
	}
	if err := planProblems(notOffered, unusable, deprecated); err != nil {
		return nil, err
	}
	out := make([]PublicationPlan, 0, len(handles))
	for _, h := range handles {
		p := plans[h]
		out = append(out, PublicationPlan{SubscriptionPlanID: p.ID, PlanHandle: h, DisplayName: p.Name})
	}
	return out, nil
}

// planProblems names the plans a listing can't offer. Deprecated ones alone are their own conflict
// (errPlanDeprecated), as on Platform API; a plan that is gone or not offered by the proxy comes first.
func planProblems(notOffered, unusable, deprecated []string) error {
	var parts []string
	if len(unusable) > 0 {
		parts = append(parts, "subscription plans that are not found, not active or expired: "+strings.Join(unusable, ", "))
	}
	if len(notOffered) > 0 {
		parts = append(parts, "subscription plans the MCP proxy doesn't offer (its Plans tab): "+strings.Join(notOffered, ", "))
	}
	if len(parts) > 0 {
		if len(deprecated) > 0 {
			parts = append(parts, "subscription plans that are deprecated: "+strings.Join(deprecated, ", "))
		}
		return fmt.Errorf("%w: %s", httpx.ErrInvalidInput, strings.Join(parts, "; "))
	}
	if len(deprecated) > 0 {
		return fmt.Errorf("%w and can't be offered: %s", errPlanDeprecated, strings.Join(deprecated, ", "))
	}
	return nil
}

// publishPlans checks the plans a draft offers just before it is published: each still offered by the proxy,
// and usable, or, as on Platform API, inactive or expired but offered by the live listing already. A
// deprecated plan is never published.
func (s *publishingService) publishPlans(
	ctx context.Context, orgID string, offered, live, handles []string,
) ([]ListingPlan, error) {
	if len(handles) == 0 {
		return nil, nil
	}
	if s.plans == nil {
		return nil, fmt.Errorf("%w: subscription plans are not available here, so the listing can't offer any", httpx.ErrInvalidInput)
	}
	plans, err := s.lookupPlans(ctx, orgID, handles)
	if err != nil {
		return nil, err
	}
	out := make([]ListingPlan, 0, len(handles))
	var notOffered, unusable, deprecated []string
	for _, h := range handles {
		p, ok := plans[h]
		switch {
		case !ok:
			unusable = append(unusable, h)
		case !slices.Contains(offered, h):
			notOffered = append(notOffered, h)
		case p.Deprecated:
			deprecated = append(deprecated, h)
		case (!p.Usable || p.Expired) && !slices.Contains(live, h):
			unusable = append(unusable, h)
		default:
			out = append(out, p)
		}
	}
	if err := planProblems(notOffered, unusable, deprecated); err != nil {
		return nil, fmt.Errorf("%w; remove them from the listing", err)
	}
	return out, nil
}

// syncPlans makes sure the portal has every plan as it is here, as Platform API's publish does: the plans it lacks
// are created, copies whose name, limits or conditions differ are updated (conditions only where the portal lists
// them; an older portal ignores them). A portal copy with pricing refuses the publish:
// plans made here are free. It returns the handles it created, for undoPlans.
func (s *publishingService) syncPlans(
	ctx context.Context, orgID string, portal *Portal, target portalclient.Target, plans []ListingPlan,
) ([]string, error) {
	if len(plans) == 0 {
		return nil, nil
	}
	handles := make([]string, 0, len(plans))
	for _, p := range plans {
		handles = append(handles, p.Handle)
	}
	// Reading the portal's plans has its own bound, as on Platform API, so slow pages
	// leave time for the push.
	fctx, cancel := context.WithTimeout(ctx, findPlansTimeout)
	copies, err := s.client.FindPlans(fctx, target, handles)
	cancel()
	if err != nil {
		return nil, s.portalError(ctx, orgID, portal, "read the portal's subscription plans", err)
	}
	var missing, changed []portalclient.Plan
	for _, p := range plans {
		want := portalclient.Plan{Handle: p.Handle, DisplayName: p.Name, Limits: p.Limits, Conditions: p.Conditions}
		portalCopy, ok := copies[p.Handle]
		switch {
		case !ok:
			missing = append(missing, want)
		case portalCopy.Paid:
			return nil, fmt.Errorf("%w: subscription plan %q is a paid plan on the API portal; plans from here are free",
				ErrPortalRejected, p.Handle)
		case strings.TrimSpace(portalCopy.DisplayName) != strings.TrimSpace(p.Name) || !sameLimits(p.Limits, portalCopy.Limits) ||
			(portalCopy.ConditionsListed && !sameConditionSet(p.Conditions, portalCopy.Conditions)):
			changed = append(changed, want)
		}
	}
	if err := s.client.CreatePlans(ctx, target, missing); err != nil {
		return nil, s.portalError(ctx, orgID, portal, "create the subscription plans", err)
	}
	created := make([]string, 0, len(missing))
	for _, p := range missing {
		created = append(created, p.Handle)
	}
	if err := s.client.UpdatePlans(ctx, target, changed); err != nil {
		s.undoPlans(ctx, orgID, portal, target, created)
		return nil, s.portalError(ctx, orgID, portal, "update the subscription plans", err)
	}
	return created, nil
}

// undoPlans removes the plans a failed publish created on the portal, on its own deadline. What can't be removed
// is logged: the portal keeps a plan a listing offers, which happens when the push went through but its reply
// was lost.
func (s *publishingService) undoPlans(
	ctx context.Context, orgID string, portal *Portal, target portalclient.Target, created []string,
) {
	if len(created) == 0 {
		return
	}
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	for i := len(created) - 1; i >= 0; i-- {
		if err := s.client.DeletePlan(uctx, target, created[i]); err != nil {
			s.logger.WarnContext(ctx, "a failed publish left a subscription plan it created on the API portal",
				"orgID", orgID, "portal", portal.Handle, "plan", created[i], "error", err)
		}
	}
}

// sameLimits reports whether two limit lists are equal, ignoring order and the case of the codes.
func sameLimits(want, got []portalclient.PlanLimit) bool {
	if len(want) != len(got) {
		return false
	}
	key := func(l portalclient.PlanLimit) string {
		return fmt.Sprintf("%s|%d|%s|%d", strings.ToUpper(l.LimitType), l.LimitCount, strings.ToUpper(l.TimeUnit),
			max(l.TimeAmount, 1))
	}
	counts := make(map[string]int, len(want))
	for _, l := range want {
		counts[key(l)]++
	}
	for _, l := range got {
		k := key(l)
		if counts[k] == 0 {
			return false
		}
		counts[k]--
	}
	return true
}

// sameConditionSet reports whether the portal's copy has the plan's conditions, in any order (the portal sorts
// them). A list that can't be read as conditions differs, so the copy is updated.
func sameConditionSet(want, got []subscriptionplan.Condition) bool {
	a, err := subscriptionplan.NormalizeConditions(want)
	if err != nil {
		return false
	}
	b, err := subscriptionplan.NormalizeConditions(got)
	if err != nil {
		return false
	}
	byID := func(x, y subscriptionplan.Condition) int { return strings.Compare(x.ID, y.ID) }
	slices.SortFunc(a, byID)
	slices.SortFunc(b, byID)
	return subscriptionplan.SameConditions(a, b)
}

// planRefs names a listing's plans as they are now; a plan that is gone keeps its handle with no name.
func (s *publishingService) planRefs(ctx context.Context, orgID string, handles []string) ([]PlanRef, error) {
	out := make([]PlanRef, 0, len(handles))
	if len(handles) == 0 {
		return out, nil
	}
	plans, err := s.lookupPlans(ctx, orgID, handles)
	if err != nil {
		return nil, err
	}
	for _, h := range handles {
		out = append(out, PlanRef{Handle: h, Name: plans[h].Name})
	}
	return out, nil
}
