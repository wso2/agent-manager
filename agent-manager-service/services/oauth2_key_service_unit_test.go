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

package services

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// testAccessJWT is a JWT-shaped access token, unsigned: built from its parts rather than written out,
// so it reads as the fixture it is rather than as a leaked credential.
var testAccessJWT = strings.Join([]string{
	base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)),
	base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"client-1"}`)),
	base64.RawURLEncoding.EncodeToString([]byte("signature")),
}, ".")

// fakeIdentityServer is a ThunderID-shaped key manager: a token endpoint for the platform's
// provisioning credential and for developers, and RFC 7591/7592 client registration.
type fakeIdentityServer struct {
	*httptest.Server
	mu sync.Mutex
	// What the registered client declares when read back.
	authMethod string
	grants     []string
	// Answers to the client configuration endpoint.
	clientGone, regTokenStale bool
	// alsoStale is another registration token refused while regTokenStale is set.
	alsoStale string
	// regTokenForbidden answers the stored registration token with 403: a policy refusing the request,
	// not a token that is no longer valid.
	regTokenForbidden bool
	// Issue opaque access tokens instead of JWTs.
	opaqueTokens bool
	// Refuse a client secret sent in the Authorization header.
	postOnly bool
	// Issue a new client secret when the client is updated.
	rotateOnUpdate bool
	// Issue a new registration token with every read of the client.
	rotateOnRead bool
	// Answer a registration without a client_id.
	noClientID bool
	// The client_secret_expires_at a registration answers with (0: the secret never expires).
	secretExpiresAt int64
	// Fail every read of the client.
	readFails bool
	// Answer every read of the client with this status, when set.
	readStatus int
	// Fail every token request after the first with a server error.
	retryFails bool
	// Fail every delete of the client with a server error, counting the attempts.
	deleteFails    bool
	deleteAttempts int
	// Answer a delete of the client with this status instead of 204.
	deleteStatus int
	// Leave scope out of token responses, as RFC 6749 §5.1 allows when it is the one requested.
	omitScope bool
	// What was received.
	registered    map[string]any
	updated       map[string]any
	reads         []string // Authorization header of each read
	deletes       int
	tokenRequests []*http.Request
}

func newFakeIdentityServer(t *testing.T) *fakeIdentityServer {
	f := &fakeIdentityServer{authMethod: "client_secret_basic", grants: []string{"client_credentials"}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeIdentityServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case r.URL.Path == "/token":
		_ = r.ParseForm()
		if user, pass, ok := r.BasicAuth(); ok && user == "platform" && pass == "platform-secret" {
			reply(http.StatusOK, map[string]any{"access_token": "provisioning-token", "expires_in": 3600})
			return
		}
		f.tokenRequests = append(f.tokenRequests, r)
		if f.retryFails && len(f.tokenRequests) > 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		clientID, secret, ok := r.BasicAuth()
		if ok && f.postOnly {
			reply(http.StatusUnauthorized, map[string]any{"error": "unauthorized_client", "error_description": "use client_secret_post"})
			return
		}
		if !ok {
			clientID, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
		}
		if clientID != "client-1" || secret != "client-secret" {
			reply(http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
			return
		}
		accessToken := testAccessJWT
		if f.opaqueTokens {
			accessToken = "opaque-access-1"
		}
		answer := map[string]any{"access_token": accessToken, "token_type": "Bearer", "expires_in": 600, "scope": r.PostForm.Get("scope")}
		if f.omitScope {
			delete(answer, "scope")
		}
		reply(http.StatusOK, answer)
	case r.URL.Path == "/register" && r.Method == http.MethodPost:
		if r.Header.Get("Authorization") != "Bearer provisioning-token" {
			reply(http.StatusUnauthorized, nil)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&f.registered)
		if f.noClientID {
			reply(http.StatusCreated, map[string]any{"client_secret": "client-secret"})
			return
		}
		reply(http.StatusCreated, map[string]any{
			"client_id": "client-1", "client_secret": "client-secret", "client_name": f.registered["client_name"],
			"registration_access_token": "registration-token", "registration_client_uri": f.URL + "/register/client-1",
			"client_secret_expires_at": f.secretExpiresAt,
		})
	case r.URL.Path == "/register/client-1":
		auth := r.Header.Get("Authorization")
		// Every read is recorded before it can be refused, so a test sees each credential tried.
		if r.Method == http.MethodGet {
			f.reads = append(f.reads, auth)
		}
		if r.Method == http.MethodDelete && f.deleteFails {
			f.deleteAttempts++
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if f.regTokenForbidden && auth == "Bearer registration-token" {
			reply(http.StatusForbidden, nil)
			return
		}
		if f.regTokenStale && (auth == "Bearer registration-token" || (f.alsoStale != "" && auth == "Bearer "+f.alsoStale)) {
			reply(http.StatusUnauthorized, nil)
			return
		}
		if f.clientGone {
			reply(http.StatusNotFound, nil)
			return
		}
		if r.Method == http.MethodDelete {
			f.deletes++
			w.WriteHeader(cmp.Or(f.deleteStatus, http.StatusNoContent))
			return
		}
		if r.Method == http.MethodPut {
			_ = json.NewDecoder(r.Body).Decode(&f.updated)
			body := map[string]any{"client_id": "client-1", "client_name": f.updated["client_name"], "grant_types": f.updated["grant_types"]}
			if f.rotateOnUpdate {
				body["client_secret"] = "rotated-secret"
			}
			reply(http.StatusOK, body)
			return
		}
		if f.readFails {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if f.readStatus != 0 {
			w.WriteHeader(f.readStatus)
			return
		}
		grants := make([]any, 0, len(f.grants))
		for _, g := range f.grants {
			grants = append(grants, g)
		}
		read := map[string]any{
			"client_id": "client-1", "client_name": "Orders", "token_endpoint_auth_method": f.authMethod, "grant_types": grants,
		}
		if f.rotateOnRead {
			read["registration_access_token"] = "rotated-registration-token"
		}
		reply(http.StatusOK, read)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// oauth2KeyTestRepo keeps keys in memory by handle, as the database would.
func oauth2KeyTestRepo() (*repomocks.OAuth2KeyRepositoryMock, map[string]models.OAuth2Key) {
	keys := map[string]models.OAuth2Key{}
	get := func(handle string) (*models.OAuth2Key, error) {
		k, ok := keys[handle]
		if !ok {
			return nil, utils.ErrOAuth2KeyNotFound
		}
		return &k, nil
	}
	return &repomocks.OAuth2KeyRepositoryMock{
		CreateFunc: func(_ context.Context, key *models.OAuth2Key) error {
			key.CreatedAt, key.UpdatedAt = time.Now(), time.Now()
			keys[key.Handle] = *key
			return nil
		},
		ListFunc: func(context.Context, string, string, repositories.Page) ([]models.OAuth2Key, int64, error) {
			out := []models.OAuth2Key{}
			for _, k := range keys {
				out = append(out, k)
			}
			return out, int64(len(out)), nil
		},
		UpdateFunc: func(_ context.Context, key *models.OAuth2Key) error {
			keys[key.Handle] = *key
			return nil
		},
		CountFunc:         func(context.Context, string) (int64, error) { return int64(len(keys)), nil },
		GetFunc:           func(_ context.Context, _, handle string) (*models.OAuth2Key, error) { return get(handle) },
		GetWithSecretFunc: func(_ context.Context, _, handle string) (*models.OAuth2Key, error) { return get(handle) },
		SetRegistrationFunc: func(_ context.Context, key *models.OAuth2Key, replaced string) (bool, error) {
			if keys[key.Handle].RegistrationToken != replaced {
				return false, nil
			}
			keys[key.Handle] = *key
			return true, nil
		},
		ClearRegistrationFunc: func(_ context.Context, key *models.OAuth2Key, rejected string) (string, bool, error) {
			stored := keys[key.Handle]
			if stored.RegistrationToken != rejected {
				return stored.RegistrationToken, false, nil
			}
			stored.RegistrationToken = ""
			keys[key.Handle] = stored
			return "", true, nil
		},
		DeleteFunc: func(_ context.Context, _ string, id uuid.UUID) error {
			for handle, k := range keys {
				if k.ID == id {
					delete(keys, handle)
				}
			}
			return nil
		},
	}, keys
}

// newOAuth2KeyTestService builds the service over a ThunderID key manager at
// srv, or a provision one when srv is nil. The returned key manager is the stored one.
func newOAuth2KeyTestService(t *testing.T, srv *fakeIdentityServer) (OAuth2KeyService, *models.KeyManager, map[string]models.OAuth2Key) {
	t.Helper()
	svc, km, _, keys := newOAuth2KeyTestServiceWithRepo(t, srv)
	return svc, km, keys
}

func newOAuth2KeyTestServiceWithRepo(t *testing.T, srv *fakeIdentityServer) (OAuth2KeyService, *models.KeyManager, *repomocks.OAuth2KeyRepositoryMock, map[string]models.OAuth2Key) {
	t.Helper()
	km := &models.KeyManager{
		ID: uuid.Must(uuid.NewV7()), OUID: keyManagerTestOU, Handle: "thunder", DisplayName: "Thunder",
		Type: models.KeyManagerTypeProvision, Config: models.KeyManagerConfig{TokenEndpoint: "https://km.example.com/token"},
	}
	if srv != nil {
		km.Type, km.Credential = "thunderid", "platform-secret"
		km.Config = models.KeyManagerConfig{
			TokenEndpoint: srv.URL + "/token", RegistrationEndpoint: srv.URL + "/register",
			AuthMethod: "client_credentials", ClientID: "platform",
		}
	}
	kms, _ := keyManagerTestRepo(km)
	kms.GetWithSecretFunc = kms.GetByHandleFunc
	repo, keys := oauth2KeyTestRepo()
	svc := NewOAuth2KeyService(repo, newKeyManagerTestService(kms, true), config.Config{OAuth2KeyMaxPerOrg: 100}, discardLogger())
	return svc, km, repo, keys
}

func createTestKey(t *testing.T, svc OAuth2KeyService) *spec.OAuth2Key {
	t.Helper()
	key, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Orders", "token_endpoint_auth_method": "client_secret_post", "grant_types": []any{"client_credentials"},
		},
	})
	require.NoError(t, err)
	return key
}

func TestOAuth2KeyCreateAtTheOrganizationLimitRegistersNothing(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, repo, keys := newOAuth2KeyTestServiceWithRepo(t, srv)
	repo.CountFunc = func(context.Context, string) (int64, error) { return 100, nil }

	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Orders", "token_endpoint_auth_method": "client_secret_post", "grant_types": []any{"client_credentials"},
		},
	})

	require.ErrorIs(t, err, utils.ErrOAuth2KeyLimitReached)
	assert.Nil(t, srv.registered, "refused before the client exists at the identity server")
	assert.Empty(t, keys)
	assert.Empty(t, repo.CreateCalls())
}

func TestOAuth2KeyCreateSaysWhenTheSecretExpires(t *testing.T) {
	srv := newFakeIdentityServer(t)
	srv.secretExpiresAt = 1798761600 // 2027-01-01T00:00:00Z
	svc, _, _ := newOAuth2KeyTestService(t, srv)

	key := createTestKey(t, svc)

	require.NotNil(t, key.ConsumerSecretExpiresAt, "beside the secret, which the user sees only once")
	assert.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), *key.ConsumerSecretExpiresAt)
}

func TestOAuth2KeyCreateRegistersClientAndReturnsSecretOnce(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, keys := newOAuth2KeyTestService(t, srv)

	key := createTestKey(t, svc)

	assert.Equal(t, "orders", key.Name)
	assert.Equal(t, "client-1", key.ConsumerKey)
	assert.Equal(t, "Orders", key.DisplayName)
	assert.Equal(t, "thunder", key.KeyManager)
	require.NotNil(t, key.ConsumerSecret)
	assert.Equal(t, "client-secret", *key.ConsumerSecret)
	assert.Nil(t, key.ConsumerSecretExpiresAt, "client_secret_expires_at 0: the secret never expires")
	assert.Equal(t, []any{"client_credentials"}, srv.registered["grant_types"], "registered for the grants the key chose")

	stored := keys[key.Name]
	assert.Equal(t, srv.URL+"/register/client-1", stored.Config.RegistrationClientURI)
	assert.Equal(t, "registration-token", stored.RegistrationToken, "the registration token goes to the repository, which seals it")
	assert.Equal(t, srv.URL+"/register", stored.RegisteredAt, "the repository refuses the key if the key manager moved from here")

	list, err := svc.List(context.Background(), keyManagerTestOU, "", repositories.Page{})
	require.NoError(t, err)
	require.Len(t, list.List, 1)
	assert.Nil(t, list.List[0].ConsumerSecret, "the secret is never returned again")

	_, err = svc.Create(auditableCtx(t), keyManagerTestOU, "orders", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Again", "grant_types": []any{"client_credentials"}},
	})
	assert.ErrorIs(t, err, utils.ErrOAuth2KeyHandleTaken)
	assert.Equal(t, "Orders", srv.registered["client_name"], "a taken name registers nothing more")
}

func TestOAuth2KeyCreateRefusesBeforeRegistering(t *testing.T) {
	// Each case is a valid key with one thing wrong, so only the rule it names can refuse it.
	valid := func(change map[string]any) map[string]any {
		properties := map[string]any{"client_name": "x", "grant_types": []any{"client_credentials"}}
		for name, value := range change {
			if value == nil {
				delete(properties, name)
				continue
			}
			properties[name] = value
		}
		return properties
	}
	cases := map[string]struct {
		handle     string
		properties map[string]any
		message    string
	}{
		"undeclared property": {"k", valid(map[string]any{"not_a_property": "x"}), "does not accept the properties: not_a_property"},
		"missing name":        {"k", valid(map[string]any{"client_name": nil}), "Missing required properties: client_name"},
		"unknown option":      {"k", valid(map[string]any{"token_endpoint_auth_method": "nonsense"}), "token_endpoint_auth_method"},
		"missing handle":      {" ", valid(nil), "name is required"},
		"bad handle":          {"has space", valid(nil), "may contain only letters, numbers"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newFakeIdentityServer(t)
			svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
			_, err := svc.Create(auditableCtx(t), keyManagerTestOU, tc.handle, &spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: tc.properties})
			validation := utils.IsValidationError(err)
			require.NotNil(t, validation, "got %v", err)
			assert.Contains(t, validation.Message, tc.message)
			assert.Nil(t, srv.registered, "nothing was registered")
			assert.Empty(t, repo.CreateCalls())
		})
	}
}

func TestOAuth2KeyCreateWithoutAuditRecorderRegistersNothing(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	_, err := svc.Create(context.Background(), keyManagerTestOU, "orders", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Orders", "grant_types": []any{"client_credentials"}},
	})
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
	assert.Nil(t, srv.registered)
}

func TestOAuth2KeyCreateRollsBackClientWhenItCannotBeRecorded(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
	repo.CreateFunc = func(context.Context, *models.OAuth2Key) error { return errors.New("database down") }

	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Orders", "grant_types": []any{"client_credentials"}},
	})
	require.Error(t, err)
	assert.Equal(t, 1, srv.deletes, "the unrecorded client is deleted at the key manager")
}

func TestOAuth2KeyGenerateTokenPresentsSecretTheWayTheClientDeclares(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.authMethod = "client_secret_post"

	resp, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{
		ConsumerSecret: "client-secret", Scopes: []string{"orders:read", " orders:read "},
	})
	require.NoError(t, err)
	assert.Equal(t, testAccessJWT, resp.AccessToken)
	assert.Equal(t, int32(600), resp.ExpiresIn)
	assert.Equal(t, []string{"orders:read"}, resp.Scopes)
	require.Len(t, srv.tokenRequests, 1)
	_, _, basic := srv.tokenRequests[0].BasicAuth()
	assert.False(t, basic, "client_secret_post sends the secret in the body")
	assert.Equal(t, []string{"Bearer registration-token"}, srv.reads, "the client is read with its own registration token")

	_, err = svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "wrong"})
	assert.True(t, hasReason(err, "token_request_rejected"), "got %v", err)
}

func TestOAuth2KeyGenerateTokenRefusesClientWithoutClientCredentialsGrant(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.grants = []string{"authorization_code"}

	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	assert.ErrorIs(t, err, utils.ErrOAuth2KeyCannotGetToken)
	assert.Empty(t, srv.tokenRequests)
}

func TestOAuth2KeyGenerateTokenIssuesAnOpaqueToken(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.opaqueTokens = true

	resp, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	require.NoError(t, err)
	assert.Equal(t, "opaque-access-1", resp.AccessToken, "an opaque token is handed out as the key manager issued it")
}

func TestOAuth2KeyGetReturnsOnlyTheDeclaredProperties(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)

	got, err := svc.Get(context.Background(), keyManagerTestOU, key.Name)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"client_name": "Orders", "token_endpoint_auth_method": "client_secret_basic", "grant_types": []any{"client_credentials"},
	}, got.Properties, "client_id comes back from the key manager too, but its driver does not declare it")
}

func TestOAuth2KeyGenerateTokenForAClientThatIsGoneIsNotFound(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.clientGone = true

	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	assert.True(t, hasReason(err, keymanager.ReasonClientNotFound), "%v", err)
	assert.Empty(t, srv.tokenRequests, "not asked for a token, whose invalid_client would read as a wrong secret")
}

func TestOAuth2KeyGenerateTokenRefusesAValidityPeriodBelowOneSecond(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)

	for _, period := range []int32{0, -5} {
		_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name,
			&spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret", ValidityPeriod: &period})
		assert.ErrorIs(t, err, utils.ErrInvalidInput, "validityPeriod %d", period)
	}
	assert.Empty(t, srv.tokenRequests)
}

func TestOAuth2KeyGenerateTokenTriesTheBodyForAClientItCannotRead(t *testing.T) {
	srv := newFakeIdentityServer(t)
	srv.postOnly = true
	svc, km, _ := newOAuth2KeyTestService(t, nil)
	km.Config.TokenEndpoint = srv.URL + "/token"
	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "direct", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Direct", "consumerKey": "client-1"},
	})
	require.NoError(t, err)

	resp, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, "direct", &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	require.NoError(t, err)
	assert.Equal(t, testAccessJWT, resp.AccessToken)
	require.Len(t, srv.tokenRequests, 2, "Basic first, as a server assumes, then the body")
	assert.Empty(t, srv.tokenRequests[1].Header.Get("Authorization"))

	_, err = svc.GenerateToken(auditableCtx(t), keyManagerTestOU, "direct", &spec.OAuth2KeyTokenRequest{ConsumerSecret: "wrong"})
	assert.True(t, hasReason(err, keymanager.ReasonTokenRequestRejected), "%v", err)
	var callErr *keymanager.CallError
	require.ErrorAs(t, err, &callErr)
	assert.Contains(t, callErr.Message, "use client_secret_post", "the first answer is kept")
}

func TestOAuth2KeyGenerateTokenKeepsTheMethodAClientDeclares(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.authMethod, srv.postOnly = "client_secret_basic", true

	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	assert.True(t, hasReason(err, keymanager.ReasonTokenRequestRejected), "%v", err)
	assert.Len(t, srv.tokenRequests, 1, "a client that says Basic is not retried another way")
}

func TestValidateKeyProperties(t *testing.T) {
	declared := []keymanager.Property{
		{Name: "client_name", Type: keymanager.PropertyTypeString, Required: true},
		{Name: "method", Type: keymanager.PropertyTypeSelect, Options: []keymanager.Option{{Value: "secret"}, {Value: "private_key_jwt"}}},
		{Name: "jwks_uri", Type: keymanager.PropertyTypeURI, RequiredWhen: &keymanager.RequiredWhen{Property: "method", AnyOf: []string{"private_key_jwt"}}},
		{Name: "scope", Type: keymanager.PropertyTypeStringList},
		{Name: "lifetime", Type: keymanager.PropertyTypeNumber, Max: 86400},
		{Name: "public", Type: keymanager.PropertyTypeBoolean},
		{Name: "grants", Type: keymanager.PropertyTypeMultiselect, Options: []keymanager.Option{{Value: "client_credentials"}, {Value: "authorization_code"}}},
		{Name: "redirect_uris", Type: keymanager.PropertyTypeStringList, RequiredWhen: &keymanager.RequiredWhen{Property: "grants", AnyOf: []string{"authorization_code"}}},
	}
	valid := map[string]any{
		"client_name": "x", "method": "private_key_jwt", "jwks_uri": "https://km.example.com/jwks",
		"scope": []any{"read"}, "lifetime": float64(600), "public": false,
		"grants": []any{"client_credentials", "authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
	}
	require.NoError(t, validateKeyProperties(declared, valid, false))
	withEmpty := maps.Clone(valid)
	withEmpty["lifetime"], withEmpty["scope"] = nil, []any{}
	require.NoError(t, validateKeyProperties(declared, withEmpty, false), "an empty optional property is not checked")
	assert.False(t, requiredNow(declared[0], valid), "a property with no condition is never conditionally required")

	for name, tc := range map[string]struct {
		change  map[string]any
		message string
	}{
		"required when another holds a value": {map[string]any{"jwks_uri": nil}, "jwks_uri is required when method includes private_key_jwt."},
		"required when a list includes a value": {
			map[string]any{"redirect_uris": nil, "grants": []any{"authorization_code"}},
			"redirect_uris is required when grants includes authorization_code.",
		},
		"an option":                 {map[string]any{"method": "client_secret_jwt"}, `"method" does not accept "client_secret_jwt". Permitted here: secret, private_key_jwt.`},
		"options of a multiselect":  {map[string]any{"grants": []any{"implicit"}}, `"grants" does not accept "implicit". Permitted here: client_credentials, authorization_code.`},
		"absolute callback URLs":    {map[string]any{"redirect_uris": []any{"/callback"}}, `Each redirect_uris entry must be an absolute URI with no fragment or user information, using https, http on a loopback address, or a native app's own scheme: "/callback" is not.`},
		"callback URLs without one": {map[string]any{"redirect_uris": []any{"https://app.example.com/cb#x"}}, `Each redirect_uris entry must be an absolute URI with no fragment or user information, using https, http on a loopback address, or a native app's own scheme: "https://app.example.com/cb#x" is not.`},
		"a host for an http URL":    {map[string]any{"redirect_uris": []any{"https:/cb"}}, `Each redirect_uris entry must be an absolute URI with no fragment or user information, using https, http on a loopback address, or a native app's own scheme: "https:/cb" is not.`},
		"no script URIs":            {map[string]any{"redirect_uris": []any{"javascript:alert(1)"}}, `Each redirect_uris entry must be an absolute URI with no fragment or user information, using https, http on a loopback address, or a native app's own scheme: "javascript:alert(1)" is not.`},
		"a string":                  {map[string]any{"client_name": 42.0}, "The client_name property must be a string."},
		"a select is a string":      {map[string]any{"method": []any{"secret"}}, "The method property must be a string."},
		"an absolute URL":           {map[string]any{"jwks_uri": "not a uri"}, "The jwks_uri property must be an absolute https URL."},
		"a list, not a string":      {map[string]any{"scope": "read write"}, "The scope property must be a list of strings."},
		"a list of strings":         {map[string]any{"scope": []any{"read", 1.0}}, "The scope property must be a list of strings."},
		"a number":                  {map[string]any{"lifetime": "600"}, "The lifetime property must be a number."},
		"a lifetime of at least 1":  {map[string]any{"lifetime": float64(0)}, "The lifetime property must be a whole number of at least 1."},
		"no negative lifetime":      {map[string]any{"lifetime": float64(-60)}, "The lifetime property must be a whole number of at least 1."},
		"a whole lifetime":          {map[string]any{"lifetime": 1.5}, "The lifetime property must be a whole number of at least 1."},
		"a lifetime within its max": {map[string]any{"lifetime": float64(86401)}, "The lifetime property must be at most 86400."},
		"a boolean":                 {map[string]any{"public": "no"}, "The public property must be true or false."},
		"no user information in a callback": {
			map[string]any{"redirect_uris": []any{"https://user:pw@app.example.com/cb"}},
			`Each redirect_uris entry must be an absolute URI with no fragment or user information, using https, http on a loopback address, or a native app's own scheme: "https://user:pw@app.example.com/cb" is not.`,
		},
		"no fragment in a URL property": {
			map[string]any{"jwks_uri": "https://km.example.com/jwks#x"},
			"The jwks_uri property must be an absolute https URL with no user information or fragment.",
		},
		"no user information in a URL property": {
			map[string]any{"jwks_uri": "https://user:pw@km.example.com/jwks"},
			"The jwks_uri property must be an absolute https URL with no user information or fragment.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			submitted := maps.Clone(valid)
			maps.Copy(submitted, tc.change)
			validation := utils.IsValidationError(validateKeyProperties(declared, submitted, false))
			require.NotNil(t, validation)
			assert.Equal(t, tc.message, validation.Message)
		})
	}
	assert.NoError(t, validateKeyProperties(declared, map[string]any{"client_name": "x", "method": "secret", "grants": []any{"client_credentials"}}, false),
		"jwks_uri is optional for any other method, and redirect_uris for any other grant")
	nativeApp := maps.Clone(valid)
	nativeApp["redirect_uris"] = []any{"com.example.app:/oauth2redirect"}
	assert.NoError(t, validateKeyProperties(declared, nativeApp, false), "a native app's private-use scheme (RFC 8252)")

	// A native app's loopback callback (RFC 8252 §7.3) needs no http setting: it never leaves the device.
	for _, cb := range []string{"http://127.0.0.1:8400/cb", "http://[::1]:8400/cb", "http://localhost:8400/cb"} {
		loopback := maps.Clone(valid)
		loopback["redirect_uris"] = []any{cb}
		assert.NoError(t, validateKeyProperties(declared, loopback, false), "%s is a loopback callback", cb)
	}

	// Other plain http only where the deployment allows http, as for key manager endpoints.
	for name, change := range map[string]map[string]any{
		"an http callback":     {"redirect_uris": []any{"http://app.example.com/cb"}},
		"an http URL property": {"jwks_uri": "http://km.example.com/jwks"},
	} {
		submitted := maps.Clone(valid)
		maps.Copy(submitted, change)
		assert.NotNil(t, utils.IsValidationError(validateKeyProperties(declared, submitted, false)), "%s is refused by default", name)
		assert.NoError(t, validateKeyProperties(declared, submitted, true), "%s is allowed where http is", name)
	}
	assert.Equal(t, `Each redirect_uris entry must be an absolute URI with no fragment or user information, using http(s) or a native app's own scheme: "/cb" is not.`,
		utils.IsValidationError(validateKeyProperties(declared, map[string]any{"client_name": "x", "redirect_uris": []any{"/cb"}}, true)).Message)
}

