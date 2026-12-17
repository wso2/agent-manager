// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/growthanalytics"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

type AgentController interface {
	ListAgents(w http.ResponseWriter, r *http.Request)
	GetAgent(w http.ResponseWriter, r *http.Request)
	CreateAgent(w http.ResponseWriter, r *http.Request)
	UpdateAgentBasicInfo(w http.ResponseWriter, r *http.Request)
	DeleteAgent(w http.ResponseWriter, r *http.Request)
	GenerateName(w http.ResponseWriter, r *http.Request)
	GetAgentIdentity(w http.ResponseWriter, r *http.Request)
	RegenerateAgentIdentitySecret(w http.ResponseWriter, r *http.Request)
	RevokeAgentIdentitySecret(w http.ResponseWriter, r *http.Request)
	ProvisionAgentIdentity(w http.ResponseWriter, r *http.Request)
	RetryAgentIdentityProvisioning(w http.ResponseWriter, r *http.Request)
	GetAgentRoles(w http.ResponseWriter, r *http.Request)
	GetAgentGroups(w http.ResponseWriter, r *http.Request)
}

type agentController struct {
	agentService  services.AgentManagerService
	eventsCleaner services.EventsCleaner
}

// NewAgentController returns a new AgentController instance.
func NewAgentController(
	agentService services.AgentManagerService,
	eventsCleaner services.EventsCleaner,
) AgentController {
	return &agentController{
		agentService:  agentService,
		eventsCleaner: eventsCleaner,
	}
}

