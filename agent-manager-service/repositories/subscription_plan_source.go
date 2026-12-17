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

package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// SubscriptionPlanSourceChange is a plan created or changed where it was made (a developer portal), as the AI Hub
// module's webhook delivers it.
type SubscriptionPlanSourceChange struct {
	OrgID string
	// Origin is the source's name (the AI Hub's webhook_source_name setting).
	Origin      string
	Handle      string
	Name        string
	Description string
	// Conditions are the plan's conditions; nil from a sender that predates them, which sends RequestWindows.
	Conditions     *[]subscriptionplan.Condition
	RequestWindows []subscriptionplan.Window
	// Paid marks a priced plan, stored without its price.
	Paid bool
	// Created marks the creation of the plan at the source, rather than a change.
	Created    bool
	OccurredAt time.Time
}

// Plans made, changed or deleted elsewhere reach Agent Manager as webhook events
// (plan_webhook_controller.go) and are copied here.

// upsertFromWebhook copies a plan created or updated at its source (origin, the portal's name), as of occurredAt
// there.
//   - A change made there before the plan's last change there is out of date: it changes nothing, so an
//     older event delivered late can't bring back an older state.
//   - A new plan is created dated when it was made at the source, so a later deletion event isn't mistaken
//     for the deletion of an older plan with the same handle.
//   - An existing plan's name, description and conditions are updated when they differ, so an echo of
//     a change made here changes nothing. The in-use lock does not apply: the source made the change.
//   - A deprecated plan doesn't change: an update is ignored, and a creation made after the deprecation (a new
//     plan at the source with the handle of the deprecated one) is refused (subscriptionplan.ErrDeprecated).
//   - A creation with the handle of a plan made elsewhere (another origin) is refused (subscriptionplan.ErrOriginConflict).
//
// Senders that predate conditions send only request limits (requestWindows); those change only the
// request-count condition. A priced plan is stored without its price: Agent Manager plans are free for now.
func (s *planService) ApplyFromSource(ctx context.Context, c SubscriptionPlanSourceChange) error {
	orgID, origin, handle, name, description := c.OrgID, c.Origin, c.Handle, c.Name, c.Description
	conditions, requestWindows, paid, created, occurredAt := c.Conditions, c.RequestWindows, c.Paid, c.Created, c.OccurredAt
	if paid {
		s.log.InfoContext(ctx, "storing a priced plan from the webhook without its price", "orgId", orgID, "plan", handle)
	}
	// Stored trimmed, so compare trimmed: a name with edge spaces would otherwise update on every event.
	name = strings.TrimSpace(name)
	// The source may hold a longer description than the column; keep the plan in sync.
	description = truncateRunes(strings.TrimSpace(description), subscriptionplan.MaxDescriptionChars)
	at := occurredAt.UTC()

	_, err := s.applyFromSource(ctx, orgID, origin, handle, name, description, conditions, requestWindows, created, at)
	if errors.Is(err, subscriptionplan.ErrStaleEvent) {
		s.log.InfoContext(ctx, "ignoring an out-of-date subscription plan event", "orgId", orgID, "plan", handle,
			"occurredAt", at)
		return nil
	}
	return err
}

