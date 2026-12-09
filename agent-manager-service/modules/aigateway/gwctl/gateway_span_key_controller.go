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

package gwctl

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// GatewaySpanKeyController serves a gateway's gateway keys, the pass it sends spans with.
type GatewaySpanKeyController interface {
	MakeGatewaySpanKey(w http.ResponseWriter, r *http.Request)
	ListGatewaySpanKeys(w http.ResponseWriter, r *http.Request)
	CancelGatewaySpanKey(w http.ResponseWriter, r *http.Request)
	// SyncAfter runs h, then rewrites the gateway keys file.
	SyncAfter(h http.HandlerFunc) http.HandlerFunc
}

// GatewaySpanKeyService is what the controller needs of the gateway key service.
type GatewaySpanKeyService interface {
	Make(ctx context.Context, orgID, gatewayID string) (gwspankey.Made, error)
	List(ctx context.Context, orgID, gatewayID string) ([]gwspankey.Key, error)
	Cancel(ctx context.Context, orgID, gatewayID, keyID string) error
	Sync(ctx context.Context) error
}

type gatewaySpanKeyController struct {
	keys GatewaySpanKeyService
}

// NewGatewaySpanKeyController returns the gateway key routes' controller.
func NewGatewaySpanKeyController(keys GatewaySpanKeyService) GatewaySpanKeyController {
	return &gatewaySpanKeyController{keys: keys}
}

// MakeGatewaySpanKey makes a gateway key and returns it, the only time it is shown.
func (c *gatewaySpanKeyController) MakeGatewaySpanKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	gatewayID := strings.TrimSpace(r.PathValue("gatewayID"))
	modkit.AuditResource(ctx, gwaudit.ResourceGateway, gatewayID, "")

	made, err := c.keys.Make(ctx, ouID, gatewayID)
	if err != nil {
		logger.GetLogger(ctx).Error("MakeGatewaySpanKey: failed to make a gateway key", "error", err)
		writeSpanKeyError(w, err, "Failed to make a gateway key")
		return
	}
	modkit.AuditDetail(ctx, "keyId", made.ID)
	httpx.WriteSuccessResponse(w, http.StatusCreated, gwspec.GatewaySpanKeyResponse{
		Id: made.ID, Key: made.Key, CreatedAt: made.CreatedAt,
	})
}

// ListGatewaySpanKeys lists a gateway's keys, without the keys themselves.
func (c *gatewaySpanKeyController) ListGatewaySpanKeys(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	gatewayID := strings.TrimSpace(r.PathValue("gatewayID"))

	keys, err := c.keys.List(ctx, ouID, gatewayID)
	if err != nil {
		logger.GetLogger(ctx).Error("ListGatewaySpanKeys: failed to list gateway keys", "error", err)
		writeSpanKeyError(w, err, "Failed to list gateway keys")
		return
	}
	list := make([]gwspec.GatewaySpanKeyInfo, 0, len(keys))
	for _, k := range keys {
		list = append(list, gwspec.GatewaySpanKeyInfo{Id: k.ID, CreatedAt: k.CreatedAt})
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, gwspec.GatewaySpanKeyListResponse{Count: int32(len(list)), List: list})
}

// CancelGatewaySpanKey cancels a gateway key: the collector refuses its spans from then on.
func (c *gatewaySpanKeyController) CancelGatewaySpanKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ouID := modkit.OrgID(ctx)
	gatewayID := strings.TrimSpace(r.PathValue("gatewayID"))
	keyID := strings.TrimSpace(r.PathValue("keyID"))
	modkit.AuditResource(ctx, gwaudit.ResourceGateway, gatewayID, "")
	modkit.AuditDetail(ctx, "keyId", keyID)

	if err := c.keys.Cancel(ctx, ouID, gatewayID, keyID); err != nil {
		logger.GetLogger(ctx).Error("CancelGatewaySpanKey: failed to cancel a gateway key", "error", err)
		writeSpanKeyError(w, err, "Failed to cancel the gateway key")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SyncAfter runs h, then rewrites the gateway keys file, so a deleted gateway's keys go at once.
func (c *gatewaySpanKeyController) SyncAfter(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h(w, r)
		if err := c.keys.Sync(r.Context()); err != nil {
			logger.GetLogger(r.Context()).Error("Failed to rewrite the gateway keys file", "error", err)
		}
	}
}

// writeSpanKeyError maps a gateway key error to its status.
func writeSpanKeyError(w http.ResponseWriter, err error, msg string) {
	switch {
	case errors.Is(err, gwerr.ErrGatewayNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Gateway not found")
	case errors.Is(err, gwspankey.ErrKeyNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Gateway key not found")
	default:
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, msg)
	}
}