// HandleCommonErrors checks for common resource errors and writes appropriate responses.
// If no common error matches, writes an internal server error with the provided fallback message.
// HandleCommonErrors writes the HTTP error response for the sentinel errors the agent services
// return, and a 500 with fallbackMsg for anything else.
func HandleCommonErrors(w http.ResponseWriter, err error, fallbackMsg string) {
	if writeIfNotImplemented(w, err) {
		return
	}
	// A module hook rejected the change, with a status and message for the caller.
	var rejected *modkit.Error
	if errors.As(err, &rejected) {
		httpx.WriteErrorResponse(w, rejected.Status, rejected.Message)
		return
	}
	switch {
	// A ValidationError raised below the controller (e.g. a stored agent kind
	// version that can't be written as a label) is still a client-side problem —
	// report it as a 400 naming the offending value instead of letting it reach
	// the generic 500 fallback.
	//
	// Keep this FIRST: a ValidationError may also match a classification
	// sentinel (httpx.NewInvalidInputError sets ErrInvalidInput), and the
	// sentinel cases below relabel the response with a generic bucket message.
	// Moving this case down silently replaces every such error's own
	// user-facing Message with "Invalid input provided".
	case httpx.IsValidationError(err) != nil:
		httpx.WriteValidationErrorResponse(w, err)

	// Not found errors
	case errors.Is(err, utils.ErrOrganizationNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"Organization not found", err.Error(), utils.ErrCodeOrganizationNotFound)
	case errors.Is(err, utils.ErrProjectNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"Project not found", err.Error(), utils.ErrCodeProjectNotFound)
	case errors.Is(err, utils.ErrAgentNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"Agent not found", err.Error(), utils.ErrCodeAgentNotFound)
	case errors.Is(err, utils.ErrEnvironmentNotFound):
		httpx.WriteErrorResponseWithReason(w, http.StatusNotFound,
			"Environment not found", err.Error(), utils.ErrCodeEnvironmentNotFound)
	case errors.Is(err, utils.ErrAgentAlreadyExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Agent already exists", err.Error(), utils.ErrCodeAgentAlreadyExists)
	case errors.Is(err, utils.ErrOrphanedAgentConfigsExist):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Configurations from a deleted agent with this name still exist", err.Error(), httpx.ErrCodeConflict)
	case errors.Is(err, utils.ErrProjectAlreadyExists):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Project already exists", err.Error(), utils.ErrCodeProjectAlreadyExists)
	case errors.Is(err, utils.ErrProjectHasAssociatedAgents):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Project has associated agents", err.Error(), httpx.ErrCodeConflict)
	case errors.Is(err, utils.ErrSecretPathConflict):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Secret path conflict", err.Error(), httpx.ErrCodeConflict)
	case errors.Is(err, utils.ErrResourceBeingDeleted):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"A resource with this name is still being deleted", err.Error(), httpx.ErrCodeConflict)
	// The reason never names the other agent: it may be in a project the caller can't see.
	case errors.Is(err, utils.ErrAgentIdentityConflict):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Another agent already uses this identity",
			"Each agent needs its own claim values; these match an agent already registered", httpx.ErrCodeConflict)
	case errors.Is(err, utils.ErrAgentAccessDecidedByIdP):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"This agent's access is decided by its identity provider; the control plane issues no credentials for it",
			err.Error(), httpx.ErrCodeConflict)
	case errors.Is(err, utils.ErrAgentIDProviderChanged):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"The identity provider for AgentID changed; check it and try again", err.Error(), httpx.ErrCodeConflict)
	case errors.Is(err, utils.ErrAgentHasAMPCredentials):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"This agent has a control-plane identity; create a new agent with a trusted identity provider instead", err.Error(), httpx.ErrCodeConflict)
	// Generic conflict catch-all: any unclassified conflict (e.g. a raw "already exists"
	//) is a 409, never a 500. Keep this after the specific conflict cases
	// above so they win; err.Error() carries the detail in the response reason.
	case errors.Is(err, httpx.ErrConflict):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Conflict", err.Error(), httpx.ErrCodeConflict)

	// Bad request errors
	case errors.Is(err, httpx.ErrInvalidInput):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest,
			"Invalid input provided", err.Error(), httpx.ErrCodeValidation)
	case errors.Is(err, utils.ErrImmutableFieldChange):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest,
			"Cannot modify immutable field", err.Error(), utils.ErrCodeImmutableField)
	case errors.Is(err, httpx.ErrBadRequest):
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest,
			"Bad request", err.Error(), httpx.ErrCodeBadRequest)
	case errors.Is(err, utils.ErrEnvironmentHasNoGateway):
		httpx.WriteErrorResponseWithReason(w, http.StatusConflict,
			"Environment has no ingress gateway", err.Error(), utils.ErrCodeEnvironmentHasNoGateway)

	// Authorization errors
	case errors.Is(err, httpx.ErrUnauthorized):
		httpx.WriteErrorResponseWithReason(w, http.StatusUnauthorized,
			"Unauthorized", err.Error(), httpx.ErrCodeUnauthorized)
	case errors.Is(err, httpx.ErrForbidden):
		httpx.WriteErrorResponseWithReason(w, http.StatusForbidden,
			"Forbidden", err.Error(), httpx.ErrCodeForbidden)

	// Service unavailable
	case errors.Is(err, httpx.ErrServiceUnavailable):
		httpx.WriteErrorResponseWithReason(w, http.StatusServiceUnavailable,
			"Service temporarily unavailable", err.Error(), httpx.ErrCodeServiceUnavailable)
	case errors.Is(err, audit.ErrRecorderUnavailable):
		// A fail-closed service refused to act unrecorded; nothing was changed.
		httpx.WriteErrorResponseWithReason(w, http.StatusServiceUnavailable,
			"The audit trail is unavailable, so the change was not made", "", httpx.ErrCodeServiceUnavailable)

	default:
		httpx.WriteErrorResponseWithReason(w, http.StatusInternalServerError,
			fallbackMsg, "Internal server error", httpx.ErrCodeInternalError)
	}
}

func (c *agentController) GetAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	// Extract path parameters
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)

	agent, err := c.agentService.GetAgent(ctx, ouID, projName, agentName)
	if err != nil {
		log.Error("GetAgent: failed to get agent", "error", err)
		HandleCommonErrors(w, err, "Failed to get agent")
		return
	}

	httpx.WriteSuccessResponse(w, http.StatusOK, agentDocument(agent))
}

func (c *agentController) ListAgents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	// Extract path parameters
	ouID := middleware.OUIDFromRequest(r)
	// Optional: without a project the list spans every project in the org.
	projName := r.URL.Query().Get(utils.QueryParamProject)

	limit, offset, labelFilter, ok := parseAgentListQuery(w, r, "ListAgents")
	if !ok {
		return
	}

	agents, total, err := c.agentService.ListAgents(ctx, ouID, projName, labelFilter, limit, offset)
	if err != nil {
		log.Error("ListAgents: failed to list agents", "error", err)
		HandleCommonErrors(w, err, "Failed to list agents")
		return
	}

	httpx.WriteSuccessResponse(w, http.StatusOK, agentList(agents, limit, offset, total))
}