func TestOAuth2KeyStaleRegistrationTokenFallsBackAndIsCleared(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, keys := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.regTokenStale = true

	got, err := svc.Get(context.Background(), keyManagerTestOU, key.Name)
	require.NoError(t, err)
	assert.Equal(t, "Orders", got.Properties["client_name"])
	assert.Equal(t, []string{"Bearer registration-token", "Bearer provisioning-token"}, srv.reads,
		"the stored token is tried first, then the provisioning credential")
	assert.Empty(t, keys[key.Name].RegistrationToken, "the rejected token is no longer stored")
}

func TestOAuth2KeyDelete(t *testing.T) {
	t.Run("deletes the client, then the key", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, keys := newOAuth2KeyTestService(t, srv)
		key := createTestKey(t, svc)
		require.NoError(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, false))
		assert.Equal(t, 1, srv.deletes)
		assert.Empty(t, keys)
	})
	t.Run("a client already gone still deletes the key", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, keys := newOAuth2KeyTestService(t, srv)
		key := createTestKey(t, svc)
		srv.clientGone = true
		require.NoError(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, false))
		assert.Empty(t, keys)
	})
	t.Run("a delete the key manager only accepted keeps the key until the client is gone", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, keys := newOAuth2KeyTestService(t, srv)
		key := createTestKey(t, svc)
		srv.deleteStatus = http.StatusAccepted
		err := svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, false)
		assert.True(t, hasReason(err, keymanager.ReasonDeletePending), "got %v", err)
		assert.Contains(t, keys, key.Name, "the client may still be live, so the key is kept")

		srv.clientGone = true
		require.NoError(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, false))
		assert.Empty(t, keys, "deleted once the key manager answers that the client is gone")
	})
	t.Run("an imported client's delete records that the client stays at the identity server", func(t *testing.T) {
		svc, _, keys := newOAuth2KeyTestService(t, nil) // a provision key manager
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "imported", &spec.OAuth2KeyRequest{
			KeyManager: "thunder", Properties: map[string]any{"client_name": "Imported", "consumerKey": "client-1"},
		})
		require.NoError(t, err)
		rec := &capturingRecorder{}
		require.NoError(t, svc.Delete(audit.WithRecorder(context.Background(), rec), keyManagerTestOU, "imported", false))
		assert.Empty(t, keys)
		assert.Equal(t, []any{true}, rec.details(audit.ActionOAuth2KeyDelete, "clientKept"),
			"the client was made at the identity server and is not deleted there")
	})
	t.Run("a registered client's delete records that the client is gone", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, _ := newOAuth2KeyTestService(t, srv)
		key := createTestKey(t, svc)
		rec := &capturingRecorder{}
		require.NoError(t, svc.Delete(audit.WithRecorder(context.Background(), rec), keyManagerTestOU, key.Name, false))
		assert.Equal(t, 1, srv.deletes)
		assert.Equal(t, []any{false}, rec.details(audit.ActionOAuth2KeyDelete, "clientKept"))
	})
	t.Run("an unknown name is not found", func(t *testing.T) {
		svc, _, _ := newOAuth2KeyTestService(t, nil)
		assert.ErrorIs(t, svc.Delete(auditableCtx(t), keyManagerTestOU, "nope", false), utils.ErrOAuth2KeyNotFound)
	})
	t.Run("keeping the client needs neither the key manager nor the registration token", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, keys := newOAuth2KeyTestServiceWithRepo(t, srv)
		key := createTestKey(t, svc)
		repo.GetWithSecretFunc = func(context.Context, string, string) (*models.OAuth2Key, error) {
			return nil, errors.New("cannot decrypt the registration token")
		}
		require.NoError(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, true))
		assert.Empty(t, keys, "the key is deleted")
		assert.Zero(t, srv.deletes, "the client stays at the key manager")
		assert.Empty(t, srv.reads)
	})
}

