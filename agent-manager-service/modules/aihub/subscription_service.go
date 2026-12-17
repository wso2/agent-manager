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
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
)

// Subscriptions are made in a developer portal: a subscriber subscribes to an MCP server there, on one of the
// plans it offers, and gets a subscription key. The portal's webhook events copy each subscription in
// (plan_webhook_controller.go), and the AI Gateway sends it to the gateways, which accept the key only on that
// MCP server (subscription-validation) and hold it to the plan's limits.

// subscriptionChange is what a webhook delivery asks of a subscription, as of At at the portal.
type subscriptionChange struct {
	Event          string // created, updated, plan_changed, token_regenerated or deleted
	At             time.Time
	SourceID       string // the portal's subscription id
	SubscriberID   string
	ArtifactKind   string
	ArtifactHandle string
	PlanHandle     string
	Status         string
	Token          *string // on created and token_regenerated
	// plan is the plan PlanHandle names, read from the core before the change's transaction opens (created and
	// plan_changed); planErr is why it could not be read.
	plan    *modkit.SubscriptionPlan
	planErr error
}

// subscriptionRow is a stored subscription.
type subscriptionRow struct {
	ID              string
	OrgID           string
	SourceID        string
	ArtifactKind    string
	ArtifactHandle  string
	PlanID          string
	SubscriberID    string
	Status          string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	SourceChangedAt time.Time
}

const subscriptionColumns = `id, org_id, source_id, artifact_kind, artifact_handle, plan_id, subscriber_id, status, ` +
	`created_at, updated_at, source_changed_at`

// subscriptionService holds the subscriptions. It reads and writes only the module's own tables, and keeps
// each subscription key in the core's secret store.
type subscriptionService struct {
	db      func() *gorm.DB
	secrets func() modkit.Secrets
	plans   corePlans
	publish func(ctx context.Context, tx *gorm.DB, data subplanv1.SubscriptionChange) error
	log     *slog.Logger
	now     func() time.Time
}

// tokenPath is where a subscription's key is kept in the core's secret store.
func tokenPath(subscriptionID string) string { return "subscriptions/" + subscriptionID + "/token" }

var errSubscriptionPlanUnknown = errors.New("the subscription's plan is not a plan of the organization")

// applyFromWebhook copies a subscription event in. Events are applied in the order they happened at the portal:
// one older than the subscription's last change there changes nothing. An event for a subscription that is
// not here (an update before its creation arrived, or after its deletion) changes nothing either; the portal
// sends the subscription whole on its next creation. Repeats change nothing.
func (s *subscriptionService) applyFromWebhook(ctx context.Context, orgID string, ch subscriptionChange) error {
	// The plan the event names is read from the core before the transaction opens: the core reads its own tables,
	// which the module's transaction must not wait on.
	if ch.Event == "created" || ch.Event == "plan_changed" {
		ch.plan, ch.planErr = s.plans.get(ctx, orgID, ch.PlanHandle)
	}
	var newID uuid.UUID
	return modkit.WithSecretTransaction(ctx, s.db(), s.secrets(), func(ctx context.Context, tx *gorm.DB) error {
		existing, err := s.find(tx, orgID, ch)
		if err != nil {
			return err
		}
		if existing != nil && ch.At.Before(existing.SourceChangedAt.UTC()) {
			s.log.InfoContext(ctx, "ignoring an out-of-date subscription event", "orgId", orgID,
				"subscription", existing.ID, "event", ch.Event)
			return nil
		}
		switch ch.Event {
		case "deleted":
			if existing == nil {
				return nil
			}
			return s.remove(ctx, tx, orgID, existing)
		case "created":
			if existing == nil {
				if newID == uuid.Nil {
					newID, err = uuid.NewV7()
					if err != nil {
						return fmt.Errorf("new subscription id: %w", err)
					}
				}
				return s.replaceOrInsert(ctx, tx, orgID, ch, newID)
			}
		}
		if existing == nil {
			s.log.InfoContext(ctx, "ignoring an event for a subscription that is not here", "orgId", orgID,
				"sourceId", ch.SourceID, "event", ch.Event)
			return nil
		}
		return s.update(ctx, tx, orgID, existing, ch)
	})
}