// parseAgentListQuery reads the limit, offset and label parameters an agent
// listing takes. When one is invalid it writes the 400 and returns ok false.
// op names the operation in the log.
func parseAgentListQuery(w http.ResponseWriter, r *http.Request, op string) (limit, offset int32, labelFilter map[string]string, ok bool) {
	log := logger.GetLogger(r.Context())
	limitStr := r.URL.Query().Get("limit")
	if limitStr == "" {
		limitStr = strconv.Itoa(utils.DefaultLimit)
	}
	offsetStr := r.URL.Query().Get("offset")
	if offsetStr == "" {
		offsetStr = strconv.Itoa(utils.DefaultOffset)
	}

	l, err := strconv.Atoi(limitStr)
	if err != nil || l < utils.MinLimit || l > maxAgentListLimit {
		log.Error(op+": invalid limit parameter", "limit", limitStr)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, fmt.Sprintf("Invalid limit parameter: must be between %d and %d", utils.MinLimit, maxAgentListLimit))
		return 0, 0, nil, false
	}

	o, err := strconv.Atoi(offsetStr)
	if err != nil || o < utils.MinOffset {
		log.Error(op+": invalid offset parameter", "offset", offsetStr)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, fmt.Sprintf("Invalid offset parameter: must be %d or greater", utils.MinOffset))
		return 0, 0, nil, false
	}

	labelFilter, err = utils.ParseLabelSelectors(r.URL.Query()["label"])
	if err != nil {
		log.Debug(op+": invalid label parameter", "error", err)
		httpx.WriteValidationErrorResponse(w, err)
		return 0, 0, nil, false
	}
	return int32(l), int32(o), labelFilter, true
}

func (c *agentController) CreateAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	// Extract path parameters
	ouID := middleware.OUIDFromRequest(r)

	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		log.Error("CreateAgent: failed to read request body", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	doc, payload, err := agentCreateFromDocument(body)
	if err != nil {
		log.Error("CreateAgent: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	projName := modkit.ProjectOf(doc.Metadata.Annotations)
	events.SetProject(ctx, projName)

	// Hosted agents need an agent runtime; refuse them before validating the
	// fields only they carry.
	if payload.Provisioning.Type == string(utils.InternalAgent) {
		httpx.WriteErrorResponse(w, http.StatusNotImplemented, "Only external agents can be created in this deployment")
		return
	}
	if err := utils.ValidateAgentCreatePayload(payload); err != nil {
		log.Error("CreateAgent: invalid agent payload", "error", err)
		httpx.WriteValidationErrorResponse(w, err)
		return
	}

	growthanalytics.SetDimension(ctx, "creation_method", "external")

	if err := c.agentService.CreateAgent(ctx, ouID, projName, &payload); err != nil {
		log.Error("CreateAgent: failed to create agent", "error", err)
		HandleCommonErrors(w, err, "Failed to create agent")
		return
	}
	created := &models.AgentResponse{
		Name:         payload.Name,
		DisplayName:  payload.DisplayName,
		Description:  utils.StrPointerAsStr(payload.Description, ""),
		ProjectName:  projName,
		Provisioning: models.Provisioning{Type: payload.Provisioning.Type},
		CreatedAt:    time.Now(),
	}
	if payload.AgentType != nil {
		created.Type = models.AgentType{Type: payload.AgentType.Type, SubType: payload.AgentType.GetSubType()}
	}
	if payload.Labels != nil {
		created.Labels = *payload.Labels
	}

	httpx.WriteSuccessResponse(w, http.StatusAccepted, agentDocument(created))
}

func (c *agentController) UpdateAgentBasicInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	// Extract path parameters
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)

	body, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes))
	if err != nil {
		log.Error("UpdateAgent: failed to read request body", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	stored, err := c.agentService.GetAgent(ctx, ouID, projName, agentName)
	if err != nil {
		log.Error("UpdateAgent: failed to read the agent", "error", err)
		HandleCommonErrors(w, err, "Failed to update agent")
		return
	}
	payload, identity, err := agentUpdateFromDocument(body, stored)
	if err != nil {
		log.Error("UpdateAgent: invalid document", "error", err)
		writeDocumentError(w, err)
		return
	}
	if err := utils.ValidateAgentBasicInfoUpdatePayload(payload); err != nil {
		httpx.WriteValidationErrorResponse(w, err)
		return
	}

	agent, err := c.agentService.UpdateAgentBasicInfo(ctx, ouID, projName, agentName, &payload, identity)
	if err != nil {
		log.Error("UpdateAgent: failed to update agent", "error", err)
		HandleCommonErrors(w, err, "Failed to update agent")
		return
	}

	httpx.WriteSuccessResponse(w, http.StatusOK, agentDocument(agent))
}

func (c *agentController) DeleteAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)

	err := c.agentService.DeleteAgent(ctx, ouID, projName, agentName)
	if err != nil {
		log.Error("DeleteAgent: failed to delete agent", "error", err)
		HandleCommonErrors(w, err, "Failed to delete agent")
		return
	}
	if c.eventsCleaner != nil {
		c.eventsCleaner.RemoveForAgent(ctx, ouID, projName, agentName)
	}
	httpx.WriteSuccessResponse(w, http.StatusNoContent, "")
}

