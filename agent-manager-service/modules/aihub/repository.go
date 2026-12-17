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
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// The queries below run unchanged on every supported database (schema rule
// 10): rows are locked by updating them first (dbx.LockRow), versions are
// compared in Go after the lock, and duplicate keys are recognised by dberr.

const (
	portalsTable      = "mod_ai_hub_portals"
	publicationsTable = "mod_ai_hub_publications"
)

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

// PortalRepository persists an organization's API portal registrations.
//
//go:generate moq -rm -fmt goimports -skip-ensure -out portal_repository_mock_test.go . PortalRepository:PortalRepositoryMock
type PortalRepository interface {
	// Create inserts a portal and runs also in the same transaction (to store its
	// shared key); ErrPortalHandleTaken when the handle is taken, ErrPortalURLTaken
	// when the organization already has the portal at that URL. It sets the timestamps.
	Create(ctx context.Context, p *Portal, also TxStep) error
	// GetByHandle returns gorm.ErrRecordNotFound when the organization has no such portal.
	GetByHandle(ctx context.Context, orgID, handle string) (*Portal, error)
	// List returns one page of the organization's portals that match q, and how many match in all.
	List(ctx context.Context, orgID string, q PortalListQuery) ([]Portal, int64, error)
	// GetByURL returns gorm.ErrRecordNotFound when no portal of the organization has that URL.
	GetByURL(ctx context.Context, orgID, url string) (*Portal, error)
	// Update saves p if it was not changed since it was read at readAt: otherwise
	// httpx.ErrConflict, or gorm.ErrRecordNotFound when it is gone; ErrPortalURLTaken
	// when another registration has the new URL. It sets p.UpdatedAt. also runs in the same transaction, after the row is saved.
	Update(ctx context.Context, p *Portal, readAt time.Time, also TxStep) error
	// UpdateStatus sets a portal's status; gorm.ErrRecordNotFound when it is gone.
	UpdateStatus(ctx context.Context, orgID string, id uuid.UUID, status string) error
	// Delete removes a portal with every draft and listing record made for it (as
	// Platform API: the portal is not called, so its listings stay there). also runs
	// in the same transaction once the row is gone (to remove its shared key). It
	// reports false when there was nothing to delete.
	Delete(ctx context.Context, orgID string, id uuid.UUID, also TxStep) (bool, error)
}

// TxStep is extra work done inside a repository write's transaction, such as
// writing a secret with Secrets().In(tx); nil does nothing.
type TxStep func(tx *gorm.DB) error

func (s TxStep) run(tx *gorm.DB) error {
	if s == nil {
		return nil
	}
	return s(tx)
}

type portalRepository struct{ db *gorm.DB }

// NewPortalRepository creates a PortalRepository.
func NewPortalRepository(db *gorm.DB) PortalRepository { return &portalRepository{db: db} }

func (r *portalRepository) Create(ctx context.Context, p *Portal, also TxStep) error {
	now := dbx.Now()
	if p.ID == uuid.Nil {
		p.ID = newID()
	}
	p.CreatedAt, p.UpdatedAt = now, now
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			return err
		}
		return also.run(tx)
	})
	if dberr.IsDuplicateKey(err) {
		return r.whichTaken(ctx, p)
	}
	return err
}

// whichTaken says which unique key a refused insert hit: the handle, or the
// portal URL (one registration per portal per organization).
func (r *portalRepository) whichTaken(ctx context.Context, p *Portal) error {
	var n int64
	if err := r.db.WithContext(ctx).Model(&Portal{}).Where("org_id = ? AND handle = ?", p.OrgID, p.Handle).
		Count(&n).Error; err != nil {
		return fmt.Errorf("failed to check which API portal key is taken: %w", err)
	}
	if n == 0 {
		return ErrPortalURLTaken
	}
	return ErrPortalHandleTaken
}

