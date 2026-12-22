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
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/audit"
	"github.com/wso2/agent-manager/acp/coreext"
	"github.com/wso2/agent-manager/acp/models"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/acp/pkg/dberr"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
	"github.com/wso2/agent-manager/acp/pkg/subscriptionplan"
)

// SubscriptionPlanRepository holds the plan rules: the subscription plans API, and the copies of a developer
// portal's plans the AI Hub module brings in (ApplyFromSource, DeprecateFromSource).
type SubscriptionPlanRepository interface {
	List(ctx context.Context, orgID string, opts models.SubscriptionPlanListOptions) ([]*models.SubscriptionPlan, int, error)
	// ListAll lists every plan of the organization, deprecated ones included, in List's order.
	ListAll(ctx context.Context, orgID string) ([]*models.SubscriptionPlan, error)
	Get(ctx context.Context, orgID, handle string) (*models.SubscriptionPlan, error)
	GetByID(ctx context.Context, orgID, id string) (*models.SubscriptionPlan, error)
	Usage(ctx context.Context, p *models.SubscriptionPlan) (models.SubscriptionPlanUsage, error)
	Create(ctx context.Context, orgID, actor string, p *models.SubscriptionPlan) (*models.SubscriptionPlan, error)
	Update(ctx context.Context, orgID, handle, actor string, u *models.SubscriptionPlanUpdate) (*models.SubscriptionPlan, error)
	Deprecate(ctx context.Context, orgID, handle, actor string) (*models.SubscriptionPlan, error)
	Delete(ctx context.Context, orgID, handle, actor string) (*models.SubscriptionPlan, error)
	ApplyFromSource(ctx context.Context, c SubscriptionPlanSourceChange) error
	DeprecateFromSource(ctx context.Context, orgID, origin, handle string, occurredAt time.Time) error
	DeleteFromSource(ctx context.Context, orgID, origin, handle string, occurredAt time.Time) error
	// EnsureOrg makes sure the organization exists, as the core's other write routes do before they write.
	EnsureOrg(ctx context.Context, orgID string) error
}

// planService implements SubscriptionPlanRepository: the plan rules with their SQL, which the plans API and the
// core's read API for modules (rt.Core()) share. It reads and writes only the plan tables; the counts of what
// uses a plan come from the modules that keep them, through their capabilities.
type planService struct {
	db *gorm.DB
	// subscriptions counts the subscriptions on a plan (subplanv1.Subscriptions, from the AI Hub); ok is false
	// while the AI Hub is off.
	subscriptions func() (subplanv1.SubscriptionCounter, bool)
	// publications counts the developer portal listings, drafts and published, that offer a plan
	// (subplanv1.Publications, from the AI Hub); ok is false while the AI Hub is off.
	publications func() (subplanv1.PublicationCounter, bool)
	// offers finds the AI Gateway's count of the MCP proxies that offer a plan (subplanv1.Offers); ok is false
	// while the gateway is off.
	offers func() (subplanv1.OfferCounter, bool)
	// offersInTx is the same count read in the caller's transaction (subplanv1.OffersInTx), for a deletion.
	offersInTx func() (subplanv1.OfferCounterInTx, bool)
	log        *slog.Logger
	now        func() time.Time
}

// NewSubscriptionPlanRepo returns the plan service over the core database. It finds the counts of what uses a
// plan through the capabilities of the modules that are on.
func NewSubscriptionPlanRepo(db *gorm.DB) SubscriptionPlanRepository {
	return &planService{
		db: db,
		subscriptions: func() (subplanv1.SubscriptionCounter, bool) {
			return coreext.Lookup[subplanv1.SubscriptionCounter](subplanv1.Subscriptions.ID())
		},
		publications: func() (subplanv1.PublicationCounter, bool) {
			return coreext.Lookup[subplanv1.PublicationCounter](subplanv1.Publications.ID())
		},
		offers: func() (subplanv1.OfferCounter, bool) {
			return coreext.Lookup[subplanv1.OfferCounter](subplanv1.Offers.ID())
		},
		offersInTx: func() (subplanv1.OfferCounterInTx, bool) {
			return coreext.Lookup[subplanv1.OfferCounterInTx](subplanv1.OffersInTx.ID())
		},
		log: slog.Default().With("component", "subscription-plans"),
		now: time.Now,
	}
}

type planRow struct {
	ID          string
	OrgID       string
	Handle      string
	DisplayName string
	Description *string
	Status      string
	ExpiryTime  *time.Time
	CreatedBy   *string
	UpdatedBy   *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// SourceChangedAt, Origin and DeprecatedAt, see models.SubscriptionPlan.
	SourceChangedAt *time.Time
	Origin          string
	DeprecatedAt    *time.Time
}

type conditionRow struct {
	PlanID        string
	ConditionID   string
	ConditionType string
	Params        []byte
}

const planColumns = `id, org_id, handle, display_name, description, status, expiry_time, created_by, updated_by, ` +
	`created_at, updated_at, source_changed_at, origin, deprecated_at`