func (c *agentController) GenerateName(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	// Extract path parameters
	ouID := middleware.OUIDFromRequest(r)
	// Parse and validate request body
	var payload apiv1.ResourceNameRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		log.Error("GenerateName: failed to decode request body", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	err := utils.ValidateResourceNameRequest(payload)
	if err != nil {
		log.Error("GenerateName: invalid resource name payload", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid resource name payload")
		return
	}

	candidateName, err := c.agentService.GenerateName(ctx, ouID, payload)
	if err != nil {
		log.Error("GenerateAgentName: failed to generate agent name", "error", err)
		HandleCommonErrors(w, err, "Failed to check agent name availability")
		return
	}

	response := &apiv1.ResourceNameResponse{
		Name:         candidateName,
		DisplayName:  payload.DisplayName,
		ResourceType: payload.ResourceType,
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, response)
}

// GetAgentIdentity handles GET /orgs/{orgName}/projects/{projName}/agents/{agentName}/identities
//
// Returns the agent's AgentID binding for every environment in this project's
// deployment pipeline. A safe, side-effect-free read: it never returns or
// destroys a secret; use RegenerateAgentIdentitySecret to obtain a secret for
// an External agent.
//
// An optional ?environment= query parameter filters the result down to that
// one binding — still returned as an array (0 or 1 elements), so the response
// shape stays consistent whether or not the filter is applied.
func (c *agentController) GetAgentIdentity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	orgName := middleware.OrgHandleFromRequest(r)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)
	environment := r.URL.Query().Get("environment")

	views, err := c.agentService.GetAgentIdentity(ctx, ouID, projName, agentName)
	if err != nil {
		log.Error("GetAgentIdentity: failed to get agent identity", "orgName", orgName, "agentName", agentName, "error", err)
		HandleCommonErrors(w, err, "Failed to get agent identity")
		return
	}

	if views == nil {
		views = []models.AgentIdentityEnvironmentView{}
	}
	if environment != "" {
		filtered := make([]models.AgentIdentityEnvironmentView, 0, 1)
		for _, v := range views {
			if v.EnvironmentName == environment {
				filtered = append(filtered, v)
				break
			}
		}
		views = filtered
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, views)
}