// The outcome record of a delete says what happened to the client, and only a confirmed or a
// deliberate record-only delete removes the key.
func TestOAuth2KeyDeleteRecordsItsOutcome(t *testing.T) {
	cases := map[string]struct {
		deleteStatus int
		keepClient   bool
		want         string
		keyRemoved   bool
	}{
		"the key manager deletes the client":           {http.StatusNoContent, false, "confirmed", true},
		"the client is already gone":                   {http.StatusNotFound, false, "confirmed", true},
		"only the record is deleted, on purpose":       {0, true, "detached", true},
		"the key manager accepts the delete for later": {http.StatusAccepted, false, "pending", false},
		"a 401 does not prove the client is gone":      {http.StatusUnauthorized, false, "unconfirmed", false},
		"the key manager fails":                        {http.StatusInternalServerError, false, "unconfirmed", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newFakeIdentityServer(t)
			svc, _, keys := newOAuth2KeyTestService(t, srv)
			key := createTestKey(t, svc)
			srv.deleteStatus = tc.deleteStatus
			rec := &capturingRecorder{}
			err := svc.Delete(audit.WithRecorder(context.Background(), rec), keyManagerTestOU, key.Name, tc.keepClient)
			assert.Equal(t, tc.keyRemoved, err == nil, "got %v", err)
			_, kept := keys[key.Name]
			assert.Equal(t, !tc.keyRemoved, kept)
			assert.Equal(t, []any{tc.want}, rec.outcomeDetails(audit.ActionOAuth2KeyDelete, "deletion"))
		})
	}
}

