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
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

type managerKey struct{}

type manager struct{ module, label string }

// WithManager marks ctx as a write by module, from the source label names, so the events the write raises say
// which module manages the row. A create raises its event before the row's managed record exists, so the
// record cannot say it yet.
func WithManager(ctx context.Context, module, label string) context.Context {
	return context.WithValue(ctx, managerKey{}, manager{module: module, label: label})
}

// addManaged adds to an event's object which module manages the row, if one does: the module ctx names, else the
// row's managed record in tx.
func addManaged(ctx context.Context, tx *gorm.DB, kind, id string, object map[string]any) error {
	if m, ok := ctx.Value(managerKey{}).(manager); ok {
		object["managed"] = map[string]any{"manager": m.module, "sourceLabel": m.label}
		return nil
	}
	rid, err := uuid.Parse(id)
	if err != nil {
		return err
	}
	var rec models.ManagedResource
	err = tx.Where("kind = ? AND resource_id = ?", kind, rid).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	object["managed"] = map[string]any{"manager": rec.Manager, "sourceLabel": rec.SourceLabel}
	return nil
}
