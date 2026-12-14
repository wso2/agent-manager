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

// Package managed is the core side of managed resources: core rows a module keeps in sync with an outside system.
// It records which module manages a row and applies the rules a module's writes and a user's edits follow.
package managed

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// getTx is the managed record of the row, or nil when no module manages it.
func getTx(ctx context.Context, tx *gorm.DB, kind string, id uuid.UUID) (*models.ManagedResource, error) {
	var r models.ManagedResource
	err := tx.WithContext(ctx).Where("kind = ? AND resource_id = ?", kind, id).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil //nolint:nilnil // an unmanaged row is not an error
	}
	if err != nil {
		return nil, fmt.Errorf("reading the managed record of %s %s: %w", kind, id, err)
	}
	return &r, nil
}

// insertTx records r, and reports false when the row already has a record.
func insertTx(ctx context.Context, tx *gorm.DB, r *models.ManagedResource) (bool, error) {
	inserted, err := dbx.InsertIfAbsent(tx.WithContext(ctx), r)
	if err != nil {
		return false, fmt.Errorf("recording %s %s as managed: %w", r.Kind, r.ResourceID, err)
	}
	return inserted, nil
}

// updateTx records a newer revision and label for the row.
func updateTx(ctx context.Context, tx *gorm.DB, kind string, id uuid.UUID, revision int64, label string) error {
	err := tx.WithContext(ctx).Model(&models.ManagedResource{}).Where("kind = ? AND resource_id = ?", kind, id).
		UpdateColumns(map[string]any{"revision": revision, "source_label": label, "updated_at": dbx.Now()}).Error
	if err != nil {
		return fmt.Errorf("updating the managed record of %s %s: %w", kind, id, err)
	}
	return nil
}

// deleteTx removes the row's record: no module manages it any more.
func deleteTx(ctx context.Context, tx *gorm.DB, kind string, id uuid.UUID) error {
	if err := tx.WithContext(ctx).Where("kind = ? AND resource_id = ?", kind, id).Delete(&models.ManagedResource{}).Error; err != nil {
		return fmt.Errorf("releasing %s %s: %w", kind, id, err)
	}
	return nil
}

// list is the records of one module's rows of a kind in an organization.
func list(ctx context.Context, db *gorm.DB, orgID uuid.UUID, kind, manager string) ([]models.ManagedResource, error) {
	var rows []models.ManagedResource
	err := db.WithContext(ctx).Where("org_id = ? AND kind = ? AND manager = ?", orgID, kind, manager).
		Order("resource_id").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("listing the %s rows %s manages: %w", kind, manager, err)
	}
	return rows, nil
}
