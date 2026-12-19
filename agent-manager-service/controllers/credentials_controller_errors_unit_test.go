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
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// keyManagerServiceStub is a services.KeyManagerService whose calls a test sets; a call it
// did not set panics, which asserts the controller never reached it.
type keyManagerServiceStub struct {
	services.KeyManagerService
	ListFunc     func(ctx context.Context, ouID string, page repositories.Page) (*spec.KeyManagerListResponse, error)
	DiscoverFunc func(ctx context.Context, rawURL string) (*spec.KeyManagerDiscoveryResponse, error)
}

func (s *keyManagerServiceStub) List(ctx context.Context, ouID string, page repositories.Page) (*spec.KeyManagerListResponse, error) {
	return s.ListFunc(ctx, ouID, page)
}

func (s *keyManagerServiceStub) Discover(ctx context.Context, rawURL string) (*spec.KeyManagerDiscoveryResponse, error) {
	return s.DiscoverFunc(ctx, rawURL)
}

// oauth2KeyServiceStub is the same for services.OAuth2KeyService.
type oauth2KeyServiceStub struct {
	services.OAuth2KeyService
	ListFunc          func(ctx context.Context, ouID, keyManager string, page repositories.Page) (*spec.OAuth2KeyListResponse, error)
	DeleteFunc        func(ctx context.Context, ouID, handle string, keepClient bool) error
	GenerateTokenFunc func(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyTokenRequest) (*spec.OAuth2KeyTokenResponse, error)
}

func (s *oauth2KeyServiceStub) Delete(ctx context.Context, ouID, handle string, keepClient bool) error {
	return s.DeleteFunc(ctx, ouID, handle, keepClient)
}

func (s *oauth2KeyServiceStub) GenerateToken(ctx context.Context, ouID, handle string, req *spec.OAuth2KeyTokenRequest) (*spec.OAuth2KeyTokenResponse, error) {
	return s.GenerateTokenFunc(ctx, ouID, handle, req)
}

func (s *oauth2KeyServiceStub) List(ctx context.Context, ouID, keyManager string, page repositories.Page) (*spec.OAuth2KeyListResponse, error) {
	return s.ListFunc(ctx, ouID, keyManager, page)
}

func TestKeyManagerController_ListAnswersWhatTheServiceReports(t *testing.T) {
	var got repositories.Page
	ctrl := NewKeyManagerController(&keyManagerServiceStub{
		ListFunc: func(_ context.Context, _ string, page repositories.Page) (*spec.KeyManagerListResponse, error) {
			got = page
			return &spec.KeyManagerListResponse{List: []spec.KeyManager{}}, nil
		},
	})
	w := httptest.NewRecorder()
	ctrl.ListKeyManagers(w, httptest.NewRequest(http.MethodGet, "/key-managers?limit=5&offset=10", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, repositories.Page{Limit: 5, Offset: 10}, got)

	w = httptest.NewRecorder()
	ctrl.ListKeyManagers(w, httptest.NewRequest(http.MethodGet, "/key-managers?limit=abc", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, errorMessage(t, w), "Invalid limit parameter")

	failing := NewKeyManagerController(&keyManagerServiceStub{
		ListFunc: func(context.Context, string, repositories.Page) (*spec.KeyManagerListResponse, error) {
			return nil, errors.New("database is down")
		},
	})
	w = httptest.NewRecorder()
	failing.ListKeyManagers(w, httptest.NewRequest(http.MethodGet, "/key-managers", nil))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "Failed to list key managers", errorMessage(t, w), "the cause stays in the log")
}

func TestKeyManagerController_Discover(t *testing.T) {
	token := "https://km.example.com/token"
	ctrl := NewKeyManagerController(&keyManagerServiceStub{
		DiscoverFunc: func(_ context.Context, rawURL string) (*spec.KeyManagerDiscoveryResponse, error) {
			if rawURL == "https://unreachable.example.com" {
				return nil, utils.NewValidationError("The discovery document could not be read.", "unreachable")
			}
			return &spec.KeyManagerDiscoveryResponse{TokenEndpoint: &token}, nil
		},
	})

	w := httptest.NewRecorder()
	ctrl.DiscoverKeyManagerEndpoints(w, httptest.NewRequest(http.MethodPost, "/key-managers/discover",
		strings.NewReader(`{"url":"https://km.example.com"}`)))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), token)

	w = httptest.NewRecorder()
	ctrl.DiscoverKeyManagerEndpoints(w, httptest.NewRequest(http.MethodPost, "/key-managers/discover",
		strings.NewReader(`{"url":"https://unreachable.example.com"}`)))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "The discovery document could not be read.", errorMessage(t, w))

	w = httptest.NewRecorder()
	ctrl.DiscoverKeyManagerEndpoints(w, httptest.NewRequest(http.MethodPost, "/key-managers/discover", strings.NewReader(`{"url":`)))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "Invalid request body", errorMessage(t, w))
}