// A token response that leaves scope out granted the scopes requested (RFC 6749 §5.1): they are
// returned as granted but not reported, never as no scopes at all.
func TestOAuth2KeyTokenSaysWhetherTheScopesWereReported(t *testing.T) {
	for name, tc := range map[string]struct {
		omit      bool
		requested []string
		want      []string
		reported  bool
	}{
		"named by the key manager":               {false, []string{"read", "write"}, []string{"read", "write"}, true},
		"left out, so those requested":           {true, []string{"read"}, []string{"read"}, false},
		"left out with none requested: defaults": {true, nil, []string{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newFakeIdentityServer(t)
			srv.omitScope = tc.omit
			svc, _, _ := newOAuth2KeyTestService(t, srv)
			key := createTestKey(t, svc)
			got, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name,
				&spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret", Scopes: tc.requested})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Scopes)
			assert.Equal(t, tc.reported, got.ScopesReported)
		})
	}
}

func TestOAuth2KeyCreateKeepsToTheGrantsTheKeyManagerAllows(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, km, _ := newOAuth2KeyTestService(t, srv)
	km.Config.SupportedGrantTypes = []string{"client_credentials"}

	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "web", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Web", "grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
		},
	})
	validation := utils.IsValidationError(err)
	require.NotNil(t, validation, "%v", err)
	assert.Contains(t, validation.Message, "Permitted here: client_credentials.")
	assert.Nil(t, srv.registered, "nothing was registered")
}

