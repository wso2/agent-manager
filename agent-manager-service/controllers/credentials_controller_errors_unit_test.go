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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// identityProviderServiceStub is a services.IdentityProviderService whose calls a test sets; a call it
// did not set panics, which asserts the controller never reached it.
type identityProviderServiceStub struct {
	services.IdentityProviderService
	ListFunc     func(ctx context.Context, ouID string, page repositories.Page) (*apiv1.IdentityProviderListResponse, error)
	DiscoverFunc func(ctx context.Context, rawURL string) (*apiv1.IdentityProviderDiscoveryResponse, error)
}

func (s *identityProviderServiceStub) List(ctx context.Context, ouID string, page repositories.Page) (*apiv1.IdentityProviderListResponse, error) {
	return s.ListFunc(ctx, ouID, page)
}

func (s *identityProviderServiceStub) Discover(ctx context.Context, rawURL string) (*apiv1.IdentityProviderDiscoveryResponse, error) {
	return s.DiscoverFunc(ctx, rawURL)
}

// oauth2KeyServiceStub is the same for services.OAuth2KeyService.
type oauth2KeyServiceStub struct {
	services.OAuth2KeyService
	ListFunc          func(ctx context.Context, ouID, identityProvider string, page repositories.Page) (*apiv1.OAuth2KeyListResponse, error)
	DeleteFunc        func(ctx context.Context, ouID, handle string, keepClient bool) error
	GenerateTokenFunc func(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeyTokenRequest) (*apiv1.OAuth2KeyTokenResponse, error)
}

func (s *oauth2KeyServiceStub) Delete(ctx context.Context, ouID, handle string, keepClient bool) error {
	return s.DeleteFunc(ctx, ouID, handle, keepClient)
}

func (s *oauth2KeyServiceStub) GenerateToken(ctx context.Context, ouID, handle string, req *apiv1.OAuth2KeyTokenRequest) (*apiv1.OAuth2KeyTokenResponse, error) {
	return s.GenerateTokenFunc(ctx, ouID, handle, req)
}

func (s *oauth2KeyServiceStub) List(ctx context.Context, ouID, identityProvider string, page repositories.Page) (*apiv1.OAuth2KeyListResponse, error) {
	return s.ListFunc(ctx, ouID, identityProvider, page)
}

func errorMessage(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body apiv1.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return body.Message
}

func TestIdentityProviderController_ListAnswersWhatTheServiceReports(t *testing.T) {
	var got repositories.Page
	ctrl := NewIdentityProviderController(&identityProviderServiceStub{
		ListFunc: func(_ context.Context, _ string, page repositories.Page) (*apiv1.IdentityProviderListResponse, error) {
			got = page
			return &apiv1.IdentityProviderListResponse{List: []apiv1.IdentityProviderDocument{}}, nil
		},
	})
	w := httptest.NewRecorder()
	ctrl.ListIdentityProviders(w, httptest.NewRequest(http.MethodGet, "/identity-providers?limit=5&offset=10", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, repositories.Page{Limit: 5, Offset: 10}, got)

	w = httptest.NewRecorder()
	ctrl.ListIdentityProviders(w, httptest.NewRequest(http.MethodGet, "/identity-providers?limit=abc", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, errorMessage(t, w), "Invalid limit parameter")

	failing := NewIdentityProviderController(&identityProviderServiceStub{
		ListFunc: func(context.Context, string, repositories.Page) (*apiv1.IdentityProviderListResponse, error) {
			return nil, errors.New("database is down")
		},
	})
	w = httptest.NewRecorder()
	failing.ListIdentityProviders(w, httptest.NewRequest(http.MethodGet, "/identity-providers", nil))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "Failed to list identity providers", errorMessage(t, w), "the cause stays in the log")
}

func TestIdentityProviderController_Discover(t *testing.T) {
	token := "https://idp.example.com/token"
	ctrl := NewIdentityProviderController(&identityProviderServiceStub{
		DiscoverFunc: func(_ context.Context, rawURL string) (*apiv1.IdentityProviderDiscoveryResponse, error) {
			if rawURL == "https://unreachable.example.com" {
				return nil, httpx.NewValidationError("The discovery document could not be read.", "unreachable")
			}
			return &apiv1.IdentityProviderDiscoveryResponse{TokenEndpoint: &token}, nil
		},
	})

	w := httptest.NewRecorder()
	ctrl.DiscoverIdentityProviderEndpoints(w, httptest.NewRequest(http.MethodPost, "/identity-providers/discover",
		strings.NewReader(`{"url":"https://idp.example.com"}`)))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), token)

	w = httptest.NewRecorder()
	ctrl.DiscoverIdentityProviderEndpoints(w, httptest.NewRequest(http.MethodPost, "/identity-providers/discover",
		strings.NewReader(`{"url":"https://unreachable.example.com"}`)))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "The discovery document could not be read.", errorMessage(t, w))

	w = httptest.NewRecorder()
	ctrl.DiscoverIdentityProviderEndpoints(w, httptest.NewRequest(http.MethodPost, "/identity-providers/discover", strings.NewReader(`{"url":`)))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "Invalid request body", errorMessage(t, w))
}