func (r *portalRepository) GetByHandle(ctx context.Context, orgID, handle string) (*Portal, error) {
	var p Portal
	if err := r.db.WithContext(ctx).Where("org_id = ? AND handle = ?", orgID, handle).First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// PortalListQuery is one page of a portal listing, as the API Control Plane's portal list takes it:
// a case-insensitive search on the name and handle, sorted by name or creation time (newest first
// by default), ties broken by handle. Limit and Offset are already bounded.
type PortalListQuery struct {
	Search    string
	SortBy    string // "name" or "createdAt"; anything else sorts by creation time
	SortOrder string // "asc"; anything else is descending
	Limit     int
	Offset    int
}

// portalSortColumns maps the sort tokens to columns; only these values reach ORDER BY.
var portalSortColumns = map[string]string{"name": "display_name", "createdAt": "created_at"}

func (q PortalListQuery) orderBy() string {
	col, ok := portalSortColumns[q.SortBy]
	if !ok {
		col = "created_at"
	}
	dir := "DESC"
	if strings.EqualFold(q.SortOrder, "asc") {
		dir = "ASC"
	}
	return col + " " + dir + ", handle ASC"
}

func (r *portalRepository) List(ctx context.Context, orgID string, q PortalListQuery) ([]Portal, int64, error) {
	matching := func() *gorm.DB {
		db := r.db.WithContext(ctx).Model(&Portal{}).Where("org_id = ?", orgID)
		if s := strings.TrimSpace(q.Search); s != "" {
			// LIKE wildcards in the search match themselves.
			like := dbx.LikePattern(strings.ToLower(s))
			db = db.Where(`(LOWER(display_name) LIKE ? `+dbx.LikeEscape+` OR LOWER(handle) LIKE ? `+dbx.LikeEscape+`)`, like, like)
		}
		return db
	}
	var total int64
	if err := matching().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	out := []Portal{}
	if err := matching().Order(q.orderBy()).Limit(q.Limit).Offset(q.Offset).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (r *portalRepository) GetByURL(ctx context.Context, orgID, url string) (*Portal, error) {
	var p Portal
	if err := r.db.WithContext(ctx).Where("org_id = ? AND url = ?", orgID, url).First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *portalRepository) Update(ctx context.Context, p *Portal, readAt time.Time, also TxStep) error {
	now := dbx.Now()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dbx.LockRow(tx, portalsTable, "updated_at", "org_id = ? AND id = ?", p.OrgID, p.ID); err != nil {
			return err
		}
		var current Portal
		if err := tx.Where("org_id = ? AND id = ?", p.OrgID, p.ID).First(&current).Error; err != nil {
			return err
		}
		if !current.UpdatedAt.Equal(readAt) {
			return fmt.Errorf("%w: the API portal changed; read it again and retry", httpx.ErrConflict)
		}
		if err := tx.Model(&Portal{}).Where("org_id = ? AND id = ?", p.OrgID, p.ID).Updates(map[string]any{
			"display_name": p.DisplayName,
			"description":  p.Description,
			"url":          p.URL,
			"public_url":   p.PublicURL,
			"status":       p.Status,
			"updated_at":   now,
		}).Error; err != nil {
			if dberr.IsDuplicateKey(err) {
				// The handle never changes here, so only the URL can clash.
				return ErrPortalURLTaken
			}
			return err
		}
		p.UpdatedAt = now
		return also.run(tx)
	})
}

