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

const portalsTable = "mod_ai_hub_portals"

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
	// Delete removes a portal. also runs in the same transaction once the row is
	// gone (to remove its shared key). It reports false when there was nothing to
	// delete.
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
			like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(s)) + "%"
			db = db.Where(`(LOWER(display_name) LIKE ? ESCAPE '\' OR LOWER(handle) LIKE ? ESCAPE '\')`, like, like)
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
	return deleted, err
}