func TestOAuth2KeyCreateNeedsCallbackURLsForTheAuthorizationCodeGrant(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	props := map[string]any{"client_name": "Web", "grant_types": []any{"authorization_code", "refresh_token"}}

	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "web", &spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: props})
	require.NotNil(t, utils.IsValidationError(err), "%v", err)

	props["redirect_uris"] = []any{"https://app.example.com/cb"}
	props["response_types"] = []any{"code"}
	_, err = svc.Create(auditableCtx(t), keyManagerTestOU, "web", &spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: props})
	require.NoError(t, err)
	assert.Equal(t, []any{"https://app.example.com/cb"}, srv.registered["redirect_uris"], "sent to the key manager as given")
	assert.Equal(t, []any{"code"}, srv.registered["response_types"])
	assert.Equal(t, []any{"authorization_code", "refresh_token"}, srv.registered["grant_types"])
}

// The preflight that refuses turning a public client confidential reads the client, and RFC 7592 lets
// that read rotate the stored registration token: no read happens before the intent is recorded.
func TestOAuth2KeyUpdateRecordsItsIntentBeforeReadingTheClient(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.reads = nil

	_, err := svc.Update(context.Background(), keyManagerTestOU, key.Name, &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Orders", "grant_types": []any{"client_credentials"}, "token_endpoint_auth_method": "client_secret_basic",
		},
	})
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
	assert.Empty(t, srv.reads, "the client is not read without a recorded intent")
	assert.Nil(t, srv.updated)
}

func TestOAuth2KeyUpdate(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, keys := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	update := &spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: map[string]any{
		"client_name": "Orders v2", "grant_types": []any{"client_credentials", "refresh_token"},
	}}

	got, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, update)
	require.NoError(t, err)
	assert.Equal(t, "Orders v2", srv.updated["client_name"], "the client is replaced at the key manager")
	assert.Equal(t, []any{"client_credentials", "refresh_token"}, srv.updated["grant_types"])
	assert.Equal(t, "Orders v2", got.DisplayName)
	assert.Equal(t, "Orders v2", keys[key.Name].DisplayName, "the name is written back")
	assert.Nil(t, got.ConsumerSecret)

	// RFC 7592 servers echo the client's secret in an update response: it is not handed to whoever
	// may edit the key, since it was shown once, at creation.
	srv.rotateOnUpdate = true
	got, err = svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, update)
	require.NoError(t, err)
	assert.Nil(t, got.ConsumerSecret, "an update never returns a consumer secret")

	t.Run("refuses moving the key to another key manager", func(t *testing.T) {
		_, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name,
			&spec.OAuth2KeyRequest{KeyManager: "other", Properties: update.Properties})
		assert.ErrorIs(t, err, utils.ErrOAuth2KeyImmutable)
	})
	t.Run("checks the properties as create does", func(t *testing.T) {
		srv.updated = nil
		_, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name,
			&spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: map[string]any{"client_name": "x"}})
		assert.NotNil(t, utils.IsValidationError(err), "grant_types is required: %v", err)
		assert.Nil(t, srv.updated, "nothing reached the key manager")
	})
	t.Run("refuses without an audit recorder", func(t *testing.T) {
		srv.updated = nil
		_, err := svc.Update(context.Background(), keyManagerTestOU, key.Name, update)
		require.Error(t, err)
		assert.Nil(t, srv.updated)
	})
	t.Run("an unknown name is not found", func(t *testing.T) {
		_, err := svc.Update(auditableCtx(t), keyManagerTestOU, "nope", update)
		assert.ErrorIs(t, err, utils.ErrOAuth2KeyNotFound)
	})
}

func TestOAuth2KeyUpdateOnProvisionKeyManagerRenamesOnly(t *testing.T) {
	svc, _, keys := newOAuth2KeyTestService(t, nil)
	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "billing", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Billing", "consumerKey": "billing-client"},
	})
	require.NoError(t, err)

	got, err := svc.Update(auditableCtx(t), keyManagerTestOU, "billing", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Billing (EU)", "consumerKey": "billing-client"},
	})
	require.NoError(t, err)
	assert.Equal(t, "Billing (EU)", got.DisplayName)
	assert.Equal(t, "Billing (EU)", keys["billing"].DisplayName)

	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "billing", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Billing", "consumerKey": "another-client"},
	})
	assert.ErrorIs(t, err, utils.ErrOAuth2KeyImmutable)
}

func TestOAuth2KeyGenerateTokenRefusesAPublicClient(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.authMethod = "none"

	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	assert.True(t, hasReason(err, keymanager.ReasonPublicClientNoCredentials), "%v", err)
	assert.Empty(t, srv.tokenRequests, "a public client has no secret to send")

	srv.grants = []string{"authorization_code"}
	_, err = svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	assert.True(t, hasReason(err, keymanager.ReasonPublicClientNoCredentials), "being public is said before a missing grant: %v", err)
}

func TestOAuth2KeyGenerateTokenSendsResourceIndicators(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)

	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{
		ConsumerSecret: "client-secret", Resources: []string{
			"https://api.example.com/orders", " https://api.example.com/orders ", "urn:example:billing", "https://api.example.com/a%20b",
		},
	})
	require.NoError(t, err)
	require.Len(t, srv.tokenRequests, 1)
	assert.Equal(t, []string{"https://api.example.com/orders", "urn:example:billing", "https://api.example.com/a%20b"},
		srv.tokenRequests[0].PostForm["resource"], "each sent once, repeated rather than joined (RFC 8707 §2)")

	for _, bad := range []string{"/relative", "https://api.example.com/orders#frag", "https://api.example.com/a b"} {
		_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name,
			&spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret", Resources: []string{bad}})
		assert.NotNil(t, utils.IsValidationError(err), "%q: %v", bad, err)
	}
	assert.Len(t, srv.tokenRequests, 1, "an invalid resource is refused before the key manager is asked")
}

func TestOAuth2KeyListFiltersAndPages(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
	createTestKey(t, svc)

	list, err := svc.List(context.Background(), keyManagerTestOU, " thunder ", repositories.Page{Limit: 10, Offset: 0})
	require.NoError(t, err)
	require.Len(t, repo.ListCalls(), 1)
	assert.Equal(t, "thunder", repo.ListCalls()[0].KeyManager)
	assert.Equal(t, repositories.Page{Limit: 10}, repo.ListCalls()[0].Page)
	assert.Equal(t, int32(1), *list.Pagination.Total)
	assert.Equal(t, int32(10), *list.Pagination.Limit)
}