func (r *portalRepository) UpdateStatus(ctx context.Context, orgID string, id uuid.UUID, status string) error {
	res := r.db.WithContext(ctx).Model(&Portal{}).Where("org_id = ? AND id = ?", orgID, id).
		Updates(map[string]any{"status": status, "updated_at": dbx.Now()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *portalRepository) Delete(ctx context.Context, orgID string, id uuid.UUID, also TxStep) (bool, error) {
	deleted := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := dbx.LockRow(tx, portalsTable, "updated_at", "org_id = ? AND id = ?", orgID, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Drafts and listing records (their contents go with them); the listings
		// themselves stay on the portal, as Platform API leaves them.
		if err := tx.Where("org_id = ? AND portal_id = ?", orgID, id).Delete(&Publication{}).Error; err != nil {
			return err
		}
		res := tx.Where("org_id = ? AND id = ?", orgID, id).Delete(&Portal{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected > 0
		if !deleted {
			return nil
		}
		return also.run(tx)
	})
	// The foreign key catches a draft or listing saved while the portal was going.
	if dberr.IsForeignKeyViolation(err) {
		return false, fmt.Errorf("%w: a listing for this API portal was being saved; try again", httpx.ErrConflict)
	}
	return deleted, err
}

// PublicationRepository persists listings of artifacts on API portals: for each
// artifact and portal, at most one draft and one live listing.
//
//go:generate moq -rm -fmt goimports -skip-ensure -out publication_repository_mock_test.go . PublicationRepository:PublicationRepositoryMock
type PublicationRepository interface {
	// Get returns the draft or the live listing of an item on a portal, with its definition, card URL
	// and plans; gorm.ErrRecordNotFound when there is none.
	Get(ctx context.Context, orgID string, itemID, portalID uuid.UUID, draft bool) (*Publication, error)
	// ListByItem returns an item's drafts and live listings with their portals, without what is kept in
	// tables of its own (definition, card URL and plans).
	ListByItem(ctx context.Context, orgID string, itemID uuid.UUID) ([]PublicationWithPortal, error)
	// DeleteByItem removes every listing of an item, draft and live, with their content.
	DeleteByItem(ctx context.Context, orgID string, itemID uuid.UUID) error
	// DeleteDraft removes one draft, with its content, only as it was at readAt: a draft another
	// request has changed since, or that is gone, is left as it is, without an error.
	DeleteDraft(ctx context.Context, orgID string, draftID uuid.UUID, readAt time.Time) error
	// CreateDraft inserts a draft; httpx.ErrConflict when the artifact already has a
	// draft for the portal, and ErrListingChanged when the published listing isn't the one the
	// draft is based on (match). It sets the ID and timestamps.
	CreateDraft(ctx context.Context, p *Publication, match ListingMatch) error
	// UpdateDraft saves a draft if it was not changed since it was read at readAt:
	// otherwise httpx.ErrConflict, or gorm.ErrRecordNotFound when it is gone. It sets p.UpdatedAt.
	UpdateDraft(ctx context.Context, p *Publication, readAt time.Time) error
	// Promote makes the draft read at readAt the live listing: it replaces the live
	// listing's contents and is removed, or becomes the live listing when there is
	// none. ErrDraftChanged when the draft changed or went since readAt. It returns
	// the live listing and whether it is new.
	Promote(ctx context.Context, orgID string, draftID uuid.UUID, readAt time.Time, actor string) (*Publication, bool, error)
	// Demote takes a live listing down: it is removed when the artifact has a draft
	// for the portal, and otherwise becomes the draft. gorm.ErrRecordNotFound when it is gone.
	Demote(ctx context.Context, orgID string, liveID uuid.UUID, actor string) error
	// Deprecate marks a published live listing as deprecated. gorm.ErrRecordNotFound
	// when it is gone or no longer PUBLISHED.
	Deprecate(ctx context.Context, orgID string, liveID uuid.UUID, actor string) (*Publication, error)
	// GetContent returns a listing's content of a type; gorm.ErrRecordNotFound when it has none.
	GetContent(ctx context.Context, orgID string, publicationID uuid.UUID, contentType string) (*Content, error)
	// ContentTypes lists the types of content a listing has.
	ContentTypes(ctx context.Context, orgID string, publicationID uuid.UUID) ([]string, error)
	// PutDraftContent stores (c != nil) or removes (c == nil) a draft's content of a
	// type and marks the draft as changed by actor, so a publish that read the
	// draft before sees the change. With readAt, only a draft not changed since then: otherwise
	// httpx.ErrConflict. gorm.ErrRecordNotFound when the draft is gone. It returns the draft's new updated_at.
	PutDraftContent(
		ctx context.Context, orgID string, draftID uuid.UUID, contentType string, c *Content, actor string, readAt *time.Time,
	) (time.Time, error)
}

type publicationRepository struct {
	db *gorm.DB
	// lockPlan locks, in tx, a subscription plan a draft starts to offer (the core's plan lock, by id), so a
	// deletion of the plan either counts the draft or has already removed the plan. Nil locks nothing.
	lockPlan planLocker
}

// planLocker locks the subscription plan with this id in tx; an error when it is gone.
type planLocker func(ctx context.Context, tx *gorm.DB, orgID, planID string) error

// PublicationOption configures a PublicationRepository.
type PublicationOption func(*publicationRepository)

// withPlanLock makes the repository lock each subscription plan a draft starts to offer.
func withPlanLock(lock planLocker) PublicationOption {
	return func(r *publicationRepository) { r.lockPlan = lock }
}

// NewPublicationRepository creates a PublicationRepository.
func NewPublicationRepository(db *gorm.DB, opts ...PublicationOption) PublicationRepository {
	r := &publicationRepository{db: db}
	for _, o := range opts {
		o(r)
	}
	return r
}

// countListingsOnPlan counts the listings, drafts and published, that offer the subscription plan with this id.
// The module provides it to the core as subplanv1.Publications, so a plan a listing offers isn't deleted.
func countListingsOnPlan(db *gorm.DB) func(ctx context.Context, tx *gorm.DB, orgID, planID string) (int, error) {
	return func(ctx context.Context, tx *gorm.DB, orgID, planID string) (int, error) {
		if tx == nil {
			tx = db
		}
		var n int64
		if err := tx.WithContext(ctx).Raw(`SELECT COUNT(*) FROM mod_ai_hub_publication_plan_mappings `+
			`WHERE org_id = ? AND subscription_plan_id = ?`, orgID, planID).Scan(&n).Error; err != nil {
			return 0, fmt.Errorf("count the listings offering plan %s: %w", planID, err)
		}
		return int(n), nil
	}
}

func (r *publicationRepository) Get(
	ctx context.Context, orgID string, itemID, portalID uuid.UUID, draft bool,
) (*Publication, error) {
	var p Publication
	err := r.db.WithContext(ctx).
		Where("org_id = ? AND item_id = ? AND portal_id = ? AND is_draft = ?", orgID, itemID, portalID, draft).
		First(&p).Error
	if err != nil {
		return nil, err
	}
	if err := loadParts(r.db.WithContext(ctx), &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// textPart is a part of a listing the repository keeps as text in a Content row.
type textPart struct {
	contentType, mediaType string
	value                  **string
}

func textParts(p *Publication) []textPart {
	return []textPart{
		{ContentAPIDefinition, "application/json", &p.Definition},
		{ContentSyncedDefinition, "application/json", &p.SyncedDefinition},
		{ContentCardURL, "text/plain", &p.CardURL},
	}
}

// loadParts reads what a listing keeps in tables of its own into p.
func loadParts(tx *gorm.DB, p *Publication) error {
	parts := textParts(p)
	types := make([]string, 0, len(parts))
	for _, part := range parts {
		types = append(types, part.contentType)
	}
	var contents []Content
	if err := tx.Where("org_id = ? AND publication_id = ? AND type IN ?", p.OrgID, p.ID, types).Find(&contents).Error; err != nil {
		return err
	}
	for _, part := range parts {
		*part.value = nil
		for i := range contents {
			if contents[i].Type == part.contentType {
				text := string(contents[i].Content)
				*part.value = &text
			}
		}
	}
	p.Plans = nil
	if err := tx.Where("org_id = ? AND publication_id = ?", p.OrgID, p.ID).Find(&p.Plans).Error; err != nil {
		return err
	}
	sortPlans(p.Plans)
	return nil
}

// sortPlans orders a listing's plans by name, the same on every database.
func sortPlans(plans []PublicationPlan) {
	slices.SortFunc(plans, func(a, b PublicationPlan) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)),
			strings.Compare(a.PlanHandle, b.PlanHandle),
		)
	})
}

// saveParts stores what p keeps in tables of its own where it differs from was, the listing as stored.
// The caller marks the listing as changed in the same transaction.
func saveParts(ctx context.Context, tx *gorm.DB, p, was *Publication, now time.Time, lock planLocker) error {
	before := textParts(was)
	for i, part := range textParts(p) {
		value := *part.value
		if old := *before[i].value; (value == nil && old == nil) || (value != nil && old != nil && *value == *old) {
			continue
		}
		var c *Content
		if value != nil {
			c = &Content{ContentType: part.mediaType, Content: []byte(*value)}
		}
		if err := putContent(tx, p.OrgID, p.ID, part.contentType, c, p.UpdatedBy, now); err != nil {
			return err
		}
	}
	return savePlans(ctx, tx, p, was.Plans, now, lock)
}

// savePlans replaces a listing's plans. One it offered already keeps who added it and when. Each plan it starts to
// offer is locked first (lock, in id order so two saves can't deadlock), so a deletion of the plan either counts
// the listing or has already removed the plan.
func savePlans(ctx context.Context, tx *gorm.DB, p *Publication, was []PublicationPlan, now time.Time, lock planLocker) error {
	if len(p.Plans) == 0 && len(was) == 0 {
		return nil
	}
	if lock != nil {
		var added []string
		for _, plan := range p.Plans {
			if !slices.ContainsFunc(was, func(old PublicationPlan) bool { return old.SubscriptionPlanID == plan.SubscriptionPlanID }) {
				added = append(added, plan.SubscriptionPlanID)
			}
		}
		slices.Sort(added)
		for _, id := range slices.Compact(added) {
			if err := lock(ctx, tx, p.OrgID, id); err != nil {
				return err
			}
		}
	}
	plans := make([]PublicationPlan, 0, len(p.Plans))
	for _, plan := range p.Plans {
		plan.OrgID, plan.PublicationID = p.OrgID, p.ID
		plan.CreatedBy, plan.CreatedAt = p.UpdatedBy, now
		for _, old := range was {
			if old.SubscriptionPlanID == plan.SubscriptionPlanID {
				plan.CreatedBy, plan.CreatedAt = old.CreatedBy, old.CreatedAt
			}
		}
		plans = append(plans, plan)
	}
	sortPlans(plans)
	if err := tx.Where("org_id = ? AND publication_id = ?", p.OrgID, p.ID).Delete(&PublicationPlan{}).Error; err != nil {
		return err
	}
	if len(plans) > 0 {
		if err := tx.Create(&plans).Error; err != nil {
			return err
		}
	}
	p.Plans = plans
	return nil
}

// putContent stores (c != nil) or removes (c == nil) a listing's content of a type. Replacing it keeps who
// first added it and when.
func putContent(
	tx *gorm.DB, orgID string, publicationID uuid.UUID, contentType string, c *Content, actor *string, now time.Time,
) error {
	where := tx.Where("org_id = ? AND publication_id = ? AND type = ?", orgID, publicationID, contentType)
	if c == nil {
		return where.Delete(&Content{}).Error
	}
	updated := where.Model(&Content{}).Updates(map[string]any{
		"content_type": c.ContentType,
		"file_name":    c.FileName,
		"content":      c.Content,
		"updated_by":   actor,
		"updated_at":   now,
	})
	if updated.Error != nil || updated.RowsAffected > 0 {
		return updated.Error
	}
	c.ID, c.OrgID, c.PublicationID, c.Type = newID(), orgID, publicationID, contentType
	c.CreatedBy, c.CreatedAt, c.UpdatedBy, c.UpdatedAt = actor, now, actor, now
	return tx.Create(c).Error
}

func (r *publicationRepository) ListByItem(
	ctx context.Context, orgID string, itemID uuid.UUID,
) ([]PublicationWithPortal, error) {
	var pubs []Publication
	if err := r.db.WithContext(ctx).Where("org_id = ? AND item_id = ?", orgID, itemID).
		Order("created_at ASC").Find(&pubs).Error; err != nil {
		return nil, err
	}
	out := make([]PublicationWithPortal, 0, len(pubs))
	if len(pubs) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(pubs))
	for i := range pubs {
		ids = append(ids, pubs[i].PortalID)
	}
	var portals []Portal
	if err := r.db.WithContext(ctx).Where("org_id = ? AND id IN ?", orgID, ids).Find(&portals).Error; err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]Portal, len(portals))
	for i := range portals {
		byID[portals[i].ID] = portals[i]
	}
	for i := range pubs {
		if portal, ok := byID[pubs[i].PortalID]; ok {
			out = append(out, PublicationWithPortal{Publication: pubs[i], Portal: portal})
		}
	}
	return out, nil
}