// planOrder lists current plans before deprecated ones, each newest first.
const planOrder = "CASE WHEN deprecated_at IS NULL THEN 0 ELSE 1 END, created_at DESC, id DESC"

// searchClause matches the name or handle, case-insensitively, with LIKE wildcards in the search taken literally,
// as the other control planes' lists do. The database lowers both the stored values and the search, so they are
// lowered alike: SQLite's LOWER folds ASCII only, and a name is still found in the case it is stored in.
func searchClause(search string) (string, []any) {
	s := strings.TrimSpace(search)
	if s == "" {
		return "", nil
	}
	pattern := dbx.LikePattern(s)
	return ` AND (LOWER(display_name) LIKE LOWER(?) ` + dbx.LikeEscape + ` OR LOWER(handle) LIKE LOWER(?) ` + dbx.LikeEscape + `)`,
		[]any{pattern, pattern}
}

// listFilter is the condition, without WHERE, a list's plans meet.
func listFilter(orgID string, opts models.SubscriptionPlanListOptions) (string, []any) {
	where := `org_id = ?`
	args := []any{orgID}
	clause, searchArgs := searchClause(opts.Search)
	where += clause
	args = append(args, searchArgs...)
	if opts.Status != "" {
		where += ` AND status = ?`
		args = append(args, opts.Status)
	}
	return where, args
}

// list returns a page of the organization's plans, current ones first and then deprecated ones, each newest
// first, and the number of plans that match. The order is in the query, so every page follows it. The plans
// and their conditions are read in one snapshot (read), so a plan never pairs one version's fields with
// another's conditions.
func (s *planService) List(ctx context.Context, orgID string, opts models.SubscriptionPlanListOptions) ([]*models.SubscriptionPlan, int, error) {
	var out []*models.SubscriptionPlan
	var total int64
	err := s.read(ctx, func(tx *gorm.DB) error {
		where, args := listFilter(orgID, opts)
		if err := tx.Raw(`SELECT COUNT(*) FROM subscription_plans WHERE `+where, args...).Scan(&total).Error; err != nil {
			return fmt.Errorf("count plans: %w", err)
		}
		var rows []planRow
		if err := tx.Table("subscription_plans").Select(planColumns).Where(where, args...).
			Order(planOrder).
			Limit(opts.Limit).Offset(opts.Offset).Scan(&rows).Error; err != nil {
			return fmt.Errorf("list plans: %w", err)
		}
		var err error
		out, err = s.withConditions(tx, orgID, rows)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return out, int(total), nil
}

// read runs fn in a read-only transaction that sees one snapshot.
func (s *planService) read(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return dbx.ReadSnapshot(s.db.WithContext(ctx), fn)
}

// lockPlan holds the plan's row until the transaction ends, so two changes of one plan run one after the
// other and the second reads what the first wrote. A plan that doesn't exist locks nothing; the read that
// follows reports it.
func lockPlan(tx *gorm.DB, orgID, handle string) error {
	err := dbx.LockRow(tx, "subscription_plans", "id", "org_id = ? AND handle = ?", orgID, handle)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("lock plan %s: %w", handle, err)
	}
	return nil
}

func (s *planService) Get(ctx context.Context, orgID, handle string) (*models.SubscriptionPlan, error) {
	var p *models.SubscriptionPlan
	err := s.read(ctx, func(tx *gorm.DB) error {
		var err error
		p, err = s.getTx(tx, orgID, handle)
		return err
	})
	return p, err
}

// getByID reads a plan by its ID.
func (s *planService) GetByID(ctx context.Context, orgID, id string) (*models.SubscriptionPlan, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, subscriptionplan.ErrNotFound
	}
	var p *models.SubscriptionPlan
	err := s.read(ctx, func(tx *gorm.DB) error {
		var rows []planRow
		if err := tx.Raw(`SELECT `+planColumns+` FROM subscription_plans WHERE org_id = ? AND id = ?`,
			orgID, id).Scan(&rows).Error; err != nil {
			return fmt.Errorf("get plan %s: %w", id, err)
		}
		if len(rows) == 0 {
			return subscriptionplan.ErrNotFound
		}
		plans, err := s.withConditions(tx, orgID, rows)
		if err != nil {
			return err
		}
		p = plans[0]
		return nil
	})
	return p, err
}

// lockPlanTx locks a plan's row in tx, by its handle, or by its id when byID, and reads it there
// (subscriptionplan.ErrNotFound when there is none). A plan locked by id is the plan with that id, never another
// with its handle.
func lockPlanTx(tx *gorm.DB, repo SubscriptionPlanRepository, orgID, key string, byID bool) (*models.SubscriptionPlan, error) {
	s, ok := repo.(*planService)
	if !ok {
		return nil, errors.New("subscription plans: no plan service to lock with")
	}
	column := "handle"
	if byID {
		if _, err := uuid.Parse(key); err != nil {
			return nil, subscriptionplan.ErrNotFound
		}
		column = "id"
	}
	if err := dbx.LockRow(tx, "subscription_plans", "id", "org_id = ? AND "+column+" = ?", orgID, key); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, subscriptionplan.ErrNotFound
		}
		return nil, fmt.Errorf("lock plan %s: %w", key, err)
	}
	if !byID {
		return s.getTx(tx, orgID, key)
	}
	var rows []planRow
	if err := tx.Raw(`SELECT `+planColumns+` FROM subscription_plans WHERE org_id = ? AND id = ?`,
		orgID, key).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("get plan %s: %w", key, err)
	}
	if len(rows) == 0 {
		return nil, subscriptionplan.ErrNotFound
	}
	plans, err := s.withConditions(tx, orgID, rows)
	if err != nil {
		return nil, err
	}
	return plans[0], nil
}

