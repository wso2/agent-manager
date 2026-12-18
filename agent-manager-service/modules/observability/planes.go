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

package observability

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// PlaneWorkload is observability-controller of a plane an organization's admin connected: its credential names the plane.
const PlaneWorkload = "observability-plane"

// planeSubjectPrefix starts a connected plane's credential subject; a new UUID follows, so each credential's is its own.
const planeSubjectPrefix = "observability-plane/"

// plane is a connected plane's row. Subject is its credential's subject, which names it when it opens the channel.
type plane struct {
	ID                  string     `gorm:"column:id;primaryKey"`
	Name                string     `gorm:"column:name"`
	OwnerOrgID          string     `gorm:"column:owner_org_id"`
	OTLPEndpoint        string     `gorm:"column:otlp_endpoint"`
	GatewayOTLPEndpoint string     `gorm:"column:gateway_otlp_endpoint"`
	QueryURL            string     `gorm:"column:query_url"`
	CredentialID        string     `gorm:"column:credential_id"`
	Subject             string     `gorm:"column:subject"`
	ConnectedBy         *string    `gorm:"column:connected_by"`
	ConnectedAt         time.Time  `gorm:"column:connected_at"`
	FirstOpenedAt       *time.Time `gorm:"column:first_opened_at"`
	JoinCodeHash        *string    `gorm:"column:join_code_hash"`
	JoinCodeExpiresAt   *time.Time `gorm:"column:join_code_expires_at"`
	Store               *string    `gorm:"column:store"`
	StoreReachable      *bool      `gorm:"column:store_reachable"`
	NewestSpan          *time.Time `gorm:"column:newest_span"`
	ReportError         *string    `gorm:"column:report_error"`
	ReportedAt          *time.Time `gorm:"column:reported_at"`
}

func (plane) TableName() string { return "mod_observability_planes" }

// planeOrg says which connected plane serves an organization.
type planeOrg struct {
	OrgID     string    `gorm:"column:org_id;primaryKey"`
	PlaneID   string    `gorm:"column:plane_id"`
	OrgHandle *string   `gorm:"column:org_handle"`
	JoinedAt  time.Time `gorm:"column:joined_at"`
}

func (planeOrg) TableName() string { return "mod_observability_plane_orgs" }

// orgKey is an organization ID as the module's tables keep it: a UUID in lower case.
func orgKey(id string) (string, bool) {
	u, err := uuid.Parse(id)
	if err != nil || len(id) != 36 {
		return "", false
	}
	return u.String(), true
}

// planeFor is the plane that serves org, read in db: its connected plane, else the shared plane, else none ("").
func (h *hub) planeFor(ctx context.Context, db *gorm.DB, org string) (string, error) {
	if key, ok := orgKey(org); ok {
		var ids []string
		if err := db.WithContext(ctx).Model(&planeOrg{}).Where("org_id = ?", key).Limit(1).Pluck("plane_id", &ids).Error; err != nil {
			return "", fmt.Errorf("reading the organization's plane: %w", err)
		}
		if len(ids) == 1 {
			return ids[0], nil
		}
	}
	if h.shared {
		return obsproto.SharedPlane, nil
	}
	return "", nil
}

// planeOf is the plane a checked-in workload is, from its credential alone: a connected plane's by its subject, or the
// shared plane's, which names no organization, while there is a shared plane.
func (h *hub) planeOf(ctx context.Context, wl modkit.Workload) (string, bool, error) {
	if wl.OrgID != "" {
		return "", false, nil
	}
	switch wl.Name {
	case PlaneWorkload:
		var ids []string
		if err := h.db().WithContext(ctx).Model(&plane{}).Where("subject = ?", wl.Subject).Limit(1).Pluck("id", &ids).Error; err != nil {
			return "", false, fmt.Errorf("reading the plane of a credential: %w", err)
		}
		if len(ids) == 1 {
			return ids[0], true, nil
		}
	case ControllerWorkload:
		return obsproto.SharedPlane, h.shared, nil
	}
	return "", false, nil
}

// orgsOn are the organizations a connected plane serves, sorted.
func orgsOn(ctx context.Context, db *gorm.DB, planeID string) ([]string, error) {
	orgs := []string{}
	if err := db.WithContext(ctx).Model(&planeOrg{}).Where("plane_id = ?", planeID).Order("org_id").Pluck("org_id", &orgs).Error; err != nil {
		return nil, fmt.Errorf("reading the plane's organizations: %w", err)
	}
	for i, org := range orgs {
		orgs[i], _ = orgKey(org)
	}
	slices.Sort(orgs)
	return orgs, nil
}

// serves reports, from one read of db, whether plane serves an organization: one on it, for a connected plane, and
// one on no connected plane, for the shared plane.
func (h *hub) serves(ctx context.Context, db *gorm.DB, planeID string) (func(org string) bool, error) {
	var orgs []string
	q := db.WithContext(ctx).Model(&planeOrg{})
	if planeID != obsproto.SharedPlane {
		q = q.Where("plane_id = ?", planeID)
	}
	if err := q.Pluck("org_id", &orgs).Error; err != nil {
		return nil, fmt.Errorf("reading the plane's organizations: %w", err)
	}
	on := map[string]bool{}
	for _, org := range orgs {
		key, _ := orgKey(org)
		on[key] = true
	}
	return func(org string) bool {
		key, ok := orgKey(org)
		if planeID == obsproto.SharedPlane {
			return h.shared && (!ok || !on[key])
		}
		return ok && on[key]
	}, nil
}

