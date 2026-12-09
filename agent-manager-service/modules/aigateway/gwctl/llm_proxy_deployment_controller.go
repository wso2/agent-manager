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
	"errors"
	"log/slog"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// LLMProxyDeploymentController defines interface for LLM proxy deployment HTTP handlers
type LLMProxyDeploymentController interface {
	RestoreLLMProxyDeployment(w http.ResponseWriter, r *http.Request)
	GetLLMProxyDeployments(w http.ResponseWriter, r *http.Request)
	DeployLLMProxy(w http.ResponseWriter, r *http.Request)
	UndeployLLMProxy(w http.ResponseWriter, r *http.Request)
}

type llmProxyDeploymentController struct {
	deploymentService *gwsvc.LLMProxyDeploymentService
}

// NewLLMProxyDeploymentController creates a new LLM proxy deployment controller
func NewLLMProxyDeploymentController(
	deploymentService *gwsvc.LLMProxyDeploymentService,
) LLMProxyDeploymentController {
	return &llmProxyDeploymentController{
		deploymentService: deploymentService,
	}
}

func (c *llmProxyDeploymentController) RestoreLLMProxyDeployment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	// Parse query parameters
	deploymentID := r.URL.Query().Get("deploymentId")
	gatewayID := r.URL.Query().Get("gatewayId")

	log.Info("RestoreLLMProxyDeployment: starting", "ouID", ouID, "proxyID", proxyID,
		"deploymentID", deploymentID, "gatewayID", gatewayID)

	log.Info("RestoreLLMProxyDeployment: organization resolved", "ouID", ouID)

	if proxyID == "" {
		log.Error("RestoreLLMProxyDeployment: proxy ID is empty", "ouID", ouID)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "LLM proxy ID is required")
		return
	}
	if deploymentID == "" {
		log.Error("RestoreLLMProxyDeployment: deployment ID is empty", "ouID", ouID, "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "deploymentId query parameter is required")
		return
	}
	if gatewayID == "" {
		log.Error("RestoreLLMProxyDeployment: gateway ID is empty", "ouID", ouID, "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "gatewayId query parameter is required")
		return
	}

	if err := c.deploymentService.RequireUserManaged(ctx, proxyID, ouID); err != nil {
		writeUserManagedProxyError(w, log, "RestoreLLMProxyDeployment", proxyID, err)
		return
	}

	log.Info("RestoreLLMProxyDeployment: calling service layer", "ouID", ouID, "proxyID", proxyID,
		"deploymentID", deploymentID, "gatewayID", gatewayID)

	deployment, err := c.deploymentService.RestoreLLMProxyDeployment(proxyID, deploymentID, gatewayID, ouID)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrContextInUse):
			log.Warn("RestoreLLMProxyDeployment: context in use on the gateway", "ouID", ouID, "error", err)
			httpx.WriteErrorResponseWithReason(w, http.StatusConflict, gwerr.ErrContextInUse.Error(), err.Error(),
				gwerr.ErrCodeContextInUse)
			return
		case errors.Is(err, gwerr.ErrLLMProxyNotFound):
			log.Warn("RestoreLLMProxyDeployment: proxy not found", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
			return
		case errors.Is(err, gwerr.ErrDeploymentNotFound):
			log.Warn("RestoreLLMProxyDeployment: deployment not found", "ouID", ouID, "proxyID", proxyID, "deploymentID", deploymentID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Deployment not found")
			return
		case errors.Is(err, gwerr.ErrGatewayNotFound):
			log.Warn("RestoreLLMProxyDeployment: gateway not found", "ouID", ouID, "gatewayID", gatewayID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Gateway not found")
			return
		case errors.Is(err, gwerr.ErrDeploymentAlreadyDeployed):
			log.Warn("RestoreLLMProxyDeployment: deployment already deployed", "ouID", ouID, "proxyID", proxyID, "deploymentID", deploymentID)
			httpx.WriteErrorResponse(w, http.StatusConflict, "Cannot restore the deployment the gateway is already deploying or serving")
			return
		case errors.Is(err, gwerr.ErrGatewayIDMismatch):
			log.Error("RestoreLLMProxyDeployment: gateway ID mismatch", "ouID", ouID, "proxyID", proxyID, "deploymentID", deploymentID, "gatewayID", gatewayID)
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Deployment is bound to a different gateway")
			return
		default:
			log.Error("RestoreLLMProxyDeployment: failed to restore", "ouID", ouID, "proxyID", proxyID, "deploymentID", deploymentID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to restore deployment")
			return
		}
	}

	log.Info("RestoreLLMProxyDeployment: restored successfully", "ouID", ouID, "proxyID", proxyID, "deploymentID", deploymentID)

	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.ConvertModelToSpecLLMDeploymentResponse(deployment))
}

// writeUserManagedProxyError answers a public change to a proxy AMS manages for an agent or monitor with 409, and a
// failed ownership check with 500.
func writeUserManagedProxyError(w http.ResponseWriter, log *slog.Logger, handler, proxyID string, err error) {
	if errors.Is(err, gwerr.ErrLLMProxyManagedByAMS) {
		log.Warn(handler+": proxy is managed by an agent or monitor", "proxyID", proxyID)
		httpx.WriteErrorResponse(w, http.StatusConflict, gwerr.ErrLLMProxyManagedByAMS.Error())
		return
	}
	log.Error(handler+": failed to check proxy ownership", "proxyID", proxyID, "error", err)
	httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to check LLM proxy ownership")
}

func (c *llmProxyDeploymentController) GetLLMProxyDeployments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := modkit.OrgID(r.Context())
	proxyID := r.PathValue(gwutil.PathParamProxyId)

	// Parse optional query parameters
	gatewayID := r.URL.Query().Get("gatewayId")
	status := r.URL.Query().Get("status")

	log.Info("GetLLMProxyDeployments: starting", "ouID", ouID, "proxyID", proxyID,
		"gatewayID", gatewayID, "status", status)

	log.Info("GetLLMProxyDeployments: organization resolved", "ouID", ouID)

	if proxyID == "" {
		log.Error("GetLLMProxyDeployments: proxy ID is empty", "ouID", ouID)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "LLM proxy ID is required")
		return
	}

	var gatewayIDPtr *string
	if gatewayID != "" {
		gatewayIDPtr = &gatewayID
	}
	var statusPtr *string
	if status != "" {
		statusPtr = &status
	}

	log.Info("GetLLMProxyDeployments: calling service layer", "ouID", ouID, "proxyID", proxyID,
		"hasGatewayFilter", gatewayIDPtr != nil, "hasStatusFilter", statusPtr != nil)

	deployments, err := c.deploymentService.GetLLMProxyDeployments(proxyID, ouID, gatewayIDPtr, statusPtr)
	if err != nil {
		switch {
		case errors.Is(err, gwerr.ErrLLMProxyNotFound):
			log.Warn("GetLLMProxyDeployments: proxy not found", "ouID", ouID, "proxyID", proxyID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "LLM proxy not found")
			return
		case errors.Is(err, gwerr.ErrInvalidDeploymentStatus):
			log.Error("GetLLMProxyDeployments: invalid status", "ouID", ouID, "proxyID", proxyID, "status", status)
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid deployment status")
			return
		default:
			log.Error("GetLLMProxyDeployments: failed to get deployments", "ouID", ouID, "proxyID", proxyID, "error", err)
			httpx.WriteErrorResponse(w, http.StatusInternalServerError, "Failed to retrieve deployments")
			return
		}
	}

	log.Info("GetLLMProxyDeployments: retrieved successfully", "ouID", ouID, "proxyID", proxyID, "count", len(deployments))

	httpx.WriteSuccessResponse(w, http.StatusOK, gwconv.ConvertModelToSpecLLMDeploymentResponses(deployments))
}