func (r *publicationRepository) DeleteByItem(ctx context.Context, orgID string, itemID uuid.UUID) error {
	return r.db.WithContext(ctx).Where("org_id = ? AND item_id = ?", orgID, itemID).Delete(&Publication{}).Error
}

func (r *publicationRepository) DeleteDraft(ctx context.Context, orgID string, draftID uuid.UUID, readAt time.Time) error {
	return r.db.WithContext(ctx).
		Where("org_id = ? AND id = ? AND is_draft = ? AND updated_at = ?", orgID, draftID, true, readAt).
		Delete(&Publication{}).Error
}

func (r *publicationRepository) CreateDraft(ctx context.Context, p *Publication, match ListingMatch) error {
	now := dbx.Now()
	if p.ID == uuid.Nil {
		p.ID = newID()
	}
	p.IsDraft, p.Status = true, nil
	if p.AgentVisibility == "" {
		p.AgentVisibility = AgentVisibilityVisible
	}
	p.CreatedAt, p.UpdatedAt = now, now
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			return err
		}
		if err := saveParts(ctx, tx, p, &Publication{}, now, r.lockPlan); err != nil {
			return err
		}
		if !match.isSet() {
			return nil
		}
		// Read after the insert: from then on no other draft can be made and published, so the published
		// listing seen here is the one this draft starts from.
		var live *Publication
		var found Publication
		err := tx.Where("org_id = ? AND item_id = ? AND portal_id = ? AND is_draft = ?", p.OrgID, p.ItemID, p.PortalID, false).
			First(&found).Error
		switch {
		case err == nil:
			live = &found
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		}
		return match.check(live)
	})
	if dberr.IsDuplicateKey(err) {
		return fmt.Errorf("%w: a draft was saved by another request; read it again and retry", httpx.ErrConflict)
	}
	if dberr.IsForeignKeyViolation(err) {
		// The portal was deleted after it was read.
		return ErrPortalNotFound
	}
	return err
}