func TestReadDocument_RefusesABodyOverTheLimit(t *testing.T) {
	body := `{"apiVersion":"` + utils.DocumentGroupVersion + `","kind":"IdentityProvider","metadata":{"name":"` +
		strings.Repeat("a", jsonBodyMaxBytes) + `"}}`
	w := httptest.NewRecorder()
	NewIdentityProviderController(nil).CreateIdentityProvider(w, httptest.NewRequest(http.MethodPost, "/identity-providers", strings.NewReader(body)))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "Invalid request body", errorMessage(t, w))
}

func TestWriteIdentityProviderError(t *testing.T) {
	immutable := fmt.Errorf("%w: the type cannot change. Create another identity provider instead.", utils.ErrIdentityProviderImmutable)
	cases := map[string]struct {
		err     error
		status  int
		message string
	}{
		"not found":         {utils.ErrIdentityProviderNotFound, http.StatusNotFound, "Identity provider not found"},
		"no organization":   {utils.ErrOrganizationNotFound, http.StatusNotFound, "Organization not found"},
		"keys still use it": {utils.ErrIdentityProviderHasOAuth2Keys, http.StatusConflict, "OAuth2 keys still use this identity provider. Delete them first."},
		"name taken":        {utils.ErrIdentityProviderHandleTaken, http.StatusConflict, "An identity provider with that name already exists in this organization."},
		"fixed at creation": {immutable, http.StatusConflict, immutable.Error()},
		"edited meanwhile": {
			fmt.Errorf("update: %w", httpx.ErrConflict), http.StatusConflict,
			"The identity provider changed while you were editing it. Reload it and try again.",
		},
		"invalid":        {httpx.NewValidationError("The token endpoint must be an absolute URL.", "relative"), http.StatusBadRequest, "The token endpoint must be an absolute URL."},
		"audit is down":  {fmt.Errorf("begin: %w", audit.ErrRecorderUnavailable), http.StatusServiceUnavailable, "Audit trail unavailable; the change was not applied"},
		"anything else":  {errors.New("pq: connection reset"), http.StatusInternalServerError, "Failed to update the identity provider"},
		"wrapped detail": {fmt.Errorf("load: %w", utils.ErrIdentityProviderNotFound), http.StatusNotFound, "Identity provider not found"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeIdentityProviderError(w, httptest.NewRequest(http.MethodPut, "/", nil), tc.err, "Failed to update the identity provider")
			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, tc.message, errorMessage(t, w))
		})
	}
}

func TestOAuth2KeyController_RefusesBadRequestsBeforeTheService(t *testing.T) {
	// No service: reaching it would panic.
	ctrl := NewOAuth2KeyController(nil)

	w := httptest.NewRecorder()
	ctrl.ListOAuth2Keys(w, httptest.NewRequest(http.MethodGet, "/oauth2-keys?offset=-1", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, errorMessage(t, w), "Invalid offset parameter")

	w = httptest.NewRecorder()
	ctrl.CreateOAuth2Key(w, httptest.NewRequest(http.MethodPost, "/oauth2-keys",
		strings.NewReader(`{"apiVersion":"`+utils.DocumentGroupVersion+`","kind":"IdentityProvider","metadata":{"name":"k"},"spec":{}}`)))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, errorMessage(t, w), "kind")

	w = httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/oauth2-keys/k/token", strings.NewReader(`not json`))
	r.SetPathValue(utils.PathParamOAuth2KeyName, "k")
	ctrl.GenerateOAuth2KeyToken(w, r)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "Invalid request body", errorMessage(t, w))
}

