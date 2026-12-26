// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"errors"
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// OAuth2KeyController defines HTTP handlers for an organization's OAuth2 keys.
type OAuth2KeyController interface {
	ListOAuth2Keys(w http.ResponseWriter, r *http.Request)
	CreateOAuth2Key(w http.ResponseWriter, r *http.Request)
	GetOAuth2Key(w http.ResponseWriter, r *http.Request)
	UpdateOAuth2Key(w http.ResponseWriter, r *http.Request)
	DeleteOAuth2Key(w http.ResponseWriter, r *http.Request)
	GenerateOAuth2KeyToken(w http.ResponseWriter, r *http.Request)
}

type oauth2KeyController struct {
	svc services.OAuth2KeyService
}

// NewOAuth2KeyController creates an OAuth2 key controller.
func NewOAuth2KeyController(svc services.OAuth2KeyService) OAuth2KeyController {
	return &oauth2KeyController{svc: svc}
}

// ListOAuth2Keys handles GET /oauth2-keys.
func (c *oauth2KeyController) ListOAuth2Keys(w http.ResponseWriter, r *http.Request) {
	page, ok := readPage(w, r)
	if !ok {
		return
	}
	resp, err := c.svc.List(r.Context(), middleware.OUIDFromRequest(r), r.URL.Query().Get("keyManager"), page)
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to list OAuth2 keys")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// CreateOAuth2Key handles POST /oauth2-keys.
func (c *oauth2KeyController) CreateOAuth2Key(w http.ResponseWriter, r *http.Request) {
	var req spec.OAuth2KeyRequest
	if !decodeNamedRequest(w, r, &req, func() string { return req.Name }, "OAuth2 key", "") {
		return
	}
	resp, err := c.svc.Create(r.Context(), middleware.OUIDFromRequest(r), req.Name, &req)
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to create the OAuth2 key")
		return
	}
	// The response carries the consumer secret.
	noStore(w)
	utils.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// GetOAuth2Key handles GET /oauth2-keys/{keyName}.
func (c *oauth2KeyController) GetOAuth2Key(w http.ResponseWriter, r *http.Request) {
	resp, err := c.svc.Get(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamOAuth2KeyName))
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to get the OAuth2 key")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// UpdateOAuth2Key handles PUT /oauth2-keys/{keyName}.
func (c *oauth2KeyController) UpdateOAuth2Key(w http.ResponseWriter, r *http.Request) {
	var req spec.OAuth2KeyRequest
	name := r.PathValue(utils.PathParamOAuth2KeyName)
	if !decodeNamedRequest(w, r, &req, func() string { return req.Name }, "OAuth2 key", name) {
		return
	}
	resp, err := c.svc.Update(r.Context(), middleware.OUIDFromRequest(r), name, &req)
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to update the OAuth2 key")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// DeleteOAuth2Key handles DELETE /oauth2-keys/{keyName}.
func (c *oauth2KeyController) DeleteOAuth2Key(w http.ResponseWriter, r *http.Request) {
	keepClient := false
	if raw := r.URL.Query().Get("keepClient"); raw != "" {
		var err error
		if keepClient, err = strconv.ParseBool(raw); err != nil {
			utils.WriteErrorResponse(w, http.StatusBadRequest, "Invalid keepClient parameter: must be true or false.")
			return
		}
	}
	// Keeping the client leaves a live credential at the key manager that nothing here can revoke any
	// more, and takes it out of the organization's count of keys: a recovery step for whoever
	// administers key managers, not part of deleting one's own key.
	if keepClient && !jwtassertion.HoldsAnyScope(r.Context(), rbac.KeyManagerUpdate) {
		middleware.RecordAuthzDeny(r, "missing-scope",
			audit.RequiredPermissions(rbac.KeyManagerUpdate), audit.Detail("missingScope", rbac.KeyManagerUpdate.Scope()),
			audit.Detail("grantedScopes", jwtassertion.GrantedScopeCount(r.Context())))
		utils.WriteErrorResponse(w, http.StatusForbidden,
			"Only a key manager administrator can delete an OAuth2 key and keep its client at the key manager.")
		return
	}
	if err := c.svc.Delete(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamOAuth2KeyName), keepClient); err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to delete the OAuth2 key")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GenerateOAuth2KeyToken handles POST /oauth2-keys/{keyName}/token.
func (c *oauth2KeyController) GenerateOAuth2KeyToken(w http.ResponseWriter, r *http.Request) {
	var body spec.OAuth2KeyTokenRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	resp, err := c.svc.GenerateToken(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamOAuth2KeyName), &body)
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to generate an access token")
		return
	}
	// A token response must not be cached (RFC 6749 §5.1).
	noStore(w)
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// noStore keeps a response that carries a credential out of every cache.
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// oauth2KeyCallMessages say what each kind of key manager failure means. The first group the caller
// caused or can act on; the second is the platform's configuration of the key manager or its link to
// it, answered 502. Either way the key manager's own explanation follows (see callErrorMessage), so the
// cause is on screen rather than only in the log.
var oauth2KeyCallMessages = map[string]struct {
	status  int
	message string
}{
	keymanager.ReasonRejected: {http.StatusBadRequest, "The key manager rejected the client properties."},
	keymanager.ReasonTokenRequestRejected: {http.StatusBadRequest, "The key manager refused these credentials. Check the consumer secret, and that the client " +
		"is allowed the client credentials grant and the scopes requested."},
	keymanager.ReasonClientNotFound: {http.StatusNotFound, "The client no longer exists at the key manager. Delete this key, " +
		"and generate a new one if it is still needed."},
	keymanager.ReasonConflict: {http.StatusConflict, "The key manager reported a conflict with an existing client."},
	keymanager.ReasonClientUnconfirmed: {http.StatusConflict, "The key manager refused the request for this client, and could " +
		"not confirm whether the client still exists. If it was deleted at the key manager, a key manager administrator " +
		"can delete only the platform's record of this key."},
	keymanager.ReasonDeletePending: {http.StatusConflict, "The key manager accepted the delete but has not confirmed it, so the " +
		"key is kept. Delete it again later: once the key manager answers that the client is gone, the key is deleted."},
	keymanager.ReasonUnsupportedOperation: {http.StatusConflict, "This key manager does not support that operation."},
	keymanager.ReasonClientAuthMethodUnsupported: {http.StatusConflict, "This client authenticates with a private key, which the platform " +
		"cannot present on your behalf. Request its token from the key manager directly."},
	keymanager.ReasonPublicClientNoCredentials: {http.StatusConflict, "This is a public client: it has no secret, so it cannot use the " +
		"client credentials grant. Get its tokens through a user login instead."},

	keymanager.ReasonProvisioningCredentialRejected: {http.StatusBadGateway, "The key manager refused the platform's credential. Check the " +
		"key manager's provisioning credential, and that it is allowed to register applications."},
	keymanager.ReasonRateLimited:   {http.StatusBadGateway, "The key manager is limiting requests. Try again shortly."},
	keymanager.ReasonUnreachable:   {http.StatusBadGateway, "The platform could not reach the key manager."},
	keymanager.ReasonUpstreamError: {http.StatusBadGateway, "The key manager returned an error."},
}

// callErrorMessage is the message for a key manager failure, followed by its cause when there is one.
func callErrorMessage(message string, callErr *keymanager.CallError) string {
	switch {
	case callErr.Message == "":
		return message
	case callErr.UpstreamStatus != 0:
		return message + " The key manager answered: " + callErr.Message
	default:
		return message + " Cause: " + callErr.Message
	}
}

func writeOAuth2KeyError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	var callErr *keymanager.CallError
	switch {
	case errors.As(err, &callErr):
		logger.GetLogger(r.Context()).Error(fallback, "reason", callErr.Reason, "upstreamStatus", callErr.UpstreamStatus, "detail", callErr.Detail)
		m, ok := oauth2KeyCallMessages[callErr.Reason]
		if !ok {
			m.status, m.message = http.StatusBadGateway, fallback+"."
		}
		utils.WriteErrorResponse(w, m.status, callErrorMessage(m.message, callErr))
	case errors.Is(err, utils.ErrOAuth2KeyNotFound):
		utils.WriteErrorResponse(w, http.StatusNotFound, "OAuth2 key not found")
	case errors.Is(err, utils.ErrOAuth2KeyHandleTaken):
		utils.WriteErrorResponse(w, http.StatusConflict, "An OAuth2 key with that name already exists in this organization.")
	case errors.Is(err, utils.ErrOAuth2KeyClientTaken):
		utils.WriteErrorResponse(w, http.StatusConflict, "That client is already recorded for this key manager.")
	case errors.Is(err, utils.ErrOAuth2KeyLimitReached):
		utils.WriteErrorResponse(w, http.StatusConflict, "This organization has reached its OAuth2 key limit. "+
			"Delete keys it no longer uses.")
	case errors.Is(err, utils.ErrOAuth2KeyCannotGetToken), errors.Is(err, utils.ErrOAuth2KeyImmutable):
		// The service's message says why: the key cannot get a token, or the change is not allowed.
		utils.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, utils.ErrConflict):
		// The key manager's registration endpoint moved while the client was registered. The
		// client is deleted again where it was made, but that delete can fail too.
		utils.WriteErrorResponse(w, http.StatusConflict,
			"The key manager changed while the client was being registered, so the key wasn't saved. Check the key manager for a leftover client before trying again.")
	case errors.Is(err, utils.ErrKeyManagerNotFound), errors.Is(err, utils.ErrOrganizationNotFound),
		utils.IsValidationError(err) != nil, errors.Is(err, audit.ErrRecorderUnavailable):
		writeKeyManagerError(w, r, err, fallback)
	default:
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		utils.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
	}
}