func TestDecodeJSONBody_RefusesABodyOverTheLimit(t *testing.T) {
	body := `{"name":"` + strings.Repeat("a", jsonBodyMaxBytes) + `"}`
	w := httptest.NewRecorder()
	NewKeyManagerController(nil).CreateKeyManager(w, httptest.NewRequest(http.MethodPost, "/key-managers", strings.NewReader(body)))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	assert.Contains(t, errorMessage(t, w), "larger than")
}

func TestWriteKeyManagerError(t *testing.T) {
	immutable := fmt.Errorf("%w: the type cannot change. Create another key manager instead.", utils.ErrKeyManagerImmutable)
	cases := map[string]struct {
		err     error
		status  int
		message string
	}{
		"not found":         {utils.ErrKeyManagerNotFound, http.StatusNotFound, "Key manager not found"},
		"no organization":   {utils.ErrOrganizationNotFound, http.StatusNotFound, "Organization not found"},
		"keys still use it": {utils.ErrKeyManagerHasOAuth2Keys, http.StatusConflict, "OAuth2 keys still use this key manager. Delete them first."},
		"name taken":        {utils.ErrKeyManagerHandleTaken, http.StatusConflict, "A key manager with that name already exists in this organization."},
		"token endpoint in use": {
			fmt.Errorf("update: %w", utils.ErrKeyManagerTokenEndpointInUse), http.StatusConflict,
			"OAuth2 keys on this key manager send their consumer secrets to its token endpoint, so it cannot change " +
				"while they exist. Delete them first, or add another key manager.",
		},
		"fixed at creation": {immutable, http.StatusConflict, immutable.Error()},
		"edited meanwhile": {
			fmt.Errorf("update: %w", utils.ErrConflict), http.StatusConflict,
			"The key manager changed while you were editing it. Reload it and try again.",
		},
		"invalid":        {utils.NewValidationError("The token endpoint must be an absolute URL.", "relative"), http.StatusBadRequest, "The token endpoint must be an absolute URL."},
		"audit is down":  {fmt.Errorf("begin: %w", audit.ErrRecorderUnavailable), http.StatusServiceUnavailable, "Audit trail unavailable; the change was not applied"},
		"anything else":  {errors.New("pq: connection reset"), http.StatusInternalServerError, "Failed to update the key manager"},
		"wrapped detail": {fmt.Errorf("load: %w", utils.ErrKeyManagerNotFound), http.StatusNotFound, "Key manager not found"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeKeyManagerError(w, httptest.NewRequest(http.MethodPut, "/", nil), tc.err, "Failed to update the key manager")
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
		strings.NewReader(`{"keyManager":"prod"}`)))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, errorMessage(t, w), "name is required")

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
	// Signed in holding perms.
	request := func(query string, perms ...rbac.Permission) *http.Request {
		scopes := make([]string, 0, len(perms))
		for _, p := range perms {
			scopes = append(scopes, p.Scope())
		}
		r := httptest.NewRequest(http.MethodDelete, "/oauth2-keys/k"+query, nil)
		return r.WithContext(jwtassertion.ContextWithScopes(r.Context(), strings.Join(scopes, " ")))
	}
	admin := []rbac.Permission{rbac.OAuth2KeyDelete, rbac.KeyManagerUpdate}
	for _, query := range []string{"", "?keepClient=true", "?keepClient=false"} {
		w := httptest.NewRecorder()
		ctrl.DeleteOAuth2Key(w, request(query, admin...))
		assert.Equal(t, http.StatusNoContent, w.Code, query)
	}
	assert.Equal(t, []bool{false, true, false}, kept)

	w := httptest.NewRecorder()
	ctrl.DeleteOAuth2Key(w, request("?keepClient=maybe", admin...))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Len(t, kept, 3, "a bad value never reaches the service")

	// Keeping the client leaves a credential nothing here can revoke: only a key manager administrator may.
	for _, query := range []string{"?keepClient=true", "?keepClient=1"} {
		w = httptest.NewRecorder()
		ctrl.DeleteOAuth2Key(w, request(query, rbac.OAuth2KeyDelete, rbac.KeyManagerRead))
		assert.Equal(t, http.StatusForbidden, w.Code, query)
		assert.Equal(t, "Only a key manager administrator can delete an OAuth2 key and keep its client at the key manager.",
			errorMessage(t, w))
	}
	w = httptest.NewRecorder()
	ctrl.DeleteOAuth2Key(w, request("", rbac.OAuth2KeyDelete))
	assert.Equal(t, http.StatusNoContent, w.Code, "deleting the client as well needs only the delete permission")
	assert.Equal(t, []bool{false, true, false, false}, kept, "a refused request never reaches the service")
}

