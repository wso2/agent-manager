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
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// AgentTokenController serves the public keys of the service's signing key.
type AgentTokenController interface {
	// GetJWKS handles the JWKS endpoint request
	GetJWKS(w http.ResponseWriter, r *http.Request)
}

type agentTokenController struct {
	tokenService services.AgentTokenManagerService
}

// NewAgentTokenController creates a new AgentTokenController instance
func NewAgentTokenController(tokenService services.AgentTokenManagerService) AgentTokenController {
	return &agentTokenController{
		tokenService: tokenService,
	}
}

// GetJWKS handles GET /auth/external/jwks.json
func (c *agentTokenController) GetJWKS(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	log.Info("GetJWKS request received")

	jwks, err := c.tokenService.GetJWKS(ctx)
	if err != nil {
		log.Error("GetJWKS: failed to get JWKS", "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to retrieve JWKS")
		return
	}

	log.Info("GetJWKS: JWKS retrieved successfully", "keyCount", len(jwks.Keys))

	httpx.WriteSuccessResponse(w, http.StatusOK, jwks)
}