func TestOAuth2KeyOnProvisionKeyManagerRecordsTheClient(t *testing.T) {
	svc, _, keys := newOAuth2KeyTestService(t, nil)
	key, err := svc.Create(auditableCtx(t), keyManagerTestOU, "billing", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Billing", "consumerKey": " billing-client "},
	})
	require.NoError(t, err)
	assert.Equal(t, "billing-client", key.ConsumerKey)
	assert.Nil(t, key.ConsumerSecret, "no secret is issued for a client created elsewhere")
	assert.Empty(t, keys[key.Name].RegistrationToken)
	// The client was created elsewhere, so deleting the key leaves it there; nothing is dialled.
	require.NoError(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, false))
	assert.Empty(t, keys)
}

func TestOAuth2KeyServicePassesOnWhatItCannotDo(t *testing.T) {
	dbDown := errors.New("database is down")
	orders := func(properties map[string]any) *spec.OAuth2KeyRequest {
		return &spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: properties}
	}
	ccProperties := func() map[string]any {
		return map[string]any{"client_name": "Orders", "grant_types": []any{"client_credentials"}}
	}

	t.Run("a list the repository cannot read", func(t *testing.T) {
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, nil)
		repo.ListFunc = func(context.Context, string, string, repositories.Page) ([]models.OAuth2Key, int64, error) {
			return nil, 0, dbDown
		}
		_, err := svc.List(context.Background(), keyManagerTestOU, "", repositories.Page{})
		require.ErrorIs(t, err, dbDown)
	})

	t.Run("a create without a spec", func(t *testing.T) {
		svc, _, _ := newOAuth2KeyTestService(t, newFakeIdentityServer(t))
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", nil)
		assert.NotNil(t, utils.IsValidationError(err))
	})

	t.Run("a name check the repository cannot make", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
		repo.GetFunc = func(context.Context, string, string) (*models.OAuth2Key, error) { return nil, dbDown }
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", orders(ccProperties()))
		require.ErrorIs(t, err, dbDown)
		assert.NotErrorIs(t, err, utils.ErrOAuth2KeyNotFound)
		assert.Nil(t, srv.registered, "nothing registered")
	})

	t.Run("a client name over the limit", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, _ := newOAuth2KeyTestService(t, srv)
		long := ccProperties()
		long["client_name"] = strings.Repeat("n", 256)
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", orders(long))
		assert.Equal(t, "The client_name property must be at most 255 characters.", utils.IsValidationError(err).Message)
		assert.Nil(t, srv.registered)

		key := createTestKey(t, svc)
		_, err = svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, orders(long))
		assert.NotNil(t, utils.IsValidationError(err))
		assert.Nil(t, srv.updated)
	})

	t.Run("a registration the key manager refuses", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, km, keys := newOAuth2KeyTestService(t, srv)
		km.Credential = "wrong-secret"
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", orders(ccProperties()))
		var callErr *keymanager.CallError
		require.ErrorAs(t, err, &callErr)
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, callErr.Reason)
		assert.Empty(t, keys)
	})

	t.Run("a registration answered without a client_id", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		srv.noClientID = true
		svc, _, keys := newOAuth2KeyTestService(t, srv)
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", orders(ccProperties()))
		var callErr *keymanager.CallError
		require.ErrorAs(t, err, &callErr)
		assert.Equal(t, "Its registration response has no client_id.", callErr.Message)
		assert.Empty(t, keys)
	})

	t.Run("a client the repository cannot record, nor the key manager delete", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		srv.deleteFails = true // the rollback's delete reaches a live client and fails
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
		repo.CreateFunc = func(context.Context, *models.OAuth2Key) error { return dbDown }
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", orders(ccProperties()))
		require.ErrorIs(t, err, dbDown, "the cause is the repository's, not the failed rollback's")
		assert.Equal(t, 1, srv.deleteAttempts, "the client was deleted again, once")
	})

	t.Run("a client another key already records is not rolled back", func(t *testing.T) {
		// A key manager that answers a registration with an existing client hands back another key's
		// client: deleting it would break that key.
		srv := newFakeIdentityServer(t)
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
		repo.CreateFunc = func(context.Context, *models.OAuth2Key) error { return utils.ErrOAuth2KeyClientTaken }
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", orders(ccProperties()))
		require.ErrorIs(t, err, utils.ErrOAuth2KeyClientTaken)
		assert.Zero(t, srv.deleteAttempts, "the client is left to the key that records it")
	})

	t.Run("an update without a spec", func(t *testing.T) {
		svc, _, _ := newOAuth2KeyTestService(t, newFakeIdentityServer(t))
		_, err := svc.Update(auditableCtx(t), keyManagerTestOU, "orders", nil)
		assert.NotNil(t, utils.IsValidationError(err))
	})

	t.Run("an update the repository cannot store", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
		key := createTestKey(t, svc)
		repo.UpdateFunc = func(context.Context, *models.OAuth2Key) error { return dbDown }
		_, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, orders(ccProperties()))
		require.ErrorIs(t, err, dbDown)
	})

	t.Run("a delete without an audit recorder, or that the repository cannot make", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, keys := newOAuth2KeyTestServiceWithRepo(t, srv)
		key := createTestKey(t, svc)
		require.ErrorIs(t, svc.Delete(context.Background(), keyManagerTestOU, key.Name, false), audit.ErrRecorderUnavailable)
		assert.Zero(t, srv.deletes, "the client is kept")

		repo.DeleteFunc = func(context.Context, string, uuid.UUID) error { return dbDown }
		require.ErrorIs(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, false), dbDown)
		assert.Contains(t, keys, key.Name)
	})
}

func TestOAuth2KeyGenerateTokenRefusesWhatItCannotSend(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	name := key.Name

	for label, req := range map[string]*spec.OAuth2KeyTokenRequest{
		"no request":        nil,
		"no secret":         {},
		"a secret too long": {ConsumerSecret: strings.Repeat("s", 4097)},
	} {
		_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, name, req)
		assert.NotNil(t, utils.IsValidationError(err), label)
	}

	resources := make([]string, 21)
	for i := range resources {
		resources[i] = fmt.Sprintf("https://api.example.com/r%d", i)
	}
	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret", Resources: resources})
	assert.Equal(t, "At most 20 resources may be requested.", utils.IsValidationError(err).Message)

	_, err = svc.GenerateToken(context.Background(), keyManagerTestOU, name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
	assert.Empty(t, srv.tokenRequests, "no token requested unrecorded")
}

func TestOAuth2KeyGenerateTokenSendsTheValidityPeriod(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	validity := int32(900)
	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name,
		&spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret", ValidityPeriod: &validity})
	require.NoError(t, err)
	require.Len(t, srv.tokenRequests, 1)
	assert.Equal(t, "900", srv.tokenRequests[0].PostForm.Get("expiry_time"))
}

func TestOAuth2KeyGenerateTokenWhenTheClientCannotBeReadBack(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	// The key manager fails the read: that is reported, rather than guessed past with a default.
	srv.readFails = true
	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	assert.True(t, hasReason(err, keymanager.ReasonUpstreamError), "%v", err)
	assert.Empty(t, srv.tokenRequests, "no token is asked for behind a failing key manager")
}

func TestOAuth2KeyGenerateTokenFallsBackOnlyWhenTheReadIsRefused(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)

	// The key manager refuses the read: the secret goes the default way, which this client accepts.
	srv.readStatus = http.StatusBadRequest
	got, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	require.NoError(t, err)
	assert.NotEmpty(t, got.AccessToken)

	// An answer that is not a refusal is reported, not guessed past.
	srv.readStatus = http.StatusConflict
	srv.tokenRequests = nil
	_, err = svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	assert.True(t, hasReason(err, keymanager.ReasonConflict), "%v", err)
	assert.Empty(t, srv.tokenRequests)
}