func TestOAuth2KeyController_TokenResponsesAreNotCached(t *testing.T) {
	ctrl := NewOAuth2KeyController(&oauth2KeyServiceStub{GenerateTokenFunc: func(context.Context, string, string, *spec.OAuth2KeyTokenRequest) (*spec.OAuth2KeyTokenResponse, error) {
		return &spec.OAuth2KeyTokenResponse{AccessToken: "t", TokenType: "Bearer"}, nil
	}})
	w := httptest.NewRecorder()
	ctrl.GenerateOAuth2KeyToken(w, httptest.NewRequest(http.MethodPost, "/oauth2-keys/k/token", strings.NewReader(`{"consumerSecret":"s"}`)))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", w.Header().Get("Pragma"))
}

func TestOAuth2KeyController_ListAnswersWhatTheServiceReports(t *testing.T) {
	var gotKeyManager string
	ctrl := NewOAuth2KeyController(&oauth2KeyServiceStub{
		ListFunc: func(_ context.Context, _, keyManager string, _ repositories.Page) (*spec.OAuth2KeyListResponse, error) {
			gotKeyManager = keyManager
			if keyManager == "gone" {
				return nil, fmt.Errorf("list: %w", utils.ErrKeyManagerNotFound)
			}
			return nil, errors.New("database is down")
		},
	})

	w := httptest.NewRecorder()
	ctrl.ListOAuth2Keys(w, httptest.NewRequest(http.MethodGet, "/oauth2-keys?keyManager=gone", nil))
	assert.Equal(t, "gone", gotKeyManager)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "Key manager not found", errorMessage(t, w))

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
		"client taken":     {utils.ErrOAuth2KeyClientTaken, http.StatusConflict, "That client is already recorded for this key manager."},
		"cannot get token": {cannotGetToken, http.StatusConflict, cannotGetToken.Error()},
		"key manager moved": {
			fmt.Errorf("%w: the key manager's registration endpoint changed", utils.ErrConflict), http.StatusConflict,
			"The key manager changed while the client was being registered, so the key wasn't saved. Check the key manager for a leftover client before trying again.",
		},
		"invalid":       {utils.NewValidationError("redirect_uris is required.", "missing"), http.StatusBadRequest, "redirect_uris is required."},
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
	_ services.KeyManagerService = (*keyManagerServiceStub)(nil)
	_ services.OAuth2KeyService  = (*oauth2KeyServiceStub)(nil)
)
