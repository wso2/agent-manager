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
	"errors"
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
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
	resp, err := c.svc.List(r.Context(), middleware.OUIDFromRequest(r), r.URL.Query().Get("identityProvider"), page)
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to list OAuth2 keys")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// CreateOAuth2Key handles POST /oauth2-keys.
func (c *oauth2KeyController) CreateOAuth2Key(w http.ResponseWriter, r *http.Request) {
	var doc apiv1.OAuth2KeyDocument
	if !readDocument(w, r, &doc, func() (string, string, string) { return doc.ApiVersion, doc.Kind, doc.Metadata.Name },
		utils.KindOAuth2Key, "OAuth2 key", "") {
		return
	}
	resp, err := c.svc.Create(r.Context(), middleware.OUIDFromRequest(r), doc.Metadata.Name, &doc.Spec)
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to create the OAuth2 key")
		return
	}
	// The response carries the consumer secret.
	noStore(w)
	httpx.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// GetOAuth2Key handles GET /oauth2-keys/{keyName}.
func (c *oauth2KeyController) GetOAuth2Key(w http.ResponseWriter, r *http.Request) {
	resp, err := c.svc.Get(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamOAuth2KeyName))
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to get the OAuth2 key")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// UpdateOAuth2Key handles PUT /oauth2-keys/{keyName}.
func (c *oauth2KeyController) UpdateOAuth2Key(w http.ResponseWriter, r *http.Request) {
	var doc apiv1.OAuth2KeyDocument
	name := r.PathValue(utils.PathParamOAuth2KeyName)
	if !readDocument(w, r, &doc, func() (string, string, string) { return doc.ApiVersion, doc.Kind, doc.Metadata.Name },
		utils.KindOAuth2Key, "OAuth2 key", name) {
		return
	}
	resp, err := c.svc.Update(r.Context(), middleware.OUIDFromRequest(r), name, &doc.Spec)
	if err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to update the OAuth2 key")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// DeleteOAuth2Key handles DELETE /oauth2-keys/{keyName}.
func (c *oauth2KeyController) DeleteOAuth2Key(w http.ResponseWriter, r *http.Request) {
	keepClient := false
	if raw := r.URL.Query().Get("keepClient"); raw != "" {
		var err error
		if keepClient, err = strconv.ParseBool(raw); err != nil {
			httpx.WriteErrorResponse(w, http.StatusBadRequest, "Invalid keepClient parameter: must be true or false.")
			return
		}
	}
	if err := c.svc.Delete(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(utils.PathParamOAuth2KeyName), keepClient); err != nil {
		writeOAuth2KeyError(w, r, err, "Failed to delete the OAuth2 key")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GenerateOAuth2KeyToken handles POST /oauth2-keys/{keyName}/token.
func (c *oauth2KeyController) GenerateOAuth2KeyToken(w http.ResponseWriter, r *http.Request) {
	var body apiv1.OAuth2KeyTokenRequest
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
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// noStore keeps a response that carries a credential out of every cache.
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// oauth2KeyCallMessages say what each kind of identity provider failure means. The first group the caller
// caused or can act on; the second is the platform's configuration of the identity provider or its link to
// it, answered 502. Either way the identity provider's own explanation follows (see callErrorMessage), so the
// cause is on screen rather than only in the log.
var oauth2KeyCallMessages = map[string]struct {
	status  int
	message string
}{
	keymanager.ReasonRejected: {http.StatusBadRequest, "The identity provider rejected the client properties."},
	keymanager.ReasonTokenRequestRejected: {http.StatusBadRequest, "The identity provider refused these credentials. Check the consumer secret, and that the client " +
		"is allowed the client credentials grant and the scopes requested."},
	keymanager.ReasonClientNotFound: {http.StatusNotFound, "The client no longer exists at the identity provider. Delete this key, " +
		"and generate a new one if it is still needed."},
	keymanager.ReasonConflict: {http.StatusConflict, "The identity provider reported a conflict with an existing client."},
	keymanager.ReasonClientUnconfirmed: {http.StatusConflict, "The identity provider refused the request for this client, and could " +
		"not confirm whether the client still exists. If it was deleted at the identity provider, delete only the platform's " +
		"record of this key."},
	keymanager.ReasonUnsupportedOperation: {http.StatusConflict, "This identity provider does not support that operation."},
	keymanager.ReasonClientAuthMethodUnsupported: {http.StatusConflict, "This client authenticates with a private key, which the platform " +
		"cannot present on your behalf. Request its token from the identity provider directly."},
	keymanager.ReasonPublicClientNoCredentials: {http.StatusConflict, "This is a public client: it has no secret, so it cannot use the " +
		"client credentials grant. Get its tokens through a user login instead."},

	keymanager.ReasonProvisioningCredentialRejected: {http.StatusBadGateway, "The identity provider refused the platform's credential. Check the " +
		"identity provider's provisioning credential, and that it is allowed to register applications."},
	keymanager.ReasonRateLimited:   {http.StatusBadGateway, "The identity provider is limiting requests. Try again shortly."},
	keymanager.ReasonUnreachable:   {http.StatusBadGateway, "The platform could not reach the identity provider."},
	keymanager.ReasonUpstreamError: {http.StatusBadGateway, "The identity provider returned an error."},
}

// callErrorMessage is the message for an identity provider failure, followed by its cause when there is one.
func callErrorMessage(message string, callErr *keymanager.CallError) string {
	switch {
	case callErr.Message == "":
		return message
	case callErr.UpstreamStatus != 0:
		return message + " The identity provider answered: " + callErr.Message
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
		httpx.WriteErrorResponse(w, m.status, callErrorMessage(m.message, callErr))
	case errors.Is(err, utils.ErrOAuth2KeyNotFound):
		httpx.WriteErrorResponse(w, http.StatusNotFound, "OAuth2 key not found")
	case errors.Is(err, utils.ErrOAuth2KeyHandleTaken):
		httpx.WriteErrorResponse(w, http.StatusConflict, "An OAuth2 key with that name already exists in this organization.")
	case errors.Is(err, utils.ErrOAuth2KeyClientTaken):
		httpx.WriteErrorResponse(w, http.StatusConflict, "That client is already recorded for this identity provider.")
	case errors.Is(err, utils.ErrOAuth2KeyCannotGetToken), errors.Is(err, utils.ErrOAuth2KeyImmutable):
		// The service's message says why: the key cannot get a token, or the change is not allowed.
		httpx.WriteErrorResponse(w, http.StatusConflict, err.Error())
	case errors.Is(err, httpx.ErrConflict):
		// The identity provider's registration endpoint moved while the client was registered. The
		// client is deleted again where it was made, but that delete can fail too.
		httpx.WriteErrorResponse(w, http.StatusConflict,
			"The identity provider changed while the client was being registered, so the key wasn't saved. Check the identity provider for a leftover client before trying again.")
	case errors.Is(err, utils.ErrIdentityProviderNotFound), errors.Is(err, utils.ErrOrganizationNotFound),
		httpx.IsValidationError(err) != nil, errors.Is(err, audit.ErrRecorderUnavailable):
		writeIdentityProviderError(w, r, err, fallback)
	default:
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		httpx.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
	}
}
