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
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspankey"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// GatewaySpanKeyController serves a gateway's gateway keys, the pass it sends spans with.
type GatewaySpanKeyController interface {
	MakeGatewaySpanKey(w http.ResponseWriter, r *http.Request)
	ListGatewaySpanKeys(w http.ResponseWriter, r *http.Request)
	CancelGatewaySpanKey(w http.ResponseWriter, r *http.Request)
	// CancelDeletedAfter runs h, then cancels the keys of the gateways that are gone.
	CancelDeletedAfter(h http.HandlerFunc) http.HandlerFunc
}

// GatewaySpanKeyService is what the controller needs of the gateway key service.
type GatewaySpanKeyService interface {
	Make(ctx context.Context, orgID, gatewayID string) (gwspankey.Made, error)
	List(ctx context.Context, orgID, gatewayID string) ([]gwspankey.Key, error)
	Cancel(ctx context.Context, orgID, gatewayID, keyID string) error
	CancelDeleted(ctx context.Context) error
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
	httpx.WriteSuccessResponse(w, http.StatusCreated, apiv2.GatewaySpanKeyResponse{
		Id: made.ID, Key: made.Key, CreatedAt: made.CreatedAt,
	})
}

// ListGatewaySpanKeys lists a gateway's keys, without the keys themselves, marking those sent over its connection.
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
	list := make([]apiv2.GatewaySpanKeyInfo, 0, len(keys))
	for _, k := range keys {
		list = append(list, apiv2.GatewaySpanKeyInfo{Id: k.ID, CreatedAt: k.CreatedAt, SentOverConnection: k.Sent})
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv2.GatewaySpanKeyListResponse{Count: int32(len(list)), List: list})
}

// CancelGatewaySpanKey cancels a gateway key: once the observability data plane takes the cancel, the collector
// refuses its spans.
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

// CancelDeletedAfter runs h, then queues the cancel of a deleted gateway's keys at once; the gateway keys round
// queues any it misses.
func (c *gatewaySpanKeyController) CancelDeletedAfter(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h(w, r)
		if err := c.keys.CancelDeleted(r.Context()); err != nil {
			logger.GetLogger(r.Context()).Error("Failed to cancel a deleted gateway's gateway keys", "error", err)
		}
	}
}

// observabilityModule is the module that signs and cancels gateway keys.
const observabilityModule = "observability"

// writeSpanKeyError maps a gateway key error to its status.
func writeSpanKeyError(w http.ResponseWriter, err error, msg string) {
	switch {
	case errors.Is(err, gwerr.ErrGatewayNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Gateway not found")
	case errors.Is(err, gwspankey.ErrKeyNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "Gateway key not found")
	case errors.Is(err, gwspankey.ErrObservabilityOff):
		// As the core answers for an operation whose module is off, naming the module gateway keys need.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"code":    "module_disabled",
			"module":  observabilityModule,
			"message": "The observability module is not on in this deployment: it makes and cancels gateway keys.",
		})
	case errors.Is(err, spankeyv1.ErrNoPlane):
		httpx.WriteErrorResponse(w, http.StatusConflict,
			"No observability plane serves this organization: connect or join one on the Observability plane page")
	case errors.Is(err, spankeyv1.ErrNoAnswer):
		w.Header().Set("Retry-After", "5")
		httpx.WriteErrorResponse(w, http.StatusServiceUnavailable,
			"The observability data plane didn't answer; check that observability-query is running and try again")
	case errors.Is(err, spankeyv1.ErrBusy):
		w.Header().Set("Retry-After", "5")
		httpx.WriteErrorResponse(w, http.StatusTooManyRequests, "Too many keys are waiting for this organization; try again")
	default:
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, msg)
	}
}