// find reads the subscription an event is about: by the portal's subscription id, or else by subscriber and
// artifact (one subscription per subscriber and artifact).
func (s *subscriptionService) find(tx *gorm.DB, orgID string, ch subscriptionChange) (*subscriptionRow, error) {
	var rows []subscriptionRow
	q := tx.Raw(`SELECT `+subscriptionColumns+` FROM mod_ai_hub_subscriptions WHERE org_id = ? AND source_id = ?`,
		orgID, ch.SourceID)
	if ch.SourceID == "" {
		q = tx.Raw(`SELECT `+subscriptionColumns+` FROM mod_ai_hub_subscriptions `+
			`WHERE org_id = ? AND artifact_kind = ? AND artifact_handle = ? AND subscriber_id = ?`,
			orgID, ch.ArtifactKind, ch.ArtifactHandle, ch.SubscriberID)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("read subscription: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil //nolint:nilnil // not found is no error here: the caller decides
	}
	return &rows[0], nil
}

// planID resolves the plan an event names by its handle. A deprecated plan takes no new subscriptions
// (errPlanDeprecated): only a subscription already on it (current, its plan's ID) keeps it.
func (s *subscriptionService) planID(ch subscriptionChange, current string) (string, error) {
	handle, p, err := ch.PlanHandle, ch.plan, ch.planErr
	if p == nil && err == nil {
		err = errPlanNotFound
	}
	if errors.Is(err, errPlanNotFound) {
		return "", fmt.Errorf("%w: %s", errSubscriptionPlanUnknown, handle)
	}
	if err != nil {
		return "", err
	}
	if p.DeprecatedAt != nil && p.ID != current {
		return "", fmt.Errorf("%w: %s takes no new subscriptions", errPlanDeprecated, handle)
	}
	return p.ID, nil
}

// lockPlan locks the plan a subscription is to be put on, in tx, so a deletion of the plan either counts this
// subscription or has already removed the plan (errSubscriptionPlanUnknown).
func (s *subscriptionService) lockPlan(ctx context.Context, tx *gorm.DB, orgID, planID, handle string) error {
	if _, err := s.plans.core().LockSubscriptionPlanByID(ctx, tx, orgID, planID); err != nil {
		if errors.Is(err, modkit.ErrNotFound) {
			return fmt.Errorf("%w: %s", errSubscriptionPlanUnknown, handle)
		}
		return fmt.Errorf("lock plan %s: %w", handle, err)
	}
	return nil
}

// replaceOrInsert adds a created subscription. A subscriber has one subscription per artifact, so one the
// subscriber already has under another portal id is replaced when this one is newer: the subscriber
// unsubscribed and subscribed again, and the old deletion, arriving after, then finds nothing to delete. An
// older creation changes nothing.
func (s *subscriptionService) replaceOrInsert(ctx context.Context, tx *gorm.DB, orgID string, ch subscriptionChange, id uuid.UUID) error {
	if ch.SourceID != "" {
		var rows []subscriptionRow
		if err := tx.Raw(`SELECT `+subscriptionColumns+` FROM mod_ai_hub_subscriptions `+
			`WHERE org_id = ? AND artifact_kind = ? AND artifact_handle = ? AND subscriber_id = ?`,
			orgID, ch.ArtifactKind, ch.ArtifactHandle, ch.SubscriberID).Scan(&rows).Error; err != nil {
			return fmt.Errorf("read the subscriber's subscription: %w", err)
		}
		if len(rows) > 0 {
			old := &rows[0]
			if !ch.At.After(old.SourceChangedAt.UTC()) {
				s.log.InfoContext(ctx, "ignoring a subscription older than the subscriber's current one", "orgId", orgID,
					"artifact", ch.ArtifactHandle, "sourceId", ch.SourceID, "current", old.ID)
				return nil
			}
			// The new subscription's plan is locked before the old row is deleted, so this takes the plan's lock
			// and then the subscription's, in the order a plan change takes them.
			planID, err := s.planID(ch, "")
			if err != nil {
				return err
			}
			if err := s.lockPlan(ctx, tx, orgID, planID, ch.PlanHandle); err != nil {
				return err
			}
			s.log.InfoContext(ctx, "a newer subscription replaces the subscriber's current one", "orgId", orgID,
				"artifact", ch.ArtifactHandle, "sourceId", ch.SourceID, "replaced", old.ID)
			if err := s.remove(ctx, tx, orgID, old); err != nil {
				return err
			}
		}
	}
	return s.insert(ctx, tx, orgID, ch, id)
}

func (s *subscriptionService) insert(ctx context.Context, tx *gorm.DB, orgID string, ch subscriptionChange, id uuid.UUID) error {
	if ch.Token == nil || *ch.Token == "" {
		return invalid("a created subscription carries its token")
	}
	planID, err := s.planID(ch, "")
	if err != nil {
		return err
	}
	if err := s.lockPlan(ctx, tx, orgID, planID, ch.PlanHandle); err != nil {
		return err
	}
	now := s.now().UTC()
	err = tx.Transaction(func(sp *gorm.DB) error {
		return sp.Exec(`INSERT INTO mod_ai_hub_subscriptions (`+subscriptionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id.String(), orgID, ch.SourceID, ch.ArtifactKind, ch.ArtifactHandle, planID, ch.SubscriberID,
			statusOrActive(ch.Status), now, now, ch.At.UTC()).Error
	})
	if dberr.IsDuplicateKey(err) {
		// A concurrent delivery added the subscriber's subscription to this artifact first.
		s.log.InfoContext(ctx, "ignoring a second subscription of the subscriber to the artifact", "orgId", orgID,
			"artifact", ch.ArtifactHandle, "sourceId", ch.SourceID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("insert subscription: %w", err)
	}
	if err := s.secrets().In(tx).Put(ctx, orgID, tokenPath(id.String()), *ch.Token); err != nil {
		return fmt.Errorf("store the subscription key: %w", err)
	}
	s.log.InfoContext(ctx, "subscription copied in from the developer portal", "orgId", orgID,
		"subscription", id.String(), "artifact", ch.ArtifactHandle, "plan", ch.PlanHandle)
	return s.publish(ctx, tx, subplanv1.SubscriptionChange{
		OrgID: orgID, SubscriptionID: id.String(), ArtifactKind: ch.ArtifactKind, ArtifactHandle: ch.ArtifactHandle,
		Action: subplanv1.Created,
	})
}

// update applies an update, plan change, token regeneration or a repeated creation.
func (s *subscriptionService) update(ctx context.Context, tx *gorm.DB, orgID string, row *subscriptionRow, ch subscriptionChange) error {
	planID, status := row.PlanID, row.Status
	setPlan := false
	switch ch.Event {
	case "created", "plan_changed":
		var err error
		if planID, err = s.planID(ch, row.PlanID); err != nil {
			return err
		}
		// Locked even when it is the plan the row was read on: the row was read unlocked, and the plan
		// must still exist when it is written.
		if err := s.lockPlan(ctx, tx, orgID, planID, ch.PlanHandle); err != nil {
			return err
		}
		setPlan = true
	}
	if ch.Event == "created" || ch.Event == "updated" {
		status = statusOrActive(ch.Status)
	}
	if ch.Token != nil && *ch.Token != "" {
		if err := s.secrets().In(tx).Put(ctx, orgID, tokenPath(row.ID), *ch.Token); err != nil {
			return fmt.Errorf("store the subscription key: %w", err)
		}
	}
	// Only a creation or plan change writes the plan, which it has locked: an update or token regeneration
	// keeps the plan the subscription is on now, not the one it was read on.
	set, args := `status = ?, updated_at = ?, source_changed_at = ?`, []any{status, s.now().UTC(), ch.At.UTC()}
	if setPlan {
		set, args = `plan_id = ?, `+set, append([]any{planID}, args...)
	}
	if err := tx.Exec(`UPDATE mod_ai_hub_subscriptions SET `+set+` WHERE org_id = ? AND id = ?`,
		append(args, orgID, row.ID)...).Error; err != nil {
		return fmt.Errorf("update subscription %s: %w", row.ID, err)
	}
	return s.publish(ctx, tx, subplanv1.SubscriptionChange{
		OrgID: orgID, SubscriptionID: row.ID, ArtifactKind: row.ArtifactKind, ArtifactHandle: row.ArtifactHandle,
		Action: subplanv1.Updated,
	})
}

func (s *subscriptionService) remove(ctx context.Context, tx *gorm.DB, orgID string, row *subscriptionRow) error {
	res := tx.Exec(`DELETE FROM mod_ai_hub_subscriptions WHERE org_id = ? AND id = ?`, orgID, row.ID)
	if res.Error != nil {
		return fmt.Errorf("delete subscription %s: %w", row.ID, res.Error)
	}
	if res.RowsAffected == 0 {
		return nil
	}
	if err := s.secrets().In(tx).Delete(ctx, orgID, tokenPath(row.ID)); err != nil {
		return fmt.Errorf("delete the subscription key: %w", err)
	}
	s.log.InfoContext(ctx, "subscription deleted at the developer portal", "orgId", orgID, "subscription", row.ID)
	return s.publish(ctx, tx, subplanv1.SubscriptionChange{
		OrgID: orgID, SubscriptionID: row.ID, ArtifactKind: row.ArtifactKind, ArtifactHandle: row.ArtifactHandle,
		Action: subplanv1.Deleted,
	})
}

func statusOrActive(status string) string {
	if strings.EqualFold(status, subplanv1.SubscriptionInactive) {
		return subplanv1.SubscriptionInactive
	}
	return subplanv1.SubscriptionActive
}

// list returns the subscriptions to one artifact, with their keys, for gateways.
func (s *subscriptionService) list(ctx context.Context, orgID, kind, handle string) ([]subplanv1.Subscription, error) {
	var rows []subscriptionRow
	if err := s.db().WithContext(ctx).Raw(`SELECT `+subscriptionColumns+` FROM mod_ai_hub_subscriptions `+
		`WHERE org_id = ? AND artifact_kind = ? AND artifact_handle = ? ORDER BY created_at`, orgID, kind, handle).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}
	out := make([]subplanv1.Subscription, 0, len(rows))
	for i := range rows {
		sub, err := s.withToken(ctx, &rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, nil
}

// planIDs lists the plans a subscription to one of the artifacts is on, without reading any key.
func (s *subscriptionService) planIDs(ctx context.Context, orgID, kind string, handles []string) ([]string, error) {
	if len(handles) == 0 {
		return nil, nil
	}
	var ids []string
	if err := s.db().WithContext(ctx).Raw(`SELECT DISTINCT plan_id FROM mod_ai_hub_subscriptions `+
		`WHERE org_id = ? AND artifact_kind = ? AND artifact_handle IN ? ORDER BY plan_id`, orgID, kind, handles).
		Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("list the subscribed plans: %w", err)
	}
	return ids, nil
}

// get returns one subscription, with its key.
func (s *subscriptionService) get(ctx context.Context, orgID, id string) (subplanv1.Subscription, bool, error) {
	// A malformed id names no subscription.
	if !validID(id) {
		return subplanv1.Subscription{}, false, nil
	}
	var rows []subscriptionRow
	if err := s.db().WithContext(ctx).Raw(`SELECT `+subscriptionColumns+` FROM mod_ai_hub_subscriptions `+
		`WHERE org_id = ? AND id = ?`, orgID, id).Scan(&rows).Error; err != nil {
		return subplanv1.Subscription{}, false, fmt.Errorf("read subscription %s: %w", id, err)
	}
	if len(rows) == 0 {
		return subplanv1.Subscription{}, false, nil
	}
	sub, err := s.withToken(ctx, &rows[0])
	return sub, err == nil, err
}

func (s *subscriptionService) withToken(ctx context.Context, r *subscriptionRow) (subplanv1.Subscription, error) {
	token, err := s.secrets().Get(ctx, r.OrgID, tokenPath(r.ID))
	if err != nil {
		return subplanv1.Subscription{}, fmt.Errorf("read the key of subscription %s: %w", r.ID, err)
	}
	var planHandle string
	switch p, err := s.plans.getByID(ctx, r.OrgID, r.PlanID); {
	case errors.Is(err, errPlanNotFound):
	case err != nil:
		return subplanv1.Subscription{}, fmt.Errorf("read the plan of subscription %s: %w", r.ID, err)
	default:
		planHandle = p.Handle
	}
	return subplanv1.Subscription{
		ID: r.ID, ArtifactKind: r.ArtifactKind, ArtifactHandle: r.ArtifactHandle, PlanID: r.PlanID,
		PlanHandle: planHandle, SubscriberID: r.SubscriberID, Token: token, Status: r.Status,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}, nil
}

// countOnPlan counts the subscriptions on a plan, of every status, which keep it in use. The module provides it to
// the core, which keeps the plans, as subplanv1.Subscriptions.
func (s *subscriptionService) countOnPlan(ctx context.Context, tx *gorm.DB, orgID, planID string) (int, error) {
	db := tx
	if db == nil {
		db = s.db()
	}
	var n int64
	if err := db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM mod_ai_hub_subscriptions WHERE org_id = ? AND plan_id = ?`,
		orgID, planID).Scan(&n).Error; err != nil {
		return 0, fmt.Errorf("count subscriptions on plan %s: %w", planID, err)
	}
	return int(n), nil
}

// validID reports whether id is a UUID, as every subscription id is.
func validID(id string) bool { return uuid.Validate(id) == nil }