// RegenerateAgentIdentitySecret handles
// POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/identities
//
// Rotates the AgentID secret for one environment. The target environment is
// passed in the request body (POST parameters live in the body, not the query
// string — unlike the GET/PUT/DELETE identity endpoints, which take
// ?environment= since they have no body). The new secret is included in the
// response for both Internal and External agents.
func (c *agentController) RegenerateAgentIdentitySecret(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	orgName := middleware.OrgHandleFromRequest(r)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)

	var payload models.AgentIdentityActionRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		log.Error("RegenerateAgentIdentitySecret: failed to decode request body", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	// An absent environment means the organization's only one.
	envID := models.EnvironmentOrDefault(payload.Environment)

	log.Info("RegenerateAgentIdentitySecret: starting", "orgName", orgName, "agentName", agentName, "envID", envID)

	attempt, ok := BeginAuditOrFail(
		w, r, "RegenerateAgentIdentitySecret", "Failed to regenerate agent identity secret", audit.ActionAgentIdentityRegenerateSecret,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgentIdentity, agentName, agentName),
		audit.Project(projName),
		audit.Environment(envID),
		audit.Detail("agentName", agentName),
		audit.Detail("environment", envID),
	)
	if !ok {
		return
	}

	resp, err := c.agentService.RegenerateAgentIdentitySecret(ctx, ouID, projName, agentName, envID)
	if err != nil {
		attempt.Complete(ctx, err)
		if errors.Is(err, utils.ErrAgentIdentityNotProvisioned) {
			log.Warn("RegenerateAgentIdentitySecret: identity not yet provisioned", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent identity not yet provisioned for this environment")
			return
		}
		if errors.Is(err, utils.ErrAgentAccessDecidedByIdP) {
			// Expected: the control plane issues no credentials for such an agent. Not an error.
			log.Warn("RegenerateAgentIdentitySecret: refused, the agent's access is decided by its identity provider", "orgName", orgName, "agentName", agentName)
			HandleCommonErrors(w, err, "Failed to regenerate agent identity secret")
			return
		}
		log.Error("RegenerateAgentIdentitySecret: failed to regenerate secret", "orgName", orgName, "agentName", agentName, "envID", envID, "error", err)
		HandleCommonErrors(w, err, "Failed to regenerate agent identity secret")
		return
	}

	attempt.Complete(ctx, nil)
	log.Info("RegenerateAgentIdentitySecret: secret regenerated successfully", "orgName", orgName, "agentName", agentName, "envID", envID)
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// RevokeAgentIdentitySecret handles
// DELETE /orgs/{orgName}/projects/{projName}/agents/{agentName}/identities?environment={envID}
//
// Invalidates the AgentID secret for one environment. Never returns a usable
// secret — an explicit regenerate afterward is required to restore access.
func (c *agentController) RevokeAgentIdentitySecret(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	orgName := middleware.OrgHandleFromRequest(r)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)
	// An absent environment means the organization's only one.
	envID := models.EnvironmentOrDefault(r.URL.Query().Get("environment"))

	log.Info("RevokeAgentIdentitySecret: starting", "orgName", orgName, "agentName", agentName, "envID", envID)

	attempt, ok := BeginAuditOrFail(
		w, r, "RevokeAgentIdentitySecret", "Failed to revoke agent identity secret", audit.ActionAgentIdentityRevokeSecret,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgentIdentity, agentName, agentName),
		audit.Project(projName),
		audit.Environment(envID),
		audit.Detail("agentName", agentName),
		audit.Detail("environment", envID),
	)
	if !ok {
		return
	}

	resp, err := c.agentService.RevokeAgentIdentitySecret(ctx, ouID, projName, agentName, envID)
	if err != nil {
		attempt.Complete(ctx, err)
		if errors.Is(err, utils.ErrAgentIdentityNotProvisioned) {
			log.Warn("RevokeAgentIdentitySecret: identity not yet provisioned", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent identity not yet provisioned for this environment")
			return
		}
		if errors.Is(err, utils.ErrAgentAccessDecidedByIdP) {
			log.Warn("RevokeAgentIdentitySecret: access is decided by the identity provider", "agentName", agentName)
		} else {
			log.Error("RevokeAgentIdentitySecret: failed to revoke secret", "orgName", orgName, "agentName", agentName, "envID", envID, "error", err)
		}
		HandleCommonErrors(w, err, "Failed to revoke agent identity secret")
		return
	}

	attempt.Complete(ctx, nil)
	log.Info("RevokeAgentIdentitySecret: secret revoked successfully", "orgName", orgName, "agentName", agentName, "envID", envID)
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// ProvisionAgentIdentity handles
// PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}/identities?environment={envID}
//
// Provisions an AgentID for an agent in an environment that doesn't have one
// yet — e.g. one created (or added to this project's pipeline) after the agent
// already existed. Idempotent (PUT semantics):
// if a binding already exists, it is left untouched and the current state is
// returned rather than provisioning again.
func (c *agentController) ProvisionAgentIdentity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	orgName := middleware.OrgHandleFromRequest(r)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)
	// An absent environment means the organization's only one.
	envID := models.EnvironmentOrDefault(r.URL.Query().Get("environment"))

	log.Info("ProvisionAgentIdentity: starting", "orgName", orgName, "agentName", agentName, "envID", envID)

	attempt, ok := BeginAuditOrFail(
		w, r, "ProvisionAgentIdentity", "Failed to provision agent identity", audit.ActionAgentIdentityProvision,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgentIdentity, agentName, agentName),
		audit.Project(projName),
		audit.Environment(envID),
		audit.Detail("agentName", agentName),
		audit.Detail("environment", envID),
	)
	if !ok {
		return
	}

	view, alreadyExisted, err := c.agentService.ProvisionAgentIdentity(ctx, ouID, projName, agentName, envID)
	if err != nil {
		attempt.Complete(ctx, err)
		if errors.Is(err, utils.ErrAgentAccessDecidedByIdP) {
			// Expected: the control plane issues no credentials for such an agent. Not an error.
			log.Warn("ProvisionAgentIdentity: refused, the agent's access is decided by its identity provider", "orgName", orgName, "agentName", agentName)
			HandleCommonErrors(w, err, "Failed to provision agent identity")
			return
		}
		log.Error("ProvisionAgentIdentity: failed to provision agent identity", "orgName", orgName, "agentName", agentName, "envID", envID, "error", err)
		HandleCommonErrors(w, err, "Failed to provision agent identity")
		return
	}

	status := http.StatusAccepted
	if alreadyExisted {
		status = http.StatusOK
	}
	// A no-op provision (the binding already existed) issues no new credential,
	// so it is recorded as a read-level notice rather than a credential change.
	if alreadyExisted {
		attempt.Complete(ctx, nil, audit.SeverityOpt(audit.SeverityNotice), audit.Detail("alreadyExisted", true))
	} else {
		attempt.Complete(ctx, nil)
	}
	log.Info("ProvisionAgentIdentity: completed", "orgName", orgName, "agentName", agentName, "envID", envID, "alreadyExisted", alreadyExisted)
	httpx.WriteSuccessResponse(w, status, view)
}