func (s *planService) getTx(tx *gorm.DB, orgID, handle string) (*models.SubscriptionPlan, error) {
	var rows []planRow
	if err := tx.Raw(`SELECT `+planColumns+` FROM subscription_plans WHERE org_id = ? AND handle = ?`,
		orgID, handle).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("get plan %s: %w", handle, err)
	}
	if len(rows) == 0 {
		return nil, subscriptionplan.ErrNotFound
	}
	plans, err := s.withConditions(tx, orgID, rows)
	if err != nil {
		return nil, err
	}
	return plans[0], nil
}

// conditionBatch is how many plans' conditions one query reads: PostgreSQL takes at most 65,535 bind
// parameters, and ListAll reads every plan of an organization.
const conditionBatch = 1000

// withConditions reads the plans' conditions, a batch of plans per query, in the caller's transaction. Stored params are normalized again, because
// PostgreSQL's JSONB reorders keys and adds spaces: without this, equal conditions would compare as different.
// A stored condition that no longer validates is kept as it is.
func (s *planService) withConditions(tx *gorm.DB, orgID string, rows []planRow) ([]*models.SubscriptionPlan, error) {
	out := make([]*models.SubscriptionPlan, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	var conds []conditionRow
	for batch := range slices.Chunk(ids, conditionBatch) {
		var part []conditionRow
		if err := tx.Raw(`SELECT plan_id, condition_id, condition_type, params FROM subscription_plan_conditions `+
			`WHERE org_id = ? AND plan_id IN ? ORDER BY plan_id, sort_order`, orgID, batch).Scan(&part).Error; err != nil {
			return nil, fmt.Errorf("get conditions of plans: %w", err)
		}
		conds = append(conds, part...)
	}
	byPlan := map[string][]subscriptionplan.Condition{}
	for _, c := range conds {
		byPlan[c.PlanID] = append(byPlan[c.PlanID], subscriptionplan.Condition{ID: c.ConditionID, Type: c.ConditionType, Params: c.Params})
	}
	for _, r := range rows {
		out = append(out, s.planFrom(r, byPlan[r.ID]))
	}
	return out, nil
}

// planFrom builds a plan from its row and its stored conditions.
func (s *planService) planFrom(r planRow, raw []subscriptionplan.Condition) *models.SubscriptionPlan {
	p := &models.SubscriptionPlan{
		UUID: r.ID, OrgID: r.OrgID, Handle: r.Handle, Name: r.DisplayName, Description: "", Status: r.Status,
		ExpiryTime: nil, Conditions: []subscriptionplan.Condition{}, CreatedBy: "", UpdatedBy: "",
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(), SourceChangedAt: nil,
		Origin: r.Origin, DeprecatedAt: nil,
	}
	if r.DeprecatedAt != nil {
		t := r.DeprecatedAt.UTC()
		p.DeprecatedAt = &t
	}
	if r.Description != nil {
		p.Description = *r.Description
	}
	if r.ExpiryTime != nil {
		t := r.ExpiryTime.UTC()
		p.ExpiryTime = &t
	}
	if r.CreatedBy != nil {
		p.CreatedBy = *r.CreatedBy
	}
	if r.UpdatedBy != nil {
		p.UpdatedBy = *r.UpdatedBy
	}
	if r.SourceChangedAt != nil {
		t := r.SourceChangedAt.UTC()
		p.SourceChangedAt = &t
	}
	if len(raw) == 0 {
		return p
	}
	if normalized, err := subscriptionplan.NormalizeConditions(raw); err == nil {
		p.Conditions = normalized
	} else {
		s.log.Warn("subscription plan has stored conditions that no longer validate", "orgId", r.OrgID,
			"plan", r.Handle, "error", err)
		p.Conditions = raw
	}
	return p
}

// create stores a new plan. The handler has checked the id, name and status.
func (s *planService) Create(ctx context.Context, orgID, actor string, p *models.SubscriptionPlan) (*models.SubscriptionPlan, error) {
	if p.Status == "" {
		p.Status = subscriptionplan.StatusActive
	}
	if p.Origin == "" {
		p.Origin = subscriptionplan.OriginControlPlane
	}
	if err := subscriptionplan.CheckDescription(p.Description); err != nil {
		return nil, err
	}
	conditions, err := subscriptionplan.NormalizeConditions(p.Conditions)
	if err != nil {
		return nil, err
	}
	p.Conditions = conditions
	id, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("new plan id: %w", err)
	}
	now := s.now().UTC()
	createdAt := now
	if !p.CreatedAt.IsZero() {
		// A plan copied in by webhook is dated when it was made at its source (upsertFromWebhook).
		createdAt = p.CreatedAt.UTC()
	}
	var created *models.SubscriptionPlan
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Only a taken handle is a conflict; any other error is returned as it is. The insert runs in a
		// savepoint, since a failed statement aborts the transaction on PostgreSQL.
		err := tx.Transaction(func(sp *gorm.DB) error {
			return sp.Exec(`INSERT INTO subscription_plans (`+planColumns+`) `+
				`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id.String(), orgID, p.Handle, p.Name, nullable(p.Description), p.Status, p.ExpiryTime,
				nullable(actor), nullable(actor), createdAt, now, p.SourceChangedAt, p.Origin, nil).Error
		})
		if dberr.IsDuplicateKey(err) {
			return subscriptionplan.ErrExists
		}
		if err != nil {
			return fmt.Errorf("insert plan %s: %w", p.Handle, err)
		}
		if err := insertConditions(tx, orgID, id.String(), p.Conditions); err != nil {
			return err
		}
		if created, err = s.getTx(tx, orgID, p.Handle); err != nil {
			return err
		}
		return emitPlan(ctx, tx, modkit.EventSubscriptionPlanCreated, created)
	})
	if err != nil {
		return nil, err
	}
	s.log.InfoContext(ctx, "subscription plan created", "orgId", orgID, "plan", created.Handle, "planId", created.UUID,
		"conditions", len(created.Conditions), "status", created.Status, "origin", created.Origin, "actor", actor)
	return created, nil
}

// update changes a plan. The name, conditions and expiry can change only while no subscription uses the plan and
// no developer portal listing (a draft or a published one) offers it; the description and status can always change. A deprecated plan can't change (subscriptionplan.ErrDeprecated).
func (s *planService) Update(ctx context.Context, orgID, handle, actor string, u *models.SubscriptionPlanUpdate) (*models.SubscriptionPlan, error) {
	if err := s.askModulesToLock(ctx, orgID, handle, u); err != nil {
		return nil, err
	}
	var updated *models.SubscriptionPlan
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockPlan(tx, orgID, handle); err != nil {
			return err
		}
		existing, err := s.getTx(tx, orgID, handle)
		if err != nil {
			return err
		}
		if existing.Deprecated() {
			return subscriptionplan.ErrDeprecated
		}
		if at := u.SourceChangedAt; at != nil {
			if existing.SourceChangedAt != nil && at.Before(*existing.SourceChangedAt) {
				return subscriptionplan.ErrStaleEvent
			}
			existing.SourceChangedAt = at
		}
		conditions, err := updatedConditions(existing, u)
		if err != nil {
			return err
		}
		if !u.FromSource && changesLockedValues(existing, u, conditions) {
			// Subscriptions and listings lock a plan, counted under its lock: a draft that starts to offer the
			// plan takes the same lock. An MCP proxy offering it doesn't, so the gateway isn't asked.
			subs, err := s.countSubscriptions(ctx, tx, orgID, existing.UUID)
			if err != nil {
				return err
			}
			if subs > 0 {
				return subscriptionplan.EditInUse(existing.Name)
			}
			listings, err := s.countListings(ctx, tx, orgID, existing.UUID)
			if err != nil {
				return err
			}
			if listings > 0 {
				return subscriptionplan.EditListed(existing.Name)
			}
		}
		if u.Name != nil {
			name := strings.TrimSpace(*u.Name)
			if name == "" {
				return subscriptionplan.Invalid("name is required")
			}
			existing.Name = name
		}
		if u.Description != nil {
			existing.Description = strings.TrimSpace(*u.Description)
			if err := subscriptionplan.CheckDescription(existing.Description); err != nil {
				return err
			}
		}
		if u.ExpiryTime != nil {
			t := u.ExpiryTime.UTC()
			existing.ExpiryTime = &t
		} else if u.ClearExpiryTime {
			existing.ExpiryTime = nil
		}
		if u.Status != nil {
			switch *u.Status {
			case subscriptionplan.StatusActive, subscriptionplan.StatusInactive:
				existing.Status = *u.Status
			default:
				return subscriptionplan.Invalid("invalid status: %s", *u.Status)
			}
		}
		now := s.now().UTC()
		if err := tx.Exec(`UPDATE subscription_plans SET display_name = ?, `+
			`description = ?, status = ?, expiry_time = ?, updated_by = ?, updated_at = ?, source_changed_at = ? `+
			`WHERE org_id = ? AND id = ?`,
			existing.Name, nullable(existing.Description), existing.Status, existing.ExpiryTime,
			nullable(actor), now, existing.SourceChangedAt, orgID, existing.UUID).Error; err != nil {
			return fmt.Errorf("update plan %s: %w", handle, err)
		}
		if !subscriptionplan.SameConditions(existing.Conditions, conditions) {
			if err := tx.Exec(`DELETE FROM subscription_plan_conditions WHERE org_id = ? AND plan_id = ?`,
				orgID, existing.UUID).Error; err != nil {
				return fmt.Errorf("replace conditions of plan %s: %w", handle, err)
			}
			if err := insertConditions(tx, orgID, existing.UUID, conditions); err != nil {
				return err
			}
		}
		if updated, err = s.getTx(tx, orgID, handle); err != nil {
			return err
		}
		return emitPlan(ctx, tx, modkit.EventSubscriptionPlanUpdated, updated)
	})
	if err != nil {
		return nil, err
	}
	s.log.InfoContext(ctx, "subscription plan updated", "orgId", orgID, "plan", handle, "planId", updated.UUID,
		"status", updated.Status, "actor", actor)
	return updated, nil
}

// deprecate marks a plan deprecated. It stays, for the subscriptions on it, and gateways still get it; but it
// can't be changed, offered or subscribed to again. Deprecating a deprecated plan changes nothing.
func (s *planService) Deprecate(ctx context.Context, orgID, handle, actor string) (*models.SubscriptionPlan, error) {
	return s.deprecateAt(ctx, orgID, handle, actor, nil)
}

// deprecateAt deprecates a plan; at, when set, is when its source deprecated it, by the source's clock. A
// deprecation from the source older than the plan's last change there is out of date: the plan is left as it is.
// That is checked under the plan's lock, so a change that lands meanwhile is never undone.
func (s *planService) deprecateAt(ctx context.Context, orgID, handle, actor string, at *time.Time) (*models.SubscriptionPlan, error) {
	return s.deprecatePlan(ctx, orgID, handle, "", actor, at)
}

// deprecatePlan is deprecateAt, for the plan with the id planUUID only when it is set: a plan with the handle made
// again since is not found (subscriptionplan.ErrNotFound).
func (s *planService) deprecatePlan(ctx context.Context, orgID, handle, planUUID, actor string, at *time.Time) (*models.SubscriptionPlan, error) {
	var deprecated *models.SubscriptionPlan
	changed, stale := false, false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockPlan(tx, orgID, handle); err != nil {
			return err
		}
		existing, err := s.getTx(tx, orgID, handle)
		if err != nil {
			return err
		}
		if planUUID != "" && existing.UUID != planUUID {
			return subscriptionplan.ErrNotFound
		}
		if existing.Deprecated() {
			deprecated = existing
			return nil
		}
		if at != nil && (existing.CreatedAt.After(*at) ||
			(existing.SourceChangedAt != nil && at.Before(*existing.SourceChangedAt))) {
			// A plan created after its source deprecated or deleted it is a newer plan with the handle, and one
			// changed at its source since is out of date: both are left as they are.
			deprecated, stale = existing, true
			return nil
		}
		now := s.now().UTC()
		when, sourceChangedAt := now, existing.SourceChangedAt
		if at != nil {
			when, sourceChangedAt = at.UTC(), at
		}
		if err := tx.Exec(`UPDATE subscription_plans SET deprecated_at = ?, updated_by = ?, updated_at = ?, `+
			`source_changed_at = ? WHERE org_id = ? AND id = ?`,
			when, nullable(actor), now, sourceChangedAt, orgID, existing.UUID).Error; err != nil {
			return fmt.Errorf("deprecate plan %s: %w", handle, err)
		}
		if deprecated, err = s.getTx(tx, orgID, handle); err != nil {
			return err
		}
		changed = true
		return emitPlan(ctx, tx, modkit.EventSubscriptionPlanUpdated, deprecated)
	})
	// Fail-open: deprecating a plan issues no credential, and nothing is removed.
	if changed || err != nil {
		opts := []audit.Option{
			audit.Org(orgID), audit.ResourceNamed(audit.ResourceSubscriptionPlan, handle, handle),
			audit.Detail("planHandle", handle), audit.Result(err),
		}
		if deprecated != nil {
			opts = append(opts, audit.Detail("origin", deprecated.Origin))
		}
		audit.Record(ctx, audit.ActionSubscriptionPlanDeprecate, opts...)
	}
	if err != nil {
		return nil, err
	}
	if stale {
		s.log.InfoContext(ctx, "ignoring an out-of-date deprecation of a subscription plan from its source",
			"orgId", orgID, "plan", handle)
	}
	if changed {
		s.log.InfoContext(ctx, "subscription plan deprecated", "orgId", orgID, "plan", handle, "planId", deprecated.UUID,
			"actor", actor)
	}
	return deprecated, nil
}

// Delete deletes a plan, only while nothing uses it: no MCP proxy offers it, no developer portal listing (draft or
// published) offers it and it has no subscriptions, all counted under the plan's lock (subscriptionplan.DeleteInUse otherwise, or while a count is unavailable; deprecate
// such a plan instead). The deletion is raised as
// subscription_plan.deleted, so the AI Gateway tells the organization's gateways.
//
// It returns the plan as it was when it was deleted.
func (s *planService) Delete(ctx context.Context, orgID, handle, actor string) (*models.SubscriptionPlan, error) {
	existing, err := s.Get(ctx, orgID, handle)
	if err != nil {
		return nil, err
	}
	deleted, _, err := s.deleteUnused(ctx, orgID, handle, actor, existing.UUID, nil)
	if err != nil {
		return nil, err
	}
	if deleted == nil {
		// A concurrent delete removed it first.
		return nil, subscriptionplan.ErrNotFound
	}
	return deleted, nil
}

// deleteUnused deletes a plan under its lock, only when it is known that nothing uses it: the subscriptions on it,
// and the listings and MCP proxies that offer it are counted inside the lock, so a subscription or an offer that takes the
// plan's lock (rt.Core().LockSubscriptionPlan) either lands before the count or finds the plan gone. A count that
// is unavailable (its module off) or fails refuses the delete (subscriptionplan.DeleteInUse or the error).
//
// planUUID is the plan the caller read: a plan with its handle made again since is left as it is. at, when set,
// is when its source deleted it: a plan created after it, or changed at its source after it, is left as it is.
// It returns the plan as it was when it was deleted, read under the lock, or nil when it left the plan; stale
// reports an out-of-date deletion from the source.
func (s *planService) deleteUnused(ctx context.Context, orgID, handle, actor, planUUID string, at *time.Time) (deleted *models.SubscriptionPlan, stale bool, err error) {
	var existing *models.SubscriptionPlan
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockPlan(tx, orgID, handle); err != nil {
			return err
		}
		var err error
		if existing, err = s.getTx(tx, orgID, handle); err != nil {
			return err
		}
		if existing.UUID != planUUID {
			existing = nil
			return subscriptionplan.ErrNotFound
		}
		if at != nil && (existing.CreatedAt.After(*at) ||
			(existing.SourceChangedAt != nil && at.Before(*existing.SourceChangedAt))) {
			stale = true
			return nil
		}
		if err := s.checkUnusedTx(ctx, tx, existing); err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM subscription_plans WHERE org_id = ? AND id = ?`, orgID, existing.UUID).Error; err != nil {
			return fmt.Errorf("delete plan %s: %w", handle, err)
		}
		deleted = existing
		return emitPlan(ctx, tx, modkit.EventSubscriptionPlanDeleted, existing)
	})
	if deleted != nil || (err != nil && !errors.Is(err, subscriptionplan.ErrNotFound)) {
		opts := []audit.Option{
			audit.Org(orgID), audit.ResourceNamed(audit.ResourceSubscriptionPlan, handle, handle),
			audit.Detail("planHandle", handle), audit.Result(err),
		}
		if existing != nil {
			opts = append(opts, audit.Detail("origin", existing.Origin))
		}
		audit.Record(ctx, audit.ActionSubscriptionPlanDelete, opts...)
	}
	if err != nil {
		return nil, false, err
	}
	if deleted != nil {
		s.log.InfoContext(ctx, "subscription plan deleted", "orgId", orgID, "plan", handle, "planId", deleted.UUID,
			"actor", actor)
	}
	return deleted, stale, nil
}