// orgsCopy sends the full copy's list of the organizations plane serves: every one without a connected plane, for the shared plane.
func (h *hub) orgsCopy(ctx context.Context, planeID string, send func(piece any) error) error {
	if planeID == obsproto.SharedPlane {
		return send(obsproto.PlaneOrgs{All: true})
	}
	orgs, err := orgsOn(ctx, h.db(), planeID)
	if err != nil {
		return err
	}
	return send(obsproto.PlaneOrgs{Orgs: orgs})
}

// tellOrgs queues a connected plane its list of organizations in tx, read under the plane's row lock so the newest
// message holds the newest committed list. It replaces the list queued before, which stays after it is confirmed, so
// every copy of the plane gets the newest list whenever it connects.
func (h *hub) tellOrgs(ctx context.Context, tx *gorm.DB, planeID string) error {
	if err := lockPlane(ctx, tx, planeID); err != nil {
		return fmt.Errorf("locking the plane to tell it its organizations: %w", err)
	}
	if err := tx.WithContext(ctx).Where("plane_id = ? AND kind = ?", planeID, obsproto.KindPlaneOrgs).Delete(&planeMessage{}).Error; err != nil {
		return fmt.Errorf("replacing the plane's list of organizations: %w", err)
	}
	orgs, err := orgsOn(ctx, tx, planeID)
	if err != nil {
		return err
	}
	return h.queueTx(ctx, tx, planeID, outbound{ID: uuid.NewString(), Kind: obsproto.KindPlaneOrgs, Body: obsproto.PlaneOrgs{Orgs: orgs}})
}

// move puts org on the connected plane to, or, when to is "", back on the shared plane or none, in tx. The plane it
// leaves is asked to cancel the organization's gateway keys, each connected plane involved gets its new list of
// organizations, and the organization's gateways are told where their spans go now.
func (h *hub) move(ctx context.Context, tx *gorm.DB, orgID, handle, to string) error {
	org, ok := orgKey(orgID)
	if !ok {
		return fmt.Errorf("moving an organization: %q is not an organization ID", orgID)
	}
	from, err := h.planeFor(ctx, tx, org)
	if err != nil {
		return err
	}
	// Both planes' rows are locked in ID order, so moves in opposite directions wait for each other, not deadlock.
	target := to
	if target == "" && h.shared {
		target = obsproto.SharedPlane
	}
	both := []string{from, target}
	slices.Sort(both)
	for _, p := range slices.Compact(both) {
		if p == "" {
			continue
		}
		if err := lockPlane(ctx, tx, p); err != nil {
			return fmt.Errorf("moving an organization: %w", err)
		}
	}
	db := tx.WithContext(ctx)
	if err := db.Where("org_id = ?", org).Delete(&planeOrg{}).Error; err != nil {
		return fmt.Errorf("moving an organization: %w", err)
	}
	if to != "" {
		row := planeOrg{OrgID: org, PlaneID: to, JoinedAt: dbx.Now()}
		if handle != "" {
			row.OrgHandle = &handle
		}
		if err := db.Create(&row).Error; err != nil {
			return fmt.Errorf("moving an organization: %w", err)
		}
	}
	now, err := h.planeFor(ctx, tx, org)
	if err != nil || now == from {
		return err
	}
	if from != "" {
		cancel := outbound{ID: uuid.NewString(), Kind: obsproto.KindKeyCancel, Body: obsproto.KeyCancel{OrgID: org}}
		if err := h.queueTx(ctx, tx, from, cancel); err != nil {
			return fmt.Errorf("cancelling the organization's gateway keys on the plane it left: %w", err)
		}
	}
	for _, p := range []string{from, now} {
		if p != "" && p != obsproto.SharedPlane {
			if err := h.tellOrgs(ctx, tx, p); err != nil {
				return err
			}
		}
	}
	if h.moved != nil {
		return h.moved(ctx, tx, org, from)
	}
	return nil
}

// opened records a connected plane's first channel open and moves its owner onto it, once.
func (h *hub) opened(ctx context.Context, planeID string) error {
	if planeID == obsproto.SharedPlane {
		return nil
	}
	return h.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&plane{}).Where("id = ? AND first_opened_at IS NULL", planeID).Update("first_opened_at", dbx.Now())
		if r.Error != nil || r.RowsAffected == 0 {
			return r.Error
		}
		var row plane
		if err := tx.Select("owner_org_id").Where("id = ?", planeID).Take(&row).Error; err != nil {
			return err
		}
		h.log.InfoContext(ctx, "observability: a connected plane opened its channel for the first time; its organization moves onto it",
			"plane", planeID, "org", row.OwnerOrgID)
		return h.move(ctx, tx, row.OwnerOrgID, "", planeID)
	})
}