// RetryAgentIdentityProvisioning handles
// POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/identities/retry
//
// Resets a FAILED AgentID binding back to PENDING and re-attempts
// provisioning, for both Internal and External agents. The target
// environment is passed in the request body, matching
// RegenerateAgentIdentitySecret's convention for POST identity actions.
func (c *agentController) RetryAgentIdentityProvisioning(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	orgName := middleware.OrgHandleFromRequest(r)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)

	var payload models.AgentIdentityActionRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		log.Error("RetryAgentIdentityProvisioning: failed to decode request body", "error", err)
		httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	// An absent environment means the organization's only one.
	envID := models.EnvironmentOrDefault(payload.Environment)

	log.Info("RetryAgentIdentityProvisioning: starting", "orgName", orgName, "agentName", agentName, "envID", envID)

	attempt, ok := BeginAuditOrFail(
		w, r, "RetryAgentIdentityProvisioning", "Failed to retry agent identity provisioning", audit.ActionAgentIdentityRetryProvisioning,
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgentIdentity, agentName, agentName),
		audit.Project(projName),
		audit.Environment(envID),
		audit.Detail("agentName", agentName),
		audit.Detail("environment", envID),
	)
	if !ok {
		return
	}

	view, err := c.agentService.RetryAgentIdentityProvisioning(ctx, ouID, projName, agentName, envID)
	if err != nil {
		attempt.Complete(ctx, err)
		if errors.Is(err, utils.ErrAgentIdentityNotProvisioned) {
			log.Warn("RetryAgentIdentityProvisioning: identity not yet provisioned", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent identity not yet provisioned for this environment")
			return
		}
		if errors.Is(err, utils.ErrAgentIdentityRetryNotAllowed) {
			log.Warn("RetryAgentIdentityProvisioning: binding not in a failed state", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusConflict, "Agent identity binding is not in a failed state and cannot be retried")
			return
		}
		if errors.Is(err, utils.ErrAgentAccessDecidedByIdP) {
			// Expected: the control plane issues no credentials for such an agent. Not an error.
			log.Warn("RetryAgentIdentityProvisioning: refused, the agent's access is decided by its identity provider", "orgName", orgName, "agentName", agentName)
			HandleCommonErrors(w, err, "Failed to retry agent identity provisioning")
			return
		}
		log.Error("RetryAgentIdentityProvisioning: failed to retry provisioning", "orgName", orgName, "agentName", agentName, "envID", envID, "error", err)
		HandleCommonErrors(w, err, "Failed to retry agent identity provisioning")
		return
	}

	attempt.Complete(ctx, nil)
	log.Info("RetryAgentIdentityProvisioning: retry scheduled", "orgName", orgName, "agentName", agentName, "envID", envID)
	httpx.WriteSuccessResponse(w, http.StatusAccepted, view)
}