func TestOAuth2KeyController_DeleteCanKeepTheClient(t *testing.T) {
	var kept []bool
	ctrl := NewOAuth2KeyController(&oauth2KeyServiceStub{DeleteFunc: func(_ context.Context, _, _ string, keepClient bool) error {
		kept = append(kept, keepClient)
		return nil
	}})
	for _, query := range []string{"", "?keepClient=true", "?keepClient=false"} {
		w := httptest.NewRecorder()
		ctrl.DeleteOAuth2Key(w, httptest.NewRequest(http.MethodDelete, "/oauth2-keys/k"+query, nil))
		assert.Equal(t, http.StatusNoContent, w.Code, query)
	}
	assert.Equal(t, []bool{false, true, false}, kept)

	w := httptest.NewRecorder()
	ctrl.DeleteOAuth2Key(w, httptest.NewRequest(http.MethodDelete, "/oauth2-keys/k?keepClient=maybe", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Len(t, kept, 3, "a bad value never reaches the service")
}

func TestOAuth2KeyController_TokenResponsesAreNotCached(t *testing.T) {
	ctrl := NewOAuth2KeyController(&oauth2KeyServiceStub{GenerateTokenFunc: func(context.Context, string, string, *apiv1.OAuth2KeyTokenRequest) (*apiv1.OAuth2KeyTokenResponse, error) {
		return &apiv1.OAuth2KeyTokenResponse{AccessToken: "t", TokenType: "Bearer"}, nil
	}})
	w := httptest.NewRecorder()
	ctrl.GenerateOAuth2KeyToken(w, httptest.NewRequest(http.MethodPost, "/oauth2-keys/k/token", strings.NewReader(`{"consumerSecret":"s"}`)))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", w.Header().Get("Pragma"))
}

func TestOAuth2KeyController_ListAnswersWhatTheServiceReports(t *testing.T) {
	var gotIdentityProvider string
	ctrl := NewOAuth2KeyController(&oauth2KeyServiceStub{
		ListFunc: func(_ context.Context, _, identityProvider string, _ repositories.Page) (*apiv1.OAuth2KeyListResponse, error) {
			gotIdentityProvider = identityProvider
			if identityProvider == "gone" {
				return nil, fmt.Errorf("list: %w", utils.ErrIdentityProviderNotFound)
			}
			return nil, errors.New("database is down")
		},
	})

	w := httptest.NewRecorder()
	ctrl.ListOAuth2Keys(w, httptest.NewRequest(http.MethodGet, "/oauth2-keys?identityProvider=gone", nil))
	assert.Equal(t, "gone", gotIdentityProvider)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "Identity provider not found", errorMessage(t, w))

	w = httptest.NewRecorder()
	ctrl.ListOAuth2Keys(w, httptest.NewRequest(http.MethodGet, "/oauth2-keys", nil))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "Failed to list OAuth2 keys", errorMessage(t, w))
}

func TestWriteOAuth2KeyError_MapsTheKeysOwnFailures(t *testing.T) {
	cannotGetToken := fmt.Errorf("%w: the key has no client credentials grant", utils.ErrOAuth2KeyCannotGetToken)
	cases := map[string]struct {
		err     error
		status  int
		message string
	}{
		"not found":        {utils.ErrOAuth2KeyNotFound, http.StatusNotFound, "OAuth2 key not found"},
		"name taken":       {utils.ErrOAuth2KeyHandleTaken, http.StatusConflict, "An OAuth2 key with that name already exists in this organization."},
		"client taken":     {utils.ErrOAuth2KeyClientTaken, http.StatusConflict, "That client is already recorded for this identity provider."},
		"cannot get token": {cannotGetToken, http.StatusConflict, cannotGetToken.Error()},
		"identity provider moved": {
			fmt.Errorf("%w: the identity provider's registration endpoint changed", httpx.ErrConflict), http.StatusConflict,
			"The identity provider changed while the client was being registered, so the key wasn't saved. Check the identity provider for a leftover client before trying again.",
		},
		"invalid":       {httpx.NewValidationError("redirect_uris is required.", "missing"), http.StatusBadRequest, "redirect_uris is required."},
		"audit is down": {audit.ErrRecorderUnavailable, http.StatusServiceUnavailable, "Audit trail unavailable; the change was not applied"},
		"anything else": {errors.New("pq: connection reset"), http.StatusInternalServerError, "Failed to delete the OAuth2 key"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeOAuth2KeyError(w, httptest.NewRequest(http.MethodDelete, "/", nil), tc.err, "Failed to delete the OAuth2 key")
			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, tc.message, errorMessage(t, w))
		})
	}
}

// Keeps the stubs honest about the interfaces they stand in for.
var (
	_ services.IdentityProviderService = (*identityProviderServiceStub)(nil)
	_ services.OAuth2KeyService        = (*oauth2KeyServiceStub)(nil)
)
