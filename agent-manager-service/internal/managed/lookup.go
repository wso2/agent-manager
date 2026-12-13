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

package managed

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ModuleStates names a module for people and says whether it is on (the module host).
type ModuleStates interface {
	ModuleState(name string) (displayName string, on bool)
}

// Lookup reports which rows modules manage, for the API. It reads only managed_resources, so the core's
// services can use it without depending on the services that write managed rows.
type Lookup struct {
	db      *gorm.DB
	modules atomic.Pointer[ModuleStates]
}

// NewLookup returns the Lookup over db. Until SetModules is called, a module is reported by its name, off.
func NewLookup(db *gorm.DB) *Lookup { return &Lookup{db: db} }

// SetModules supplies the module host, once it exists.
func (l *Lookup) SetModules(m ModuleStates) { l.modules.Store(&m) }

func (l *Lookup) state(name string) (string, bool) {
	if m := l.modules.Load(); m != nil {
		return (*m).ModuleState(name)
	}
	return name, false
}

// Statuses is the managed status of each of the rows of kind with the ids; an unmanaged row is absent.
func (l *Lookup) Statuses(ctx context.Context, kind string, ids []string) (map[string]*models.ManagedStatus, error) {
	uids := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if u, err := uuid.Parse(id); err == nil {
			uids = append(uids, u)
		}
	}
	out := map[string]*models.ManagedStatus{}
	for _, chunk := range dbx.Chunks(uids) {
		var recs []models.ManagedResource
		if err := l.db.WithContext(ctx).Where("kind = ? AND resource_id IN ?", kind, chunk).Find(&recs).Error; err != nil {
			return nil, fmt.Errorf("reading which %s rows are managed: %w", kind, err)
		}
		for _, r := range recs {
			display, on := l.state(r.Manager)
			out[r.ResourceID.String()] = &models.ManagedStatus{
				Manager: r.Manager, ManagerDisplayName: display, ManagerActive: on, SourceLabel: r.SourceLabel,
				EditableFields: models.ManagedEditableFields,
			}
		}
	}
	return out, nil
}