func (r *publicationRepository) UpdateDraft(ctx context.Context, p *Publication, readAt time.Time) error {
	now := dbx.Now()
	if p.AgentVisibility == "" {
		p.AgentVisibility = AgentVisibilityVisible
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		where := "org_id = ? AND id = ? AND is_draft = ?"
		if err := dbx.LockRow(tx, publicationsTable, "updated_at", where, p.OrgID, p.ID, true); err != nil {
			return err
		}
		var current Publication
		if err := tx.Where(where, p.OrgID, p.ID, true).First(&current).Error; err != nil {
			return err
		}
		if !current.UpdatedAt.Equal(readAt) {
			return fmt.Errorf("%w: the draft changed; read it again and retry", httpx.ErrConflict)
		}
		if err := loadParts(tx, &current); err != nil {
			return err
		}
		if err := saveParts(ctx, tx, p, &current, now, r.lockPlan); err != nil {
			return err
		}
		if err := tx.Model(&Publication{}).Where(where, p.OrgID, p.ID, true).Updates(map[string]any{
			"display_name":          p.DisplayName,
			"version":               p.Version,
			"description":           p.Description,
			"production_url":        p.ProductionURL,
			"sandbox_url":           p.SandboxURL,
			"agent_visibility":      p.AgentVisibility,
			"tags":                  jsonList(p.Tags),
			"labels":                jsonList(p.Labels),
			"business_owner":        p.BusinessOwner,
			"business_owner_email":  p.BusinessOwnerEmail,
			"technical_owner":       p.TechnicalOwner,
			"technical_owner_email": p.TechnicalOwnerEmail,
			"updated_by":            p.UpdatedBy,
			"updated_at":            now,
		}).Error; err != nil {
			return err
		}
		p.UpdatedAt = now
		return nil
	})
}