func TestOAuth2KeyGenerateTokenRetryThatGetsNoAnswerSaysSo(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	// The client's method is unknown, the first attempt is refused, and the retry finds the server down.
	srv.authMethod = ""
	srv.retryFails = true
	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "wrong"})
	require.Len(t, srv.tokenRequests, 2)
	assert.True(t, hasReason(err, keymanager.ReasonUpstreamError), "the outage, not the refusal: %v", err)

	srv.retryFails = false
	srv.tokenRequests = nil
	_, err = svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "wrong"})
	require.Len(t, srv.tokenRequests, 2)
	assert.True(t, hasReason(err, keymanager.ReasonTokenRequestRejected), "refused both ways keeps the first answer: %v", err)
}

func TestOAuth2KeyGenerateTokenIsRecordedBeforeTheClientIsRead(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.reads = nil
	_, err := svc.GenerateToken(context.Background(), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
	assert.Empty(t, srv.reads, "a read can rotate the registration token, so nothing is read unrecorded")
}

func TestOAuth2KeyStaleRegistrationTokenGivesWayToANewerOne(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, repo, keys := newOAuth2KeyTestServiceWithRepo(t, srv)
	key := createTestKey(t, svc)
	srv.regTokenStale = true
	// Another request stored a newer token after this one loaded the key.
	stored := keys[key.Name]
	stored.RegistrationToken = "registration-token-2"
	keys[key.Name] = stored
	repo.GetWithSecretFunc = func(context.Context, string, string) (*models.OAuth2Key, error) {
		loaded := keys[key.Name]
		loaded.RegistrationToken = "registration-token"
		return &loaded, nil
	}

	_, err := svc.Get(context.Background(), keyManagerTestOU, key.Name)
	require.NoError(t, err)
	assert.Equal(t, []string{"Bearer registration-token", "Bearer registration-token-2"}, srv.reads,
		"the stale token is tried first, then the newer one, not the provisioning credential")
	assert.Equal(t, "registration-token-2", keys[key.Name].RegistrationToken, "the newer token is kept")
}

func TestOAuth2KeyCreateRollbackOutlivesTheCaller(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
	ctx, cancel := context.WithCancel(auditableCtx(t))
	defer cancel()
	repo.CreateFunc = func(context.Context, *models.OAuth2Key) error {
		cancel()
		return errors.New("database is down")
	}
	_, err := svc.Create(ctx, keyManagerTestOU, "orders", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Orders", "grant_types": []any{"client_credentials"}},
	})
	require.Error(t, err)
	assert.Equal(t, 1, srv.deletes, "the client is deleted again although the caller has gone")
}

func TestOAuth2KeyEmptyOptionalPropertiesAreNotSent(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "orders", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Orders", "grant_types": []any{"client_credentials"}, "redirect_uris": []any{}, "token_endpoint_auth_method": "",
		},
	})
	require.NoError(t, err)
	assert.NotContains(t, srv.registered, "redirect_uris")
	assert.NotContains(t, srv.registered, "token_endpoint_auth_method")
	assert.Equal(t, "Orders", srv.registered["client_name"])
}

func TestOAuth2KeyOnAnKeyManagerThatIsGone(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, km, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	km.Handle = "renamed-away"
	_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret"})
	require.ErrorIs(t, err, utils.ErrKeyManagerNotFound)
}

func TestOAuth2KeyReplacementRegistrationTokenRefusedTooFallsBackToTheProvisioningCredential(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
	key := createTestKey(t, svc)
	// The stored token is refused; a request alongside has stored a newer one, which another then
	// replaced, so it is refused too.
	srv.regTokenStale, srv.alsoStale = true, "replacement-token"
	var cleared []string
	repo.ClearRegistrationFunc = func(_ context.Context, _ *models.OAuth2Key, rejected string) (string, bool, error) {
		cleared = append(cleared, rejected)
		if rejected == "registration-token" {
			return "replacement-token", false, nil
		}
		return "", true, nil
	}

	got, err := svc.Get(context.Background(), keyManagerTestOU, key.Name)
	require.NoError(t, err)
	assert.Equal(t, "Orders", got.Properties["client_name"])
	assert.Equal(t, []string{"Bearer registration-token", "Bearer replacement-token", "Bearer provisioning-token"}, srv.reads,
		"each refused token is dropped and whatever is stored then tried, down to the provisioning credential")
	assert.Equal(t, []string{"registration-token", "replacement-token"}, cleared, "only the tokens that were sent are cleared")
}

func TestResourceIndicatorsMustAlreadyBeURISyntax(t *testing.T) {
	for _, ok := range []string{"https://example.org/caf%C3%A9", "urn:example:orders", "https://api.example.com/v1?x=1&y=[2]"} {
		_, err := resourceIndicators([]string{ok})
		assert.NoError(t, err, ok)
	}
	for _, bad := range []string{"https://example.org/café", "https://example.org/a b", "https://example.org/%zz", "https://example.org/50%", "https://example.org/a\\b"} {
		_, err := resourceIndicators([]string{bad})
		require.NotNil(t, utils.IsValidationError(err), bad)
		assert.Contains(t, utils.IsValidationError(err).Message, "must be an absolute URI with no fragment", bad)
	}
}

func TestOAuth2KeyStaleRegistrationTokenThatCannotBeClearedStillAnswers(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
	key := createTestKey(t, svc)
	srv.regTokenStale = true
	repo.ClearRegistrationFunc = func(context.Context, *models.OAuth2Key, string) (string, bool, error) {
		return "", false, errors.New("database is down")
	}

	got, err := svc.Get(context.Background(), keyManagerTestOU, key.Name)
	require.NoError(t, err, "the token is cleared on a best-effort basis")
	assert.Equal(t, "Orders", got.Properties["client_name"])
}

func TestOAuth2KeyImportedReadsBackItsNameAndConsumerKey(t *testing.T) {
	// No identity server: a provision key manager's client is made there, and only recorded here.
	svc, _, _ := newOAuth2KeyTestService(t, nil)
	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "imported", &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{"client_name": "Imported", "consumerKey": "abc"},
	})
	require.NoError(t, err)

	got, err := svc.Get(context.Background(), keyManagerTestOU, "imported")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"client_name": "Imported", "consumerKey": "abc"}, got.Properties,
		"the edit page opens with the recorded name and consumer key, so the key can be renamed")
}

func TestOAuth2KeyDeleteCanKeepTheClient(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, keys := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	// The key manager cannot confirm the delete: the way out removes only the platform's record.
	srv.deleteFails = true
	require.Error(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, false))
	require.Contains(t, keys, key.Name)

	require.NoError(t, svc.Delete(auditableCtx(t), keyManagerTestOU, key.Name, true))
	assert.Empty(t, keys)
	assert.Zero(t, srv.deletes, "the client is not touched at the key manager")
}

func TestOAuth2KeyRegistrationTokenRefusedWith403IsKept(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, keys := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.regTokenForbidden = true

	_, err := svc.Get(context.Background(), keyManagerTestOU, key.Name)
	require.Error(t, err)
	assert.Equal(t, []string{"Bearer registration-token"}, srv.reads, "a 403 is not retried with another credential")
	assert.Equal(t, "registration-token", keys[key.Name].RegistrationToken, "and the token is kept")
}

func TestOAuth2KeyTokenScopesAreBounded(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	request := func(scopes []string) error {
		_, err := svc.GenerateToken(auditableCtx(t), keyManagerTestOU, key.Name,
			&spec.OAuth2KeyTokenRequest{ConsumerSecret: "client-secret", Scopes: scopes})
		return err
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("s%d", i)
	}
	assert.Equal(t, "At most 50 scopes may be requested.", utils.IsValidationError(request(many)).Message)
	assert.Contains(t, utils.IsValidationError(request([]string{"orders read"})).Message, "must be one word")
	assert.NotNil(t, utils.IsValidationError(request([]string{strings.Repeat("s", 256)})))
	assert.Empty(t, srv.tokenRequests, "nothing is requested for a refused list")
}

func TestOAuth2KeyPublicClientIsNotMadeConfidential(t *testing.T) {
	srv := newFakeIdentityServer(t)
	srv.authMethod = "none"
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)

	_, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Orders", "token_endpoint_auth_method": "client_secret_basic", "grant_types": []any{"client_credentials"},
		},
	})
	require.ErrorIs(t, err, utils.ErrOAuth2KeyImmutable)
	assert.Contains(t, err.Error(), "cannot be made confidential")
	assert.Nil(t, srv.updated, "nothing reached the key manager")

	// A public client staying public is updated as usual.
	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyRequest{
		KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Orders v2", "token_endpoint_auth_method": "none", "grant_types": []any{"client_credentials"},
		},
	})
	require.NoError(t, err)
}

