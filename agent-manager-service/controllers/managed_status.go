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

package controllers

import (
	"context"
	"errors"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// managedStatuses is the managed status of the rows of kind with the ids, by id; none without a lookup. Reads
// report a failed lookup rather than show a managed row as unmanaged.
func managedStatuses(ctx context.Context, lookup services.ManagedLookup, kind string, ids ...string) (map[string]*models.ManagedStatus, error) {
	if lookup == nil {
		return map[string]*models.ManagedStatus{}, nil
	}
	return lookup.Statuses(ctx, kind, ids)
}

// writtenStatuses is managedStatuses for the answer to a write that has committed: the status only informs the
// caller, as the repositories enforce the lock, so a failed lookup is logged and reports none rather than failing
// the write.
func writtenStatuses(ctx context.Context, lookup services.ManagedLookup, kind string, ids ...string) map[string]*models.ManagedStatus {
	statuses, err := managedStatuses(ctx, lookup, kind, ids...)
	if err != nil {
		logger.GetLogger(ctx).Warn("reading the managed status failed; reporting none", "kind", kind, "error", err)
		return map[string]*models.ManagedStatus{}
	}
	return statuses
}

// managedDocument is a managed status as documents report it, or nil for a row no module manages.
func managedDocument(m *models.ManagedStatus) *apiv1.ManagedStatus {
	if m == nil {
		return nil
	}
	return &apiv1.ManagedStatus{
		Manager: m.Manager, ManagerDisplayName: m.ManagerDisplayName, ManagerActive: m.ManagerActive,
		SourceLabel: m.SourceLabel, EditableFields: m.EditableFields,
	}
}

// writeManagedError answers a refused write of a managed resource, or reports false for any other error.
func writeManagedError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, utils.ErrManagedFieldLocked):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "A module manages this resource", err.Error(), utils.ErrCodeManagedFieldLocked)
	case errors.Is(err, utils.ErrManagedByModule):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict, "A module manages this resource", err.Error(), utils.ErrCodeManagedByModule)
	case errors.Is(err, utils.ErrNotManaged):
		httpx.WriteErrorResponse(w, http.StatusNotFound, err.Error())
	default:
		return false
	}
	return true
}