func (s *planService) applyFromSource(ctx context.Context, orgID, origin, handle, name, description string,
	conditions *[]subscriptionplan.Condition, requestWindows []subscriptionplan.Window, created bool, at time.Time,
) (*models.SubscriptionPlan, error) {
	existing, err := s.Get(ctx, orgID, handle)
	if err != nil && !errors.Is(err, subscriptionplan.ErrNotFound) {
		return nil, err
	}
	if existing == nil {
		deletedAt, deleted, err := sourceDeletedAt(s.db.WithContext(ctx), orgID, handle)
		if err != nil {
			return nil, err
		}
		if deleted && !at.After(deletedAt) {
			// The source deleted this plan, and the deletion is newer than this event: a late or repeated
			// delivery doesn't make it again.
			return nil, subscriptionplan.ErrStaleEvent
		}
		planConditions, err := sourceConditions(nil, conditions, requestWindows)
		if err != nil {
			return nil, err
		}
		made, err := s.Create(ctx, orgID, "", &models.SubscriptionPlan{
			Handle: handle, Name: name, Description: description, Origin: origin,
			Conditions: planConditions, CreatedAt: at, SourceChangedAt: &at,
		})
		if err == nil || !errors.Is(err, subscriptionplan.ErrExists) {
			return made, err
		}
		// A concurrent delivery created it first: reconcile against that copy instead.
		if existing, err = s.Get(ctx, orgID, handle); err != nil {
			return nil, err
		}
	}
	if existing.SourceChangedAt != nil && at.Before(*existing.SourceChangedAt) {
		return nil, subscriptionplan.ErrStaleEvent
	}
	if existing.Deprecated() {
		if created && at.After(*existing.DeprecatedAt) {
			return nil, fmt.Errorf("%w: %s", subscriptionplan.ErrDeprecated, handle)
		}
		s.log.InfoContext(ctx, "ignoring a change of a deprecated subscription plan", "orgId", orgID, "plan", handle)
		return existing, nil
	}
	if created && existing.Origin != origin {
		return nil, fmt.Errorf("%w: %s (made at %s)", subscriptionplan.ErrOriginConflict, handle, existing.Origin)
	}
	planConditions, err := sourceConditions(existing.Conditions, conditions, requestWindows)
	if err != nil {
		return nil, err
	}
	if existing.Name == name && existing.Description == description &&
		subscriptionplan.SameConditions(existing.Conditions, planConditions) {
		// An echo of the plan as it is: only the date of the source's change is recorded.
		return existing, s.recordSourceChange(ctx, orgID, handle, at)
	}
	// The update checks the dates again with the plan locked.
	return s.Update(ctx, orgID, handle, "", &models.SubscriptionPlanUpdate{
		Name: &name, Description: &description,
		Conditions: &planConditions, FromSource: true, SourceChangedAt: &at,
	})
}

// recordSourceChange moves the plan's source date forward to at; it publishes nothing, since the plan is unchanged.
func (s *planService) recordSourceChange(ctx context.Context, orgID, handle string, at time.Time) error {
	err := s.db.WithContext(ctx).Exec(`UPDATE subscription_plans SET source_changed_at = ? `+
		`WHERE org_id = ? AND handle = ? AND (source_changed_at IS NULL OR source_changed_at < ?)`,
		at, orgID, handle, at).Error
	if err != nil {
		return fmt.Errorf("record the source change of plan %s: %w", handle, err)
	}
	return nil
}