// checkUnusedTx refuses (subscriptionplan.DeleteInUse) a plan with subscriptions, offered by a developer portal
// listing (a draft or a published one) or offered by an MCP proxy, counted in tx; a count whose module is off can't
// show the plan unused, so it refuses too, and a count that fails is the error.
func (s *planService) checkUnusedTx(ctx context.Context, tx *gorm.DB, p *models.SubscriptionPlan) error {
	var subs subplanv1.SubscriptionCounter
	if s.subscriptions != nil {
		subs, _ = s.subscriptions()
	}
	var pubs subplanv1.PublicationCounter
	if s.publications != nil {
		pubs, _ = s.publications()
	}
	var offers subplanv1.OfferCounterInTx
	if s.offersInTx != nil {
		offers, _ = s.offersInTx()
	}
	if offers == nil && s.offers != nil {
		// A gateway that counts only on its own: every write that adds an offer locks the plan first, so a
		// count made once the lock is held still sees every offer committed before it.
		if plain, ok := s.offers(); ok && plain != nil {
			offers = func(ctx context.Context, _ *gorm.DB, orgID, handle string) (int, error) {
				return plain(ctx, orgID, handle)
			}
		}
	}
	if subs == nil || pubs == nil || offers == nil {
		return subscriptionplan.DeleteUnverifiable(p.Name)
	}
	n, err := subs(ctx, tx, p.OrgID, p.UUID)
	if err != nil {
		return fmt.Errorf("count subscriptions on plan %s: %w", p.Handle, err)
	}
	if n > 0 {
		return subscriptionplan.DeleteInUse(p.Name)
	}
	if n, err = pubs(ctx, tx, p.OrgID, p.UUID); err != nil {
		return fmt.Errorf("count the developer portal listings offering plan %s: %w", p.Handle, err)
	}
	if n > 0 {
		return subscriptionplan.DeleteInUse(p.Name)
	}
	if n, err = offers(ctx, tx, p.OrgID, p.Handle); err != nil {
		return fmt.Errorf("count the MCP proxies offering plan %s: %w", p.Handle, err)
	}
	if n > 0 {
		return subscriptionplan.DeleteInUse(p.Name)
	}
	return nil
}