// A public client keeps its setting when an update leaves it out, so a server's default for a missing
// member cannot make it confidential; and an update that could change it is refused when the client
// cannot be read.
func TestOAuth2KeyUpdateNeverMakesAPublicClientConfidentialSilently(t *testing.T) {
	t.Run("an update that leaves the method out keeps the client public", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		srv.authMethod = "none"
		svc, _, _ := newOAuth2KeyTestService(t, srv)
		key := createTestKey(t, svc)
		_, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyRequest{
			KeyManager: "thunder", Properties: map[string]any{"client_name": "Orders v2", "grant_types": []any{"client_credentials"}},
		})
		require.NoError(t, err)
		assert.Equal(t, "none", srv.updated["token_endpoint_auth_method"], "the client's own setting is sent")
	})
	t.Run("a confidential client's update that leaves the method out is sent as it is", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, _ := newOAuth2KeyTestService(t, srv)
		key := createTestKey(t, svc)
		_, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyRequest{
			KeyManager: "thunder", Properties: map[string]any{"client_name": "Orders v2", "grant_types": []any{"client_credentials"}},
		})
		require.NoError(t, err)
		assert.NotContains(t, srv.updated, "token_endpoint_auth_method")
	})
	for name, props := range map[string]map[string]any{
		"makes it confidential": {"client_name": "Orders", "token_endpoint_auth_method": "client_secret_basic"},
		"leaves the method out": {"client_name": "Orders"},
	} {
		t.Run("a client that cannot be read is not updated when the update "+name, func(t *testing.T) {
			srv := newFakeIdentityServer(t)
			svc, _, _ := newOAuth2KeyTestService(t, srv)
			key := createTestKey(t, svc)
			srv.readFails = true
			_, err := svc.Update(auditableCtx(t), keyManagerTestOU, key.Name, &spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: props})
			require.Error(t, err)
			assert.Nil(t, srv.updated, "nothing reached the key manager")
		})
	}
}

func TestOAuth2KeyNamesAndConsumerKeysAreBoundedInCharacters(t *testing.T) {
	svc, _, _ := newOAuth2KeyTestService(t, nil)
	create := func(handle string, properties map[string]any) error {
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, handle, &spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: properties})
		return err
	}
	require.NoError(t, create("cjk", map[string]any{"client_name": strings.Repeat("名", 255), "consumerKey": "abc"}),
		"255 characters, more bytes")
	assert.NotNil(t, utils.IsValidationError(create("long-key", map[string]any{"client_name": "x", "consumerKey": strings.Repeat("k", 256)})))
}

// capturingRecorder keeps the audit events recorded through it.
type capturingRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *capturingRecorder) Record(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *capturingRecorder) RecordSync(ctx context.Context, e audit.Event) error {
	r.Record(ctx, e)
	return nil
}

func (r *capturingRecorder) Close(context.Context) error { return nil }

// details lists the named detail of each intent record of action (the records whose outcome is not
// yet known).
func (r *capturingRecorder) details(action audit.Action, name string) []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []any{}
	for _, e := range r.events {
		if e.Action == action && e.Outcome == audit.OutcomeUnknown {
			out = append(out, e.Details[name])
		}
	}
	return out
}

// outcomeDetails lists the named detail of each outcome record of action.
func (r *capturingRecorder) outcomeDetails(action audit.Action, name string) []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []any{}
	for _, e := range r.events {
		if e.Action == action && e.Outcome != audit.OutcomeUnknown {
			out = append(out, e.Details[name])
		}
	}
	return out
}

// changes lists the change detail of each registration token rotation recorded.
func (r *capturingRecorder) changes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []string{}
	for _, e := range r.events {
		if e.Action == audit.ActionOAuth2KeyRotateRegistrationToken {
			change, _ := e.Details["change"].(string)
			out = append(out, change)
		}
	}
	return out
}

// An update, a delete and a token request record a change to the registration token as a read does:
// each can make the key manager rotate it, or refuse it.
func TestOAuth2KeyWritesRecordWhatTheyChangedInTheRegistrationToken(t *testing.T) {
	srv := newFakeIdentityServer(t)
	svc, _, _ := newOAuth2KeyTestService(t, srv)
	key := createTestKey(t, svc)
	srv.regTokenStale = true
	rec := &capturingRecorder{}
	_, err := svc.Update(audit.WithRecorder(context.Background(), rec), keyManagerTestOU, key.Name,
		&spec.OAuth2KeyRequest{KeyManager: "thunder", Properties: map[string]any{
			"client_name": "Orders v2", "grant_types": []any{"client_credentials"},
		}})
	require.NoError(t, err)
	assert.Equal(t, []string{"cleared"}, rec.changes(), "the update dropped the refused token")
}

// A read records what it changed in the stored registration token, and only what was stored.
func TestOAuth2KeyGetRecordsWhatItChangedInTheRegistrationToken(t *testing.T) {
	read := func(t *testing.T, svc OAuth2KeyService) []string {
		t.Helper()
		rec := &capturingRecorder{}
		_, err := svc.Get(audit.WithRecorder(context.Background(), rec), keyManagerTestOU, "orders")
		require.NoError(t, err)
		return rec.changes()
	}
	t.Run("nothing changed", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, _ := newOAuth2KeyTestService(t, srv)
		createTestKey(t, svc)
		assert.Empty(t, read(t, svc))
	})
	t.Run("a new token is stored", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, keys := newOAuth2KeyTestService(t, srv)
		createTestKey(t, svc)
		srv.rotateOnRead = true
		assert.Equal(t, []string{"rotated"}, read(t, svc))
		assert.Equal(t, "rotated-registration-token", keys["orders"].RegistrationToken)
	})
	t.Run("a new token that cannot be stored is not reported", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
		createTestKey(t, svc)
		srv.rotateOnRead = true
		repo.SetRegistrationFunc = func(context.Context, *models.OAuth2Key, string) (bool, error) {
			return false, errors.New("database is down")
		}
		assert.Empty(t, read(t, svc))
	})
	t.Run("a new token is not stored over one another request stored", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, keys := newOAuth2KeyTestServiceWithRepo(t, srv)
		createTestKey(t, svc)
		srv.rotateOnRead = true
		getWithSecret := repo.GetWithSecretFunc
		repo.GetWithSecretFunc = func(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error) {
			key, err := getWithSecret(ctx, ouID, handle)
			// A request alongside stores its own new token once this one has read the key.
			newer := keys[handle]
			newer.RegistrationToken = "newer-registration-token"
			keys[handle] = newer
			return key, err
		}
		assert.Empty(t, read(t, svc), "nothing this request stored")
		assert.Equal(t, "newer-registration-token", keys["orders"].RegistrationToken, "the newer token stays")
	})
	t.Run("a refused token is dropped", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, _ := newOAuth2KeyTestService(t, srv)
		createTestKey(t, svc)
		srv.regTokenStale = true
		assert.Equal(t, []string{"cleared"}, read(t, svc))
	})
	t.Run("a refused token that cannot be dropped is not reported", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
		createTestKey(t, svc)
		srv.regTokenStale = true
		repo.ClearRegistrationFunc = func(context.Context, *models.OAuth2Key, string) (string, bool, error) {
			return "", false, errors.New("database is down")
		}
		assert.Empty(t, read(t, svc))
	})
	t.Run("a token another request already replaced is not reported", func(t *testing.T) {
		srv := newFakeIdentityServer(t)
		svc, _, repo, _ := newOAuth2KeyTestServiceWithRepo(t, srv)
		createTestKey(t, svc)
		srv.regTokenStale = true
		repo.ClearRegistrationFunc = func(context.Context, *models.OAuth2Key, string) (string, bool, error) {
			return "newer-registration-token", false, nil
		}
		assert.Empty(t, read(t, svc))
	})
}
