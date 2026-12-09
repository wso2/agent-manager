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
	"encoding/json"
	"errors"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// AgentTokenController defines the interface for agent token operations
type AgentTokenController interface {
	// GenerateToken handles the token generation request
	GenerateToken(w http.ResponseWriter, r *http.Request)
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

// GenerateToken handles POST /agents/{agentName}/token
func (c *agentTokenController) GenerateToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	// Extract path parameters
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)

	log.Info(
		"GenerateToken request received",
		"ouID", ouID,
		"projName", projName,
		"agentName", agentName,
	)

	// Extract OrgId from the caller's JWT claims
	callerClaims := jwtassertion.GetTokenClaims(ctx)
	if callerClaims == nil || callerClaims.OuId == "" {
		log.Error("GenerateToken: missing organization identity in caller token")
		httpx.WriteErrorResponse(w, http.StatusForbidden, "missing organization identity")
		return
	}

	// Parse optional query parameters
	environment := r.URL.Query().Get("environment")

	// Parse optional request body
	var tokenRequest apiv1.TokenRequest
	if r.Body != nil && r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&tokenRequest); err != nil {
			log.Error("GenerateToken: failed to parse request body", "error", err)
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
			return
		}
	}

	// Build service request
	var expiresIn string
	if tokenRequest.ExpiresIn != nil {
		expiresIn = *tokenRequest.ExpiresIn
	}

	req := services.GenerateTokenRequest{
		OrgName:     ouID,
		ProjectName: projName,
		AgentName:   agentName,
		Environment: environment,
		ExpiresIn:   expiresIn,
		OrgId:       callerClaims.OuId,
	}

	// Generate token
	tokenResponse, err := c.tokenService.GenerateToken(ctx, req)
	if err != nil {
		log.Error("GenerateToken: failed to generate token", "error", err)
		// Check for specific error types using errors.Is()
		if errors.Is(err, utils.ErrOrganizationNotFound) {
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Organization not found")
			return
		}
		if errors.Is(err, utils.ErrProjectNotFound) {
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Project not found")
			return
		}
		if errors.Is(err, utils.ErrAgentNotFound) {
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent not found")
			return
		}
		if errors.Is(err, utils.ErrEnvironmentNotFound) {
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Environment not found")
			return
		}
		if errors.Is(err, httpx.ErrInvalidInput) {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, err.Error())
			return
		}
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to generate token")
		return
	}

	log.Info(
		"GenerateToken: token generated successfully",
		"agentName", agentName,
		"expiresAt", tokenResponse.ExpiresAt,
	)

	httpx.WriteSuccessResponse(w, http.StatusOK, tokenResponse)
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