// resourceSubscriptionPlan names the plan's events' operation. Plans take no delete hooks: a plan is deleted only
// while nothing uses it.
const resourceSubscriptionPlan = "subscription_plan"

// emitPlan raises a plan event in tx, carrying the plan as the core's read API gives it to modules.
func emitPlan(ctx context.Context, tx *gorm.DB, eventType string, p *models.SubscriptionPlan) error {
	data, err := json.Marshal(SubscriptionPlanObject(p))
	if err != nil {
		return err
	}
	return coreext.Begin(ctx, resourceSubscriptionPlan).Emit(ctx, tx,
		modkit.Event{Type: eventType, OrgID: p.OrgID, Subject: p.Handle, Data: data})
}

// SubscriptionPlanObject is the plan as the core's read API (modkit.CoreAPI) gives it to modules.
func SubscriptionPlanObject(p *models.SubscriptionPlan) modkit.SubscriptionPlan {
	conditions := make([]modkit.SubscriptionPlanCondition, 0, len(p.Conditions))
	for _, c := range p.Conditions {
		conditions = append(conditions, modkit.SubscriptionPlanCondition{ID: c.ID, Type: c.Type, Params: c.Params})
	}
	return modkit.SubscriptionPlan{
		ID: p.UUID, Handle: p.Handle, DisplayName: p.Name, Description: p.Description, Status: p.Status,
		ExpiryTime: p.ExpiryTime, Conditions: conditions, Origin: p.Origin, SourceChangedAt: p.SourceChangedAt,
		DeprecatedAt: p.DeprecatedAt, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

// changesLockedValues reports whether the update changes the name, conditions or expiry, which a plan in use keeps. Values
// are compared, not which fields were sent; names ignore surrounding spaces.
func changesLockedValues(existing *models.SubscriptionPlan, u *models.SubscriptionPlanUpdate, conditions []subscriptionplan.Condition) bool {
	if u.Name != nil && strings.TrimSpace(*u.Name) != strings.TrimSpace(existing.Name) {
		return true
	}
	if changesExpiry(existing.ExpiryTime, u) {
		return true
	}
	return !subscriptionplan.SameConditions(existing.Conditions, conditions)
}

// changesExpiry reports whether the update sets an expiry other than the plan's, or clears one it has. Times are
// compared to the second, so an expiry read back and sent unchanged is not a change.
func changesExpiry(current *time.Time, u *models.SubscriptionPlanUpdate) bool {
	switch {
	case u.ExpiryTime != nil:
		return current == nil || !current.Truncate(time.Second).Equal(u.ExpiryTime.Truncate(time.Second))
	case u.ClearExpiryTime:
		return current != nil
	default:
		return false
	}
}

// updatedConditions returns the plan's conditions after the update, normalized.
func updatedConditions(existing *models.SubscriptionPlan, u *models.SubscriptionPlanUpdate) ([]subscriptionplan.Condition, error) {
	switch {
	case u.Conditions != nil:
		return subscriptionplan.NormalizeConditions(*u.Conditions)
	case u.RequestLimit != nil:
		return subscriptionplan.NormalizeConditions(withRequestLimit(existing.Conditions, u.RequestLimit))
	case u.ClearLimit:
		return subscriptionplan.NormalizeConditions(withRequestLimit(existing.Conditions, nil))
	default:
		return existing.Conditions, nil
	}
}

// withRequestLimit replaces the request-count condition with requestLimit, or removes it when nil, and keeps the
// other conditions. Used when a client sends the old "limits" field.
func withRequestLimit(conditions []subscriptionplan.Condition, requestLimit *subscriptionplan.Condition) []subscriptionplan.Condition {
	out := make([]subscriptionplan.Condition, 0, len(conditions)+1)
	replaced := false
	for _, c := range conditions {
		if c.Type != subscriptionplan.ConditionTypeRequestCount {
			out = append(out, c)
			continue
		}
		if requestLimit != nil && !replaced {
			out = append(out, *requestLimit)
			replaced = true
		}
	}
	if requestLimit != nil && !replaced {
		out = append([]subscriptionplan.Condition{*requestLimit}, out...)
	}
	return out
}

func insertConditions(tx *gorm.DB, orgID, planID string, conditions []subscriptionplan.Condition) error {
	for i, c := range conditions {
		if err := tx.Exec(`INSERT INTO subscription_plan_conditions (org_id, plan_id, condition_id, condition_type, `+
			`params, sort_order) VALUES (?, ?, ?, ?, ?, ?)`, orgID, planID, c.ID, c.Type, []byte(c.Params), i).Error; err != nil {
			return fmt.Errorf("insert condition %s: %w", c.ID, err)
		}
	}
	return nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Usage counts what uses a plan: the subscriptions on it and the developer portal listings that offer it, with the
// AI Hub's counters, and the MCP proxies that offer it, with the AI Gateway's counter (without the gateway, nothing
// offers plans). The offers are only shown, so a count that fails is logged and shown as none.
func (s *planService) Usage(ctx context.Context, p *models.SubscriptionPlan) (models.SubscriptionPlanUsage, error) {
	orgID, handle := p.OrgID, p.Handle
	subs, err := s.countSubscriptions(ctx, nil, orgID, p.UUID)
	if err != nil {
		return models.SubscriptionPlanUsage{}, err
	}
	listings, err := s.countListings(ctx, nil, orgID, p.UUID)
	if err != nil {
		return models.SubscriptionPlanUsage{}, err
	}
	var count subplanv1.OfferCounter
	if s.offers != nil {
		count, _ = s.offers()
	}
	if count == nil {
		return models.SubscriptionPlanUsage{Subscriptions: subs, Listings: listings}, nil
	}
	n, err := count(ctx, orgID, handle)
	if err != nil {
		s.log.Warn("could not count the MCP proxies offering a subscription plan", "orgId", orgID, "plan", handle,
			"error", err)
		return models.SubscriptionPlanUsage{Subscriptions: subs, Listings: listings}, nil
	}
	return models.SubscriptionPlanUsage{MCPProxies: n, Subscriptions: subs, Listings: listings}, nil
}

// askModulesToLock asks the modules whether an update may change what the plan's subscribers get, while no module
// that is on counts its subscriptions (subplanv1.Subscriptions): a module that is off keeps its subscriptions, and
// its hook (modkit.ResourceSubscriptionPlan) refuses while any are on the plan. It runs before the update's
// transaction, as a hook reads through its own connection; while the module is off no subscription can be added
// in between. A plan that is deprecated, or an update that changes nothing locked, is left to the update.
func (s *planService) askModulesToLock(ctx context.Context, orgID, handle string, u *models.SubscriptionPlanUpdate) error {
	if u.FromSource || s.counterAvailable() {
		return nil
	}
	var existing *models.SubscriptionPlan
	var conditions []subscriptionplan.Condition
	err := s.read(ctx, func(tx *gorm.DB) error {
		var err error
		if existing, err = s.getTx(tx, orgID, handle); err != nil {
			return err
		}
		conditions, err = updatedConditions(existing, u)
		return err
	})
	if err != nil {
		return err
	}
	if existing.Deprecated() || !changesLockedValues(existing, u, conditions) {
		return nil
	}
	err = coreext.Begin(ctx, resourceSubscriptionPlan).Run(ctx, nil, modkit.Validate, modkit.HookRequest{
		Action: modkit.ActionUpdate, OrgID: orgID, ID: existing.UUID,
		Object: map[string]any{"handle": existing.Handle, "name": existing.Name},
	})
	var refused *modkit.Error
	if errors.As(err, &refused) && refused.Status == http.StatusConflict {
		if refused.Message != "" {
			return subscriptionplan.EditRefused(refused.Message)
		}
		return subscriptionplan.EditInUse(existing.Name)
	}
	return err
}

// counterAvailable reports whether a module that is on counts the subscriptions on a plan.
func (s *planService) counterAvailable() bool {
	if s.subscriptions == nil {
		return false
	}
	count, _ := s.subscriptions()
	return count != nil
}

// countSubscriptions counts the subscriptions on a plan, which keep it in use. The AI Hub keeps subscriptions; while
// it is off none are counted here, and its hook guards updates instead (askModulesToLock).
func (s *planService) countSubscriptions(ctx context.Context, tx *gorm.DB, orgID, planID string) (int, error) {
	var count subplanv1.SubscriptionCounter
	if s.subscriptions != nil {
		count, _ = s.subscriptions()
	}
	if count == nil {
		return 0, nil
	}
	n, err := count(ctx, tx, orgID, planID)
	if err != nil {
		return 0, fmt.Errorf("count subscriptions on plan %s: %w", planID, err)
	}
	return n, nil
}

// countListings counts the developer portal listings, drafts and published, that offer a plan, which keep it in use.
// The AI Hub keeps the listings; while it is off none are counted here, and its hook guards updates instead
// (askModulesToLock).
func (s *planService) countListings(ctx context.Context, tx *gorm.DB, orgID, planID string) (int, error) {
	var count subplanv1.PublicationCounter
	if s.publications != nil {
		count, _ = s.publications()
	}
	if count == nil {
		return 0, nil
	}
	n, err := count(ctx, tx, orgID, planID)
	if err != nil {
		return 0, fmt.Errorf("count the developer portal listings offering plan %s: %w", planID, err)
	}
	return n, nil
}

// EnsureOrg makes sure the organization exists, with its default environment.
func (s *planService) EnsureOrg(ctx context.Context, orgID string) error {
	_, err := EnsureOrg(ctx, s.db, orgID)
	return err
}

// ListAll lists every plan of the organization, deprecated ones included, in List's order and from one
// snapshot, so a plan changed meanwhile is neither repeated nor missed.
func (s *planService) ListAll(ctx context.Context, orgID string) ([]*models.SubscriptionPlan, error) {
	var out []*models.SubscriptionPlan
	err := s.read(ctx, func(tx *gorm.DB) error {
		where, args := listFilter(orgID, models.SubscriptionPlanListOptions{})
		var rows []planRow
		if err := tx.Table("subscription_plans").Select(planColumns).Where(where, args...).Order(planOrder).
			Scan(&rows).Error; err != nil {
			return fmt.Errorf("list plans: %w", err)
		}
		var err error
		out, err = s.withConditions(tx, orgID, rows)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