// jsonList is a list for a json column in a map update; nil stays NULL.
func jsonList(v []string) any {
	if v == nil {
		return nil
	}
	return dbx.JSON(v)
}

func (r *publicationRepository) Promote(
	ctx context.Context, orgID string, draftID uuid.UUID, readAt time.Time, actor string,
) (*Publication, bool, error) {
	var live Publication
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := dbx.LockRow(tx, publicationsTable, "updated_at", "org_id = ? AND id = ? AND is_draft = ?", orgID, draftID, true)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDraftNotFound
		}
		if err != nil {
			return err
		}
		var draft Publication
		if err := tx.Where("org_id = ? AND id = ?", orgID, draftID).First(&draft).Error; err != nil {
			return err
		}
		if !draft.UpdatedAt.Equal(readAt) {
			return ErrDraftChanged
		}
		if err := loadParts(tx, &draft); err != nil {
			return err
		}
		now := dbx.Now()
		status := StatusPublished
		liveWhere := "org_id = ? AND item_id = ? AND portal_id = ? AND is_draft = ?"
		err = dbx.LockRow(tx, publicationsTable, "updated_at", liveWhere, orgID, draft.ItemID, draft.PortalID, false)
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			// First publish: the draft becomes the live listing.
			if err := tx.Model(&Publication{}).Where("org_id = ? AND id = ?", orgID, draft.ID).Updates(map[string]any{
				"is_draft":   false,
				"status":     status,
				"updated_by": actor,
				"updated_at": now,
			}).Error; err != nil {
				return err
			}
			live = draft
			live.IsDraft, live.Status, live.UpdatedBy, live.UpdatedAt = false, &status, &actor, now
			created = true
			return nil
		case err != nil:
			return err
		}
		if err := tx.Where(liveWhere, orgID, draft.ItemID, draft.PortalID, false).First(&live).Error; err != nil {
			return err
		}

		// Republish: the draft's contents replace the live listing's, and the draft goes.
		if err := tx.Model(&Publication{}).Where("org_id = ? AND id = ?", orgID, live.ID).Updates(map[string]any{
			"status":                status,
			"display_name":          draft.DisplayName,
			"version":               draft.Version,
			"description":           draft.Description,
			"production_url":        draft.ProductionURL,
			"sandbox_url":           draft.SandboxURL,
			"agent_visibility":      draft.AgentVisibility,
			"tags":                  jsonList(draft.Tags),
			"labels":                jsonList(draft.Labels),
			"business_owner":        draft.BusinessOwner,
			"business_owner_email":  draft.BusinessOwnerEmail,
			"technical_owner":       draft.TechnicalOwner,
			"technical_owner_email": draft.TechnicalOwnerEmail,
			"updated_by":            actor,
			"updated_at":            now,
		}).Error; err != nil {
			return err
		}
		// What the draft holds replaces what the live listing held. It moves before the draft is
		// deleted, which deletes what is still the draft's.
		for _, held := range []any{&Content{}, &PublicationPlan{}} {
			if err := tx.Where("org_id = ? AND publication_id = ?", orgID, live.ID).Delete(held).Error; err != nil {
				return err
			}
			if err := tx.Model(held).Where("org_id = ? AND publication_id = ?", orgID, draft.ID).
				Update("publication_id", live.ID).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("org_id = ? AND id = ?", orgID, draft.ID).Delete(&Publication{}).Error; err != nil {
			return err
		}
		liveID, createdAt, createdBy := live.ID, live.CreatedAt, live.CreatedBy
		live = draft
		live.ID, live.IsDraft, live.Status = liveID, false, &status
		for i := range live.Plans {
			live.Plans[i].PublicationID = liveID
		}
		live.CreatedAt, live.CreatedBy, live.UpdatedBy, live.UpdatedAt = createdAt, createdBy, &actor, now
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return &live, created, nil
}