// deleteFromWebhook follows a plan deleted at its source, at occurredAt there, by deprecating it: the plan stays
// for the subscriptions on it.
//   - A plan that is gone or already deprecated stays as it is, so a repeated delivery succeeds.
//   - A plan created after occurredAt is a newer plan with the same handle (made again here); the
//     deletion was of the older one, so the newer plan is kept.
//   - A plan changed at its source after occurredAt (source_changed_at) is kept as it is: the deletion is out
//     of date (checked under the plan's lock, in deprecateAt).
//
// The in-use check does not apply: the source deleted the plan.
func (s *planService) DeprecateFromSource(ctx context.Context, orgID, handle string, occurredAt time.Time) error {
	at := occurredAt.UTC()
	existing, err := s.Get(ctx, orgID, handle)
	if errors.Is(err, subscriptionplan.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if existing.CreatedAt.After(at) {
		s.log.InfoContext(ctx, "ignoring the deletion of an older subscription plan with the same handle",
			"orgId", orgID, "plan", handle)
		return nil
	}
	_, err = s.deprecateAt(ctx, orgID, handle, "", &at)
	if errors.Is(err, subscriptionplan.ErrNotFound) {
		return nil
	}
	return err
}

// DeleteFromSource follows a plan deleted at its source (subscription_plan.deleted) by deleting it here too. The
// source deletes only a plan nothing uses there. A plan that is gone counts as deleted, so a repeated delivery
// succeeds; a plan created after occurredAt is a newer plan with the same handle and is kept; a deletion older than
// the plan's last change at its source is out of date. A plan an MCP proxy here still offers, or with subscriptions
// here, is deprecated instead, so nothing is left offering a plan that is gone.
func (s *planService) DeleteFromSource(ctx context.Context, orgID, handle string, occurredAt time.Time) error {
	at := occurredAt.UTC()
	existing, err := s.Get(ctx, orgID, handle)
	if errors.Is(err, subscriptionplan.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if existing.CreatedAt.After(at) {
		s.log.InfoContext(ctx, "ignoring the deletion of an older subscription plan with the same handle",
			"orgId", orgID, "plan", handle)
		return nil
	}
	_, stale, err := s.deleteUnused(ctx, orgID, handle, "", existing.UUID, &at)
	var inUse *subscriptionplan.InUseError
	switch {
	case err == nil:
		if stale {
			s.log.InfoContext(ctx, "ignoring an out-of-date deletion of a subscription plan from its source",
				"orgId", orgID, "plan", handle)
		}
		return nil
	case errors.Is(err, subscriptionplan.ErrNotFound):
		return nil
	case !errors.As(err, &inUse):
		return err
	}
	// Something uses the plan here, or that can't be checked: keep it for its subscribers and offers, deprecated.
	s.log.InfoContext(ctx, "a subscription plan deleted at its source is in use here; deprecating it instead",
		"orgId", orgID, "plan", handle, "reason", err.Error())
	_, err = s.deprecatePlan(ctx, orgID, handle, existing.UUID, "", &at)
	if errors.Is(err, subscriptionplan.ErrNotFound) {
		return nil
	}
	return err
}

// sourceConditions returns the conditions an event gives the plan: the event's conditions, or,
// from an older sender, the current ones with only the request-count condition replaced by its limits
// (keeping onExceed, which that sender can't set).
func sourceConditions(current []subscriptionplan.Condition, conditions *[]subscriptionplan.Condition, requestWindows []subscriptionplan.Window) ([]subscriptionplan.Condition, error) {
	if conditions != nil {
		return subscriptionplan.NormalizeConditions(*conditions)
	}
	if len(requestWindows) == 0 {
		return subscriptionplan.NormalizeConditions(withRequestLimit(current, nil))
	}
	onExceed := subscriptionplan.OnExceedReject
	for _, c := range current {
		if c.Type != subscriptionplan.ConditionTypeRequestCount {
			continue
		}
		var params subscriptionplan.Limits
		if err := json.Unmarshal(c.Params, &params); err == nil && params.OnExceed == subscriptionplan.OnExceedAllow {
			onExceed = subscriptionplan.OnExceedAllow
		}
		break
	}
	params, err := json.Marshal(subscriptionplan.Limits{Limits: requestWindows, OnExceed: onExceed})
	if err != nil {
		return nil, err
	}
	requestLimit := subscriptionplan.Condition{ID: subscriptionplan.ConditionIDRequests, Type: subscriptionplan.ConditionTypeRequestCount, Params: params}
	return subscriptionplan.NormalizeConditions(withRequestLimit(current, &requestLimit))
}

// truncateRunes cuts s to at most n characters.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// recordSourceDeletionTx records, in tx, that the source deleted the plan with the handle at at (by its clock), so a
// webhook delivery that happened before then doesn't make the plan again (sourceDeletedAt). A later deletion of a
// plan made again with the handle replaces the record.
func recordSourceDeletionTx(tx *gorm.DB, orgID, handle string, at time.Time) error {
	if err := tx.Exec(`DELETE FROM subscription_plan_source_deletions WHERE org_id = ? AND handle = ?`,
		orgID, handle).Error; err != nil {
		return fmt.Errorf("record the source deletion of plan %s: %w", handle, err)
	}
	if err := tx.Exec(`INSERT INTO subscription_plan_source_deletions (org_id, handle, deleted_at) VALUES (?, ?, ?)`,
		orgID, handle, at.UTC()).Error; err != nil {
		return fmt.Errorf("record the source deletion of plan %s: %w", handle, err)
	}
	return nil
}

// sourceDeletedAt returns when the source last deleted the plan with the handle; found is false when it never did.
func sourceDeletedAt(db *gorm.DB, orgID, handle string) (at time.Time, found bool, err error) {
	var rows []struct{ DeletedAt time.Time }
	if err := db.Raw(`SELECT deleted_at FROM subscription_plan_source_deletions WHERE org_id = ? AND handle = ?`,
		orgID, handle).Scan(&rows).Error; err != nil {
		return time.Time{}, false, fmt.Errorf("read the source deletion of plan %s: %w", handle, err)
	}
	if len(rows) == 0 {
		return time.Time{}, false, nil
	}
	return rows[0].DeletedAt.UTC(), true, nil
}
