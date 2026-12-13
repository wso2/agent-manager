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

package services

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// ManagedReleaser ends a module's management of a row, for an administrator (internal/managed.Service).
type ManagedReleaser interface {
	// AdminRelease is utils.ErrNotManaged when no module manages the row.
	AdminRelease(ctx context.Context, ouID, kind, handle string) error
}

// ManagedLookup reports which rows modules manage (internal/managed.Lookup).
type ManagedLookup interface {
	// Statuses is the managed status of each of the rows of kind with the ids; an unmanaged row is absent.
	Statuses(ctx context.Context, kind string, ids []string) (map[string]*models.ManagedStatus, error)
}