func (r *publicationRepository) Demote(ctx context.Context, orgID string, liveID uuid.UUID, actor string) error {
	err := r.demote(ctx, orgID, liveID, actor)
	if dberr.IsDuplicateKey(err) {
		// A draft was saved after the count: the listing is gone from the portal by now, so
		// look again, and this time the live row is removed and the draft kept.
		err = r.demote(ctx, orgID, liveID, actor)
	}
	return err
}

func (r *publicationRepository) demote(ctx context.Context, orgID string, liveID uuid.UUID, actor string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		where := "org_id = ? AND id = ? AND is_draft = ?"
		if err := dbx.LockRow(tx, publicationsTable, "updated_at", where, orgID, liveID, false); err != nil {
			return err
		}
		var live Publication
		if err := tx.Where(where, orgID, liveID, false).First(&live).Error; err != nil {
			return err
		}
		var drafts int64
		if err := tx.Model(&Publication{}).
			Where("org_id = ? AND item_id = ? AND portal_id = ? AND is_draft = ?", orgID, live.ItemID, live.PortalID, true).
			Count(&drafts).Error; err != nil {
			return err
		}
		if drafts > 0 {
			return tx.Where("org_id = ? AND id = ?", orgID, live.ID).Delete(&Publication{}).Error
		}
		return tx.Model(&Publication{}).Where("org_id = ? AND id = ?", orgID, live.ID).Updates(map[string]any{
			"is_draft":   true,
			"status":     nil,
			"updated_by": actor,
			"updated_at": dbx.Now(),
		}).Error
	})
}