// GetAgentRoles handles
// GET /orgs/{orgName}/projects/{projName}/agents/{agentName}/roles?environment={envID}
//
// Returns the Thunder roles assigned to the agent's AgentID in one
// environment. An agent's AgentID (and its role assignments) is per
// environment, so `environment` is required — there is no single answer
// across every environment the agent is deployed to.
func (c *agentController) GetAgentRoles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	orgName := middleware.OrgHandleFromRequest(r)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)
	// An absent environment means the organization's only one.
	envID := models.EnvironmentOrDefault(r.URL.Query().Get("environment"))

	log.Info("GetAgentRoles: starting", "orgName", orgName, "agentName", agentName, "envID", envID)

	roles, err := c.agentService.GetAgentRoles(ctx, ouID, projName, agentName, envID)
	if err != nil {
		if errors.Is(err, utils.ErrAgentIdentityNotProvisioned) {
			log.Warn("GetAgentRoles: identity not yet provisioned", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent identity not yet provisioned for this environment")
			return
		}
		if errors.Is(err, thundersvc.ErrThunderNotProvisioned) {
			// The environment has no identity provider yet, so the agent holds no roles there.
			log.Warn("GetAgentRoles: the environment has no identity provider", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "The identity provider is not set up for this environment yet")
			return
		}
		log.Error("GetAgentRoles: failed to get agent roles", "orgName", orgName, "agentName", agentName, "envID", envID, "error", err)
		HandleCommonErrors(w, err, "Failed to get agent roles")
		return
	}

	log.Info("GetAgentRoles: completed", "orgName", orgName, "agentName", agentName, "envID", envID)
	httpx.WriteSuccessResponse(w, http.StatusOK, map[string]any{"roles": roles})
}

// GetAgentGroups handles
// GET /orgs/{orgName}/projects/{projName}/agents/{agentName}/groups?environment={envID}
//
// Returns the Thunder groups the agent's AgentID belongs to in one
// environment. An agent's AgentID (and its group memberships) is per
// environment, so `environment` is required — there is no single answer
// across every environment the agent is deployed to.
func (c *agentController) GetAgentGroups(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)

	orgName := middleware.OrgHandleFromRequest(r)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)
	// An absent environment means the organization's only one.
	envID := models.EnvironmentOrDefault(r.URL.Query().Get("environment"))

	log.Info("GetAgentGroups: starting", "orgName", orgName, "agentName", agentName, "envID", envID)

	groups, err := c.agentService.GetAgentGroups(ctx, ouID, projName, agentName, envID)
	if err != nil {
		if errors.Is(err, utils.ErrAgentIdentityNotProvisioned) {
			log.Warn("GetAgentGroups: identity not yet provisioned", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "Agent identity not yet provisioned for this environment")
			return
		}
		if errors.Is(err, thundersvc.ErrThunderNotProvisioned) {
			// The environment has no identity provider yet, so the agent holds no groups there.
			log.Warn("GetAgentGroups: the environment has no identity provider", "orgName", orgName, "agentName", agentName, "envID", envID)
			httpx.WriteErrorResponse(w, http.StatusNotFound, "The identity provider is not set up for this environment yet")
			return
		}
		log.Error("GetAgentGroups: failed to get agent groups", "orgName", orgName, "agentName", agentName, "envID", envID, "error", err)
		HandleCommonErrors(w, err, "Failed to get agent groups")
		return
	}

	log.Info("GetAgentGroups: completed", "orgName", orgName, "agentName", agentName, "envID", envID)
	httpx.WriteSuccessResponse(w, http.StatusOK, map[string]any{"groups": groups})
}
