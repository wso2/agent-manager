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
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// recordGatewayAuthFailure records a rejected gateway api-key.
//
// The internal server has no JWT middleware, so its authentication happens
// inside each handler. Without this a gateway-credential brute force would
// leave no signal anywhere: these keys grant access to every API key the
// gateway is entitled to sync. The presented key is never recorded, only
// whether one was supplied and why it was refused; the core rate-limits the
// records per source and reason.
func recordGatewayAuthFailure(r *http.Request, reason, gatewayID string) {
	modkit.AuditInternalCaller(r.Context(), modkit.InternalCaller{
		Kind: gwaudit.ResourceGateway, ID: gatewayID, AuthMethod: "api-key",
		Refused: reason, CredentialPresent: r.Header.Get("api-key") != "",
	})
}

// authenticateGateway resolves the gateway behind an internal-API request.
//
// Every internal handler repeated this block; centralising it is what gives the
// rejection path a single place to be recorded. It writes the HTTP error itself
// and reports whether the caller may continue.
func (c *gatewayInternalController) authenticateGateway(
	w http.ResponseWriter,
	r *http.Request,
	operation string,
) (gatewayIdentity, bool) {
	gateway, _, ok := callerGateway(w, r, c.gatewayService, operation)
	if !ok {
		return gatewayIdentity{}, false
	}
	return gatewayIdentity{ID: gateway.UUID.String(), OUID: gateway.OUID}, true
}

// callerGateway resolves the gateway calling an internal route: from its
// verified workload token on a workload route (below /m/ai-gateway/internal),
// else from its api-key, which it also returns. It writes the 401 itself and
// reports whether the caller may continue.
func callerGateway(
	w http.ResponseWriter,
	r *http.Request,
	gateways *gwsvc.PlatformGatewayService,
	operation string,
) (*gwmodels.PlatformGateway, string, bool) {
	log := logger.GetLogger(r.Context())
	clientIP := httpx.ClientIP(r)

	if wl, ok := modkit.WorkloadFrom(r.Context()); ok {
		gateway, err := gateways.VerifyWorkload(wl)
		if err != nil {
			log.Warn("Workload authentication failed", "ip", clientIP, "operation", operation, "subject", wl.Subject, "error", err)
			http.Error(w, "The workload token names no gateway", http.StatusUnauthorized)
			return nil, "", false
		}
		modkit.AuditInternalCaller(r.Context(), modkit.InternalCaller{
			Kind: gwaudit.ResourceGateway, ID: gateway.UUID.String(), AuthMethod: "workload-token",
		})
		return gateway, "", true
	}

	apiKey := r.Header.Get("api-key")
	if apiKey == "" {
		log.Warn("Unauthorized access attempt - Missing API key", "ip", clientIP, "operation", operation)
		recordGatewayAuthFailure(r, "missing-api-key", "")
		http.Error(w, "API key is required. Provide 'api-key' header.", http.StatusUnauthorized)
		return nil, "", false
	}

	gateway, err := gateways.VerifyToken(r.Context(), apiKey)
	if err != nil {
		log.Warn("Authentication failed", "ip", clientIP, "operation", operation, "error", err)
		recordGatewayAuthFailure(r, "invalid-api-key", "")
		http.Error(w, "Invalid or expired API key", http.StatusUnauthorized)
		return nil, "", false
	}

	// Name the caller now that it is known. The coverage envelope is emitted
	// after the handler returns and coalesces per caller; until this point the
	// request carries only an address, which cannot tell two gateways apart.
	modkit.AuditInternalCaller(r.Context(), modkit.InternalCaller{Kind: gwaudit.ResourceGateway, ID: gateway.UUID.String(), AuthMethod: "api-key"})

	return gateway, apiKey, true
}

// gatewayIdentity is the subset of an authenticated gateway the internal
// handlers and their audit records need.
type gatewayIdentity struct {
	ID   string
	OUID string
}