func (r *publicationRepository) Deprecate(ctx context.Context, orgID string, liveID uuid.UUID, actor string) (*Publication, error) {
	var live Publication
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		where := "org_id = ? AND id = ? AND is_draft = ? AND status = ?"
		if err := dbx.LockRow(tx, publicationsTable, "updated_at", where, orgID, liveID, false, StatusPublished); err != nil {
			return err
		}
		now := dbx.Now()
		if err := tx.Model(&Publication{}).Where(where, orgID, liveID, false, StatusPublished).Updates(map[string]any{
			"status":     StatusDeprecated,
			"updated_by": actor,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		if err := tx.Where("org_id = ? AND id = ?", orgID, liveID).First(&live).Error; err != nil {
			return err
		}
		return loadParts(tx, &live)
	})
	if err != nil {
		return nil, err
	}
	return &live, nil
}

func (r *publicationRepository) GetContent(
	ctx context.Context, orgID string, publicationID uuid.UUID, contentType string,
) (*Content, error) {
	var c Content
	if err := r.db.WithContext(ctx).Where("org_id = ? AND publication_id = ? AND type = ?", orgID, publicationID, contentType).
		First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *publicationRepository) ContentTypes(ctx context.Context, orgID string, publicationID uuid.UUID) ([]string, error) {
	types := []string{}
	err := r.db.WithContext(ctx).Model(&Content{}).Where("org_id = ? AND publication_id = ?", orgID, publicationID).
		Order("type ASC").Pluck("type", &types).Error
	return types, err
}

func (r *publicationRepository) PutDraftContent(
	ctx context.Context, orgID string, draftID uuid.UUID, contentType string, c *Content, actor string, readAt *time.Time,
) (time.Time, error) {
	now := dbx.Now()
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		where := "org_id = ? AND id = ? AND is_draft = ?"
		if err := dbx.LockRow(tx, publicationsTable, "updated_at", where, orgID, draftID, true); err != nil {
			return err
		}
		if readAt != nil {
			var current Publication
			if err := tx.Where(where, orgID, draftID, true).First(&current).Error; err != nil {
				return err
			}
			if !current.UpdatedAt.Equal(*readAt) {
				return fmt.Errorf("%w: the draft changed; read it again and retry", httpx.ErrConflict)
			}
		}
		if err := putContent(tx, orgID, draftID, contentType, c, &actor, now); err != nil {
			return err
		}
		return tx.Model(&Publication{}).Where(where, orgID, draftID, true).
			Updates(map[string]any{"updated_by": actor, "updated_at": now}).Error
	})
	return now, err
}
