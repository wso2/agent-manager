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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
	"github.com/wso2/agent-manager/agent-manager-service/utils/oidc"
)

const keyManagerTestOU = "01900000-0000-7000-8000-0000000000aa"

// keyManagerTestRepo records what the service stores and serves it back.
func keyManagerTestRepo(stored *models.KeyManager) (*repomocks.KeyManagerRepositoryMock, *[]models.KeyManager) {
	var writes []models.KeyManager
	repo := &repomocks.KeyManagerRepositoryMock{
		CreateFunc: func(_ context.Context, km *models.KeyManager) error {
			km.ID = uuid.Must(uuid.NewV7())
			km.CreatedAt, km.UpdatedAt = time.Now(), time.Now()
			if km.Credential != "" {
				km.CredentialEncrypted = []byte("sealed")
			}
			writes = append(writes, *km)
			return nil
		},
		UpdateFunc: func(_ context.Context, km *models.KeyManager) error {
			if km.Credential != "" && !km.HasCredential() {
				km.CredentialEncrypted = []byte("sealed")
			}
			writes = append(writes, *km)
			return nil
		},
		GetByHandleFunc: func(_ context.Context, _, handle string) (*models.KeyManager, error) {
			if stored == nil || stored.Handle != handle {
				return nil, utils.ErrKeyManagerNotFound
			}
			c := *stored
			return &c, nil
		},
		GetWithSecretFunc: func(_ context.Context, _, handle string) (*models.KeyManager, error) {
			if stored == nil || stored.Handle != handle {
				return nil, utils.ErrKeyManagerNotFound
			}
			c := *stored
			c.Credential = "s3cret"
			return &c, nil
		},
		DeleteFunc: func(context.Context, string, uuid.UUID) error { return nil },
	}
	return repo, &writes
}

// newKeyManagerTestService builds the service. Tests not about the SSRF checks allow private
// endpoints, so example.com hosts are not resolved.
func newKeyManagerTestService(repo *repomocks.KeyManagerRepositoryMock, allowPrivate bool) KeyManagerService {
	return NewKeyManagerService(repo, config.Config{
		KeyManagerAllowPrivateEndpoints: allowPrivate, KeyManagerAllowHTTPEndpoints: allowPrivate,
	}, discardLogger())
}

func ccProvisioning() *spec.KeyManagerProvisioning {
	return &spec.KeyManagerProvisioning{
		RegistrationEndpoint: "https://km.example.com/oauth2/register",
		Auth: spec.KeyManagerProvisioningAuth{
			Method: keymanager.AuthClientCredentials, ClientId: strPtr("admin-client"), ClientSecret: strPtr("s3cret"),
			Scopes: []string{"internal_dcr_create", " ", "internal_dcr_create"},
		},
	}
}

// registeringSpec is a spec of a type the platform registers clients on, with provisioning p to send.
func registeringSpec(typ string, p *spec.KeyManagerProvisioning) *spec.KeyManagerRequest {
	return &spec.KeyManagerRequest{
		DisplayName: "Prod", Type: typ,
		TokenEndpoint: "https://km.example.com/oauth2/token", Provisioning: p,
	}
}

// provisionSpec is a provision spec with the given token endpoint.
func provisionSpec(tokenEndpoint string) *spec.KeyManagerRequest {
	return &spec.KeyManagerRequest{DisplayName: "x", Type: models.KeyManagerTypeProvision, TokenEndpoint: tokenEndpoint}
}

// storedSpec is the spec of storedCC as its document reads it back, with provisioning to send.
func storedSpec(p *spec.KeyManagerProvisioning) *spec.KeyManagerRequest {
	return registeringSpec("thunderid", p)
}

// storedCC is a registered client_credentials key manager as the repository returns it.
func storedCC(typ string) *models.KeyManager {
	return &models.KeyManager{
		ID: uuid.Must(uuid.NewV7()), OUID: keyManagerTestOU, Handle: "prod", DisplayName: "Prod",
		Type: typ, CredentialEncrypted: []byte("sealed"), UpdatedAt: time.Now(),
		Config: models.KeyManagerConfig{
			TokenEndpoint:        "https://km.example.com/oauth2/token",
			RegistrationEndpoint: "https://km.example.com/oauth2/register",
			AuthMethod:           keymanager.AuthClientCredentials, ClientID: "admin-client",
		},
	}
}

func TestKeyManagerCreateProvision(t *testing.T) {
	repo, writes := keyManagerTestRepo(nil)
	svc := newKeyManagerTestService(repo, true)

	resp, err := svc.Create(auditableCtx(t), keyManagerTestOU, "asgardeo", &spec.KeyManagerRequest{
		DisplayName: "  Asgardeo  ", Type: models.KeyManagerTypeProvision,
		TokenEndpoint: "https://api.asgardeo.io/t/acme/oauth2/token", Description: strPtr("  Partner apps  "),
		AuthorizationEndpoint: strPtr("https://api.asgardeo.io/t/acme/oauth2/authorize"),
	})
	require.NoError(t, err)
	require.Len(t, *writes, 1)

	// No provisioning: the platform registers nothing, so there is no endpoint or credential to keep.
	stored := (*writes)[0]
	assert.Equal(t, models.KeyManagerTypeProvision, stored.Type)
	assert.False(t, stored.RegistersClients())
	assert.Equal(t, models.KeyManagerConfig{
		TokenEndpoint:         "https://api.asgardeo.io/t/acme/oauth2/token",
		AuthorizationEndpoint: "https://api.asgardeo.io/t/acme/oauth2/authorize",
	}, stored.Config)
	assert.Equal(t, "Partner apps", *stored.Description)
	assert.Empty(t, stored.Credential)

	assert.Equal(t, "asgardeo", resp.Name)
	assert.Equal(t, "Asgardeo", resp.DisplayName)
	assert.Equal(t, models.KeyManagerTypeProvision, resp.Type)
	assert.Nil(t, resp.Provisioning)
	assert.Equal(t, "https://api.asgardeo.io/t/acme/oauth2/authorize", resp.GetAuthorizationEndpoint())
	// A key on it records a client made there: its name here and its client ID.
	var names []string
	for _, p := range resp.KeyProperties {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{"client_name", "consumerKey"}, names)
}

func TestKeyManagerCreateKeepsSecretOutOfConfigAndResponse(t *testing.T) {
	repo, writes := keyManagerTestRepo(nil)
	svc := newKeyManagerTestService(repo, true)

	resp, err := svc.Create(auditableCtx(t), keyManagerTestOU, "thunder-prod", registeringSpec("thunderid", ccProvisioning()))
	require.NoError(t, err)

	stored := (*writes)[0]
	assert.Equal(t, "s3cret", stored.Credential, "the credential goes to the repository, which encrypts it")
	config, err := json.Marshal(stored.Config)
	require.NoError(t, err)
	assert.NotContains(t, string(config), "s3cret", "the secret never goes into the readable JSON")

	assert.Equal(t, "thunder-prod", resp.Name)
	assert.Equal(t, "thunderid", resp.Type)
	assert.True(t, resp.CredentialStored)
	assert.NotEmpty(t, resp.KeyProperties)
	require.NotNil(t, resp.Provisioning)
	assert.Equal(t, []string{"internal_dcr_create"}, resp.Provisioning.Auth.Scopes, "blank and repeated scopes are dropped")

	body, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "s3cret", "no secret in the response")
}

func TestKeyManagerCreateRejectsInvalidInput(t *testing.T) {
	strict, dev := false, true
	valid := func(edit func(*spec.KeyManagerRequest)) *spec.KeyManagerRequest {
		req := provisionSpec("https://km.example.com/token")
		edit(req)
		return req
	}
	registering := func(edit func(*spec.KeyManagerRequest)) *spec.KeyManagerRequest {
		req := registeringSpec("thunderid", ccProvisioning())
		edit(req)
		return req
	}
	cases := []struct {
		name         string
		allowPrivate bool
		handle       string
		req          *spec.KeyManagerRequest
	}{
		{"missing display name", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.DisplayName = "" })},
		{"missing token endpoint", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.TokenEndpoint = "" })},
		{"http refused by default", strict, "x", valid(func(r *spec.KeyManagerRequest) { r.TokenEndpoint = "http://km.example.com/token" })},
		{"private literal refused by default", strict, "x", valid(func(r *spec.KeyManagerRequest) { r.TokenEndpoint = "https://10.1.2.3/token" })},
		{"metadata literal refused by default", strict, "x", valid(func(r *spec.KeyManagerRequest) { r.TokenEndpoint = "https://169.254.169.254/token" })},
		{"not a URL", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.TokenEndpoint = "ftp://km.example.com/token" })},
		{"missing handle", dev, " ", valid(func(*spec.KeyManagerRequest) {})},
		{"bad handle", dev, "has space", valid(func(*spec.KeyManagerRequest) {})},
		{"reserved handle", dev, "discover", valid(func(*spec.KeyManagerRequest) {})},
		{"missing type", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.Type = "" })},
		{"unknown type", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.Type = "self-managed" })},
		{"provision with provisioning", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.Provisioning = ccProvisioning() })},
		{"description too long", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.Description = strPtr(strings.Repeat("d", 1025)) })},
		{"authorization endpoint not a URL", dev, "x", valid(func(r *spec.KeyManagerRequest) { r.AuthorizationEndpoint = strPtr("authorize") })},
		{"http authorization endpoint refused by default", strict, "x", valid(func(r *spec.KeyManagerRequest) {
			r.TokenEndpoint, r.AuthorizationEndpoint = "https://8.8.8.8/token", strPtr("http://km.example.com/authorize")
		})},
		{"unknown type with provisioning", dev, "x", registering(func(r *spec.KeyManagerRequest) { r.Type = "okta" })},
		{"registering type without provisioning", dev, "x", registering(func(r *spec.KeyManagerRequest) { r.Provisioning = nil })},
		{"registering type without a registration endpoint", dev, "x", registering(func(r *spec.KeyManagerRequest) { r.Provisioning.RegistrationEndpoint = " " })},
		{"a grant the type does not offer", dev, "x", registering(func(r *spec.KeyManagerRequest) {
			r.Provisioning.SupportedGrantTypes = []string{"client_credentials", "password"}
		})},
		{"no spec", dev, "x", nil},
		{"token endpoint too long", dev, "x", valid(func(r *spec.KeyManagerRequest) {
			r.TokenEndpoint = "https://km.example.com/" + strings.Repeat("t", 2048)
		})},
		{"authorization endpoint too long", dev, "x", valid(func(r *spec.KeyManagerRequest) {
			r.AuthorizationEndpoint = strPtr("https://km.example.com/" + strings.Repeat("a", 2048))
		})},
		{"client credentials without a client id", dev, "x", registering(func(r *spec.KeyManagerRequest) { r.Provisioning.Auth.ClientId = strPtr(" ") })},
		{"client id too long", dev, "x", registering(func(r *spec.KeyManagerRequest) { r.Provisioning.Auth.ClientId = strPtr(strings.Repeat("c", 256)) })},
		{"secret too long", dev, "x", registering(func(r *spec.KeyManagerRequest) {
			r.Provisioning.Auth.ClientSecret = strPtr(strings.Repeat("s", 4097))
		})},
		{"basic without a username", dev, "x", registering(func(r *spec.KeyManagerRequest) {
			r.Provisioning.Auth = spec.KeyManagerProvisioningAuth{Method: keymanager.AuthBasic, Password: strPtr("p")}
		})},
		{"api key without the key", dev, "x", registering(func(r *spec.KeyManagerRequest) {
			r.Provisioning.Auth = spec.KeyManagerProvisioningAuth{Method: keymanager.AuthAPIKey}
		})},
		{"an unknown auth method", dev, "x", registering(func(r *spec.KeyManagerRequest) {
			r.Provisioning.Auth = spec.KeyManagerProvisioningAuth{Method: "mtls"}
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, writes := keyManagerTestRepo(nil)
			svc := newKeyManagerTestService(repo, tc.allowPrivate)
			_, err := svc.Create(auditableCtx(t), keyManagerTestOU, tc.handle, tc.req)
			require.Error(t, err)
			assert.NotNil(t, utils.IsValidationError(err), "a 400, not a server error: %v", err)
			assert.Empty(t, *writes, "nothing is stored for a rejected request")
			if tc.handle == "discover" {
				assert.Equal(t, `The name "discover" is reserved. Choose another name for the key manager.`,
					utils.IsValidationError(err).Message)
			}
		})
	}
}

func TestKeyManagerEndpointRefusalsSayWhichRuleFailed(t *testing.T) {
	strict, dev := false, true
	for _, tc := range []struct {
		name, endpoint string
		allowPrivate   bool
		message        string
	}{
		{"not http", "ftp://km.example.com/token", dev, "The tokenEndpoint field is not a usable URL: url must use http or https."},
		{"credentials in it", "https://u:p@km.example.com/token", dev, "The tokenEndpoint field is not a usable URL: url must not include user information."},
		{"not a URL", "not a url", dev, "The tokenEndpoint field is not a usable URL: it is not an absolute URL."},
		{"http where https is required", "http://km.example.com/token", strict, "The tokenEndpoint field must be an https URL."},
		{"a private address", "https://10.1.2.3/token", strict, "The tokenEndpoint field must be on a public address that resolves."},
		{
			"a query string", "https://km.example.com/token?api_key=s3cret", dev,
			"The tokenEndpoint field must not carry user information, a query string or a fragment.",
		},
		{
			"an empty query", "https://km.example.com/token?", dev,
			"The tokenEndpoint field must not carry user information, a query string or a fragment.",
		},
		{
			"a fragment", "https://km.example.com/token#x", dev,
			"The tokenEndpoint field must not carry user information, a query string or a fragment.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := keyManagerTestRepo(nil)
			_, err := newKeyManagerTestService(repo, tc.allowPrivate).Create(auditableCtx(t), keyManagerTestOU, "x",
				provisionSpec(tc.endpoint))
			validation := utils.IsValidationError(err)
			require.NotNil(t, validation, "%v", err)
			assert.Equal(t, tc.message, validation.Message)
			assert.Empty(t, validation.Reason)
		})
	}
}

func TestKeyManagerCreateRejectsIncompleteCredential(t *testing.T) {
	repo, writes := keyManagerTestRepo(nil)
	svc := newKeyManagerTestService(repo, true)

	p := ccProvisioning()
	p.Auth.ClientSecret = nil
	_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "x", registeringSpec("thunderid", p))
	require.Error(t, err)
	assert.Contains(t, utils.IsValidationError(err).Message, "auth.clientSecret")

	p = ccProvisioning()
	p.Auth = spec.KeyManagerProvisioningAuth{Method: keymanager.AuthAPIKey, ApiKey: strPtr("k"), HeaderName: strPtr("Bad Header")}
	_, err = svc.Create(auditableCtx(t), keyManagerTestOU, "x", registeringSpec("thunderid", p))
	require.Error(t, err)
	assert.NotNil(t, utils.IsValidationError(err))

	p = ccProvisioning()
	p.Auth = spec.KeyManagerProvisioningAuth{Method: keymanager.AuthAPIKey, ApiKey: strPtr("key\r\nX-Injected: 1")}
	_, err = svc.Create(auditableCtx(t), keyManagerTestOU, "x", registeringSpec("thunderid", p))
	require.NotNil(t, utils.IsValidationError(err), "a key that cannot be a header value is refused before it is stored")
	assert.Equal(t, "auth.apiKey: the API key cannot contain a line break or another control character.", utils.IsValidationError(err).Message)

	p = ccProvisioning()
	p.Auth = spec.KeyManagerProvisioningAuth{Method: keymanager.AuthAPIKey, ApiKey: strPtr("k"), Scheme: strPtr("Bearer\r\nX-Injected: 1")}
	_, err = svc.Create(auditableCtx(t), keyManagerTestOU, "x", registeringSpec("thunderid", p))
	require.NotNil(t, utils.IsValidationError(err), "the scheme is written into the same header, so it is checked too")
	assert.Equal(t, `auth.scheme: scheme must be a single word, such as "Bearer".`, utils.IsValidationError(err).Message)
	assert.Empty(t, *writes)
}

func TestKeyManagerUpdateKeepsWhatItLeavesOut(t *testing.T) {
	existing := storedCC("thunderid")
	repo, writes := keyManagerTestRepo(existing)
	svc := newKeyManagerTestService(repo, true)

	// Provisioning left out keeps the stored block, credential included.
	update := storedSpec(nil)
	resp, err := svc.Update(auditableCtx(t), keyManagerTestOU, "prod", update)
	require.NoError(t, err)
	require.Len(t, *writes, 1)

	stored := (*writes)[0]
	assert.Equal(t, existing.DisplayName, stored.DisplayName)
	assert.Equal(t, existing.Config, stored.Config)
	assert.Empty(t, stored.Credential, "no new secret: the stored one is kept")
	assert.Equal(t, existing.UpdatedAt, stored.UpdatedAt, "the revision read is what the repository checks against")
	assert.True(t, resp.CredentialStored)
}

func TestKeyManagerUpdateKeepsSecretWhileMethodIsUnchanged(t *testing.T) {
	repo, writes := keyManagerTestRepo(storedCC("thunderid"))
	svc := newKeyManagerTestService(repo, true)

	p := ccProvisioning()
	p.Auth.ClientSecret = nil
	_, err := svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(p))
	require.NoError(t, err)
	assert.Empty(t, (*writes)[0].Credential)

	// Switching method needs the new method's credential: the stored one belongs to the old method.
	p.Auth = spec.KeyManagerProvisioningAuth{Method: keymanager.AuthBasic, Username: strPtr("admin")}
	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(p))
	require.Error(t, err)
	assert.Contains(t, utils.IsValidationError(err).Message, "auth.password")
}

func TestKeyManagerUpdateKeepsSecretOnlyForTheSameIdentity(t *testing.T) {
	// A new client ID or username needs its own secret: the stored one was entered for the previous
	// identity, and keeping it would switch who the platform acts as without a new credential.
	repo, _ := keyManagerTestRepo(storedCC("thunderid"))
	svc := newKeyManagerTestService(repo, true)
	p := ccProvisioning()
	p.Auth.ClientId, p.Auth.ClientSecret = strPtr("another-client"), nil
	_, err := svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(p))
	require.NotNil(t, utils.IsValidationError(err), "%v", err)
	assert.Equal(t, "auth.clientSecret is required when auth.clientId changes: the stored secret belongs to the "+
		"previous client.", utils.IsValidationError(err).Message)

	p.Auth.ClientSecret = strPtr("another-secret")
	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(p))
	require.NoError(t, err, "with its own secret, the new client is accepted")

	basic := storedCC("thunderid")
	basic.Config.AuthMethod, basic.Config.ClientID, basic.Config.Username = keymanager.AuthBasic, "", "admin"
	repo, writes := keyManagerTestRepo(basic)
	svc = newKeyManagerTestService(repo, true)
	p.Auth = spec.KeyManagerProvisioningAuth{Method: keymanager.AuthBasic, Username: strPtr("admin")}
	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(p))
	require.NoError(t, err, "the same user keeps the stored password")
	assert.Empty(t, (*writes)[0].Credential)
	p.Auth.Username = strPtr("someone-else")
	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(p))
	require.NotNil(t, utils.IsValidationError(err), "%v", err)
	assert.Equal(t, "auth.password is required when auth.username changes: the stored password belongs to the "+
		"previous user.", utils.IsValidationError(err).Message)
}

func TestKeyManagerUpdateDoesNotSendAKeptCredentialToAnotherServer(t *testing.T) {
	update := func(stored *models.KeyManager, req *spec.KeyManagerRequest) error {
		repo, _ := keyManagerTestRepo(stored)
		_, err := newKeyManagerTestService(repo, true).Update(auditableCtx(t), keyManagerTestOU, "prod", req)
		return err
	}
	moved := func(p *spec.KeyManagerProvisioning) *spec.KeyManagerRequest {
		req := storedSpec(p)
		req.TokenEndpoint = "https://elsewhere.example.com/oauth2/token"
		return req
	}

	// A client secret is sent to the token endpoint.
	err := update(storedCC("thunderid"), moved(nil))
	require.NotNil(t, utils.IsValidationError(err), "provisioning left out keeps the secret, which must not follow the endpoint: %v", err)
	assert.Equal(t, "The tokenEndpoint is on another server now, and the stored credential is only sent to the server it "+
		"was entered for. Enter auth.clientSecret again to use it there.", utils.IsValidationError(err).Message)
	kept := ccProvisioning()
	kept.Auth.ClientSecret = nil
	require.NotNil(t, utils.IsValidationError(update(storedCC("thunderid"), moved(kept))), "nor when the block is sent without it")
	require.NoError(t, update(storedCC("thunderid"), moved(ccProvisioning())), "entered again, it may go there")
	samePlace := storedSpec(kept)
	samePlace.TokenEndpoint = "https://km.example.com:443/oauth2/v2/token"
	require.NoError(t, update(storedCC("thunderid"), samePlace), "another path on the same server keeps it")
	// The client secret stays at the token endpoint, but the token minted with it goes to the
	// registration endpoint.
	err = update(storedCC("thunderid"), func() *spec.KeyManagerRequest {
		p := ccProvisioning()
		p.Auth.ClientSecret = nil
		p.RegistrationEndpoint = "https://elsewhere.example.com/register"
		return storedSpec(p)
	}())
	require.NotNil(t, utils.IsValidationError(err), "a token minted with the kept secret must not follow the registration endpoint: %v", err)
	assert.Equal(t, "The provisioning.registrationEndpoint is on another server now, and the stored credential is only "+
		"sent to the server it was entered for. Enter auth.clientSecret again to use it there.", utils.IsValidationError(err).Message)
	require.NoError(t, update(storedCC("thunderid"), func() *spec.KeyManagerRequest {
		p := ccProvisioning()
		p.Auth.ClientSecret = nil
		p.RegistrationEndpoint = "https://km.example.com/oauth2/v2/register"
		return storedSpec(p)
	}()), "another registration path on the same server keeps it")

	// A password or an API key is sent to the registration endpoint.
	for method, p := range map[string]spec.KeyManagerProvisioningAuth{
		keymanager.AuthBasic:  {Method: keymanager.AuthBasic, Username: strPtr("admin")},
		keymanager.AuthAPIKey: {Method: keymanager.AuthAPIKey, HeaderName: strPtr("Authorization")},
	} {
		stored := storedCC("wso2is")
		stored.Config.AuthMethod, stored.Config.ClientID, stored.Config.Username = method, "", utils.StrPointerAsStr(p.Username, "")
		req := storedSpec(&spec.KeyManagerProvisioning{RegistrationEndpoint: "https://elsewhere.example.com/register", Auth: p})
		req.Type = "wso2is"
		err := update(stored, req)
		require.NotNil(t, utils.IsValidationError(err), method)
		assert.Contains(t, utils.IsValidationError(err).Message, "provisioning.registrationEndpoint is on another server", method)

		stored = storedCC("wso2is")
		stored.Config.AuthMethod, stored.Config.ClientID, stored.Config.Username = method, "", utils.StrPointerAsStr(p.Username, "")
		req = storedSpec(&spec.KeyManagerProvisioning{RegistrationEndpoint: "https://km.example.com/oauth2/register", Auth: p})
		req.Type = "wso2is"
		req.TokenEndpoint = "https://elsewhere.example.com/oauth2/token"
		require.NoError(t, update(stored, req), "%s: not sent to the token endpoint", method)
	}
}

func TestKeyManagerUpdateRefusesWhatIsFixedAtCreation(t *testing.T) {
	external := &models.KeyManager{
		ID: uuid.Must(uuid.NewV7()), OUID: keyManagerTestOU, Handle: "imported", DisplayName: "Imported",
		Type: models.KeyManagerTypeProvision, Config: models.KeyManagerConfig{TokenEndpoint: "https://km.example.com/token"},
	}
	cases := []struct {
		name     string
		existing *models.KeyManager
		req      *spec.KeyManagerRequest
	}{
		{"type change", storedCC("thunderid"), registeringSpec("custom", ccProvisioning())},
		{"registering type made provision", storedCC("thunderid"), provisionSpec("https://km.example.com/oauth2/token")},
		{"provision made a registering type", external, registeringSpec("thunderid", ccProvisioning())},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, writes := keyManagerTestRepo(tc.existing)
			svc := newKeyManagerTestService(repo, true)
			_, err := svc.Update(auditableCtx(t), keyManagerTestOU, tc.existing.Handle, tc.req)
			require.Error(t, err)
			assert.ErrorIs(t, err, utils.ErrKeyManagerImmutable)
			assert.Nil(t, utils.IsValidationError(err), "a conflict with the current state, not a malformed request")
			assert.Empty(t, *writes)
		})
	}

	// The unchanged type is accepted, so a read-modify-write round trip still works.
	repo, _ := keyManagerTestRepo(storedCC("thunderid"))
	svc := newKeyManagerTestService(repo, true)
	_, err := svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(ccProvisioning()))
	require.NoError(t, err)

	// Provisioning sent for a provision one is malformed rather than a change of type.
	repo, _ = keyManagerTestRepo(external)
	withProvisioning := provisionSpec("https://km.example.com/token")
	withProvisioning.Provisioning = ccProvisioning()
	_, err = newKeyManagerTestService(repo, true).Update(auditableCtx(t), keyManagerTestOU, "imported", withProvisioning)
	assert.NotNil(t, utils.IsValidationError(err), "%v", err)
}

func TestKeyManagerUnknownHandleIsNotFound(t *testing.T) {
	repo, _ := keyManagerTestRepo(nil)
	svc := newKeyManagerTestService(repo, true)
	_, err := svc.Get(context.Background(), keyManagerTestOU, "nope")
	assert.ErrorIs(t, err, utils.ErrKeyManagerNotFound)
	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "nope", storedSpec(nil))
	assert.ErrorIs(t, err, utils.ErrKeyManagerNotFound)
	assert.ErrorIs(t, svc.Delete(auditableCtx(t), keyManagerTestOU, "nope"), utils.ErrKeyManagerNotFound)
}

func TestKeyManagerDeleteRefusesWithoutAuditRecorder(t *testing.T) {
	repo, _ := keyManagerTestRepo(storedCC("thunderid"))
	svc := newKeyManagerTestService(repo, true)
	err := svc.Delete(context.Background(), keyManagerTestOU, "prod")
	require.Error(t, err, "a credential change must not happen unrecorded")
	assert.Empty(t, repo.DeleteCalls())
}

func TestKeyManagerDiscover(t *testing.T) {
	// Each document names the issuer it is served for, as OpenID Connect Discovery §4.3 requires.
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := srv.URL + strings.TrimSuffix(r.URL.Path, "/.well-known/openid-configuration")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"token_endpoint":"https://km.example.com/oauth2/token",`+
				`"authorization_endpoint":"https://km.example.com/oauth2/authorize"}`, issuer)
		case "/other/.well-known/openid-configuration":
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"hello":"world"}`, issuer)
		case "/foreign/.well-known/openid-configuration":
			// Another tenant's document, on the same host.
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"token_endpoint":"https://km.example.com/oauth2/token"}`, srv.URL+"/other")
		case "/partial/.well-known/openid-configuration":
			// Endpoints saving would refuse even with private endpoints allowed: not http(s), or
			// carrying user information.
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"token_endpoint":"ftp://km.example.com/token",`+
				`"registration_endpoint":"https://user:pw@km.example.com/register",`+
				`"authorization_endpoint":"https://km.example.com/oauth2/authorize"}`, issuer)
		case "/unusable/.well-known/openid-configuration":
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"token_endpoint":"ftp://km.example.com/token","authorization_endpoint":"file:///etc/passwd"}`, issuer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	repo, _ := keyManagerTestRepo(nil)
	// The test server is plain http on loopback, which only allowPrivate reaches.
	svc := newKeyManagerTestService(repo, true)
	resp, err := svc.Discover(context.Background(), srv.URL+"/.well-known/openid-configuration")
	require.NoError(t, err)
	assert.Equal(t, "https://km.example.com/oauth2/token", *resp.TokenEndpoint)
	assert.Equal(t, "https://km.example.com/oauth2/authorize", *resp.AuthorizationEndpoint)
	assert.Nil(t, resp.RegistrationEndpoint, "an endpoint the document does not declare is left out")

	// Discover returns only the endpoints saving would accept.
	resp, err = svc.Discover(context.Background(), srv.URL+"/partial")
	require.NoError(t, err)
	assert.Nil(t, resp.TokenEndpoint, "an endpoint saving would refuse is left out")
	assert.Nil(t, resp.RegistrationEndpoint)
	assert.Equal(t, "https://km.example.com/oauth2/authorize", *resp.AuthorizationEndpoint)

	// Each failure says what went wrong, in words that name nothing about the network.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for url, cause := range map[string]string{
		srv.URL + "/other":    "the discovery document names no token, authorization or registration endpoint",
		srv.URL + "/unusable": errDiscoveryNoUsableEndpoints.Error(),
		srv.URL + "/foreign":  "the document names a different issuer",
		srv.URL + "/missing":  "discovery endpoint returned status 404",
		closed.URL:            "could not reach the discovery endpoint",
		"":                    "url is required",
		"ftp://km.example":    "url must be an absolute http(s) URL",
	} {
		_, err = svc.Discover(context.Background(), url)
		validation := utils.IsValidationError(err)
		require.NotNil(t, validation, "%q: a 400, not a server error: %v", url, err)
		assert.Equal(t, "The discovery document could not be read from that URL: "+cause+
			". Check the address, or enter the endpoints by hand.", validation.Message, url)
		assert.Empty(t, validation.Reason, "the message says it all")
	}

	strict := newKeyManagerTestService(repo, false)
	_, err = strict.Discover(context.Background(), srv.URL+"/.well-known/openid-configuration")
	require.Error(t, err, "the SSRF check refuses a loopback URL")
	_, err = strict.Discover(context.Background(), "http://93.184.216.34")
	validation := utils.IsValidationError(err)
	require.NotNil(t, validation, "a public http URL is refused too")
	assert.Contains(t, validation.Message, "the URL must be https")
}

func TestKeyManagerDiscoverKeepsOnlyEndpointsSavingAccepts(t *testing.T) {
	repo, _ := keyManagerTestRepo(nil)
	// A key manager behind an https proxy that still lists its internal http addresses.
	internal := &oidc.Document{
		TokenEndpoint:         "http://localhost:8095/oauth2/token",
		AuthorizationEndpoint: "http://localhost:8095/oauth2/authorize",
		RegistrationEndpoint:  "http://localhost:8095/oauth2/dcr/register",
	}
	strict := newKeyManagerTestService(repo, false).(*keyManagerService)
	assert.Equal(t, oidc.Document{}, strict.usableEndpoints(context.Background(), internal),
		"none of them could be saved, so none is filled in")

	mixed := &oidc.Document{
		TokenEndpoint:         "http://km.example.com/oauth2/token",
		AuthorizationEndpoint: "https://km.example.com/oauth2/authorize",
	}
	got := strict.usableEndpoints(context.Background(), mixed)
	assert.Empty(t, got.TokenEndpoint, "an http endpoint the platform calls is dropped")
	assert.Equal(t, mixed.AuthorizationEndpoint, got.AuthorizationEndpoint, "an https browser endpoint is kept without resolving it")

	lenient := newKeyManagerTestService(repo, true).(*keyManagerService)
	assert.Equal(t, *internal, lenient.usableEndpoints(context.Background(), internal),
		"with private endpoints allowed, every endpoint saving would accept is kept")

	assert.Equal(t, "The discovery document could not be read from that URL: "+errDiscoveryNoUsableEndpoints.Error()+
		". Check the address, or enter the endpoints by hand.", discoveryFailure(errDiscoveryNoUsableEndpoints))
}

func TestKeyManagerConfigurations(t *testing.T) {
	repo, _ := keyManagerTestRepo(nil)
	byName := map[string]spec.KeyManagerConfiguration{}
	for _, p := range newKeyManagerTestService(repo, true).Configurations() {
		byName[p.Type] = p
	}
	assert.Len(t, byName, 4)
	for _, name := range []string{"thunderid", "wso2is", "asgardeo", "custom"} {
		assert.Contains(t, byName, name)
	}
	assert.NotContains(t, byName, "provision", "provision is not a type the platform registers clients on")
	assert.Equal(t, "ThunderID", byName["thunderid"].DisplayName)
	var grants []string
	for _, g := range byName["thunderid"].GrantTypes {
		grants = append(grants, g.Value)
	}
	assert.Equal(t, []string{"authorization_code", "refresh_token", "client_credentials"}, grants)
	assert.Len(t, byName["asgardeo"].GrantTypes, 3, "no password or implicit grant")
}

// keyProperty finds a property by name in a key manager's status.
func keyProperty(t *testing.T, doc *spec.KeyManager, name string) spec.KeyManagerKeyProperty {
	t.Helper()
	for _, p := range doc.KeyProperties {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("%s declares no %s property", doc.Name, name)
	return spec.KeyManagerKeyProperty{}
}

func TestKeyManagerKeyProperties(t *testing.T) {
	// The OAuth2 key form is built from these: declared defaults reach it, and the grants it offers
	// are the ones the key manager allows.
	for _, typ := range []string{"wso2is", "asgardeo"} {
		repo, _ := keyManagerTestRepo(nil)
		doc, err := newKeyManagerTestService(repo, true).Create(auditableCtx(t), keyManagerTestOU, "x",
			registeringSpec(typ, ccProvisioning()))
		require.NoError(t, err)
		assert.Equal(t, "JWT", keyProperty(t, doc, "token_type_extension").Default, typ)
		assert.Equal(t, []string{"client_credentials"}, keyProperty(t, doc, keymanager.PropertyGrantTypes).Default, typ)
		assert.Len(t, keyProperty(t, doc, keymanager.PropertyGrantTypes).Options, 3, typ)
		assert.Nil(t, keyProperty(t, doc, "client_name").Default, "no default is declared for the application name")
		assert.Equal(t, keymanager.PropertyGrantTypes, keyProperty(t, doc, "redirect_uris").RequiredWhen.Property)
	}

	p := ccProvisioning()
	p.SupportedGrantTypes = []string{" refresh_token ", "client_credentials", "refresh_token"}
	repo, writes := keyManagerTestRepo(nil)
	doc, err := newKeyManagerTestService(repo, true).Create(auditableCtx(t), keyManagerTestOU, "x", registeringSpec("asgardeo", p))
	require.NoError(t, err)
	assert.Equal(t, []string{"refresh_token", "client_credentials"}, (*writes)[0].Config.SupportedGrantTypes, "trimmed and deduplicated")
	assert.Equal(t, []string{"refresh_token", "client_credentials"}, doc.Provisioning.SupportedGrantTypes)
	grants := keyProperty(t, doc, keymanager.PropertyGrantTypes)
	require.Len(t, grants.Options, 2)
	assert.Equal(t, "refresh_token", grants.Options[0].Value)
	assert.Equal(t, "client_credentials", grants.Options[1].Value)
	assert.Equal(t, []string{"client_credentials"}, grants.Default, "the default survives when it is allowed")
}

func TestKeyManagerDriverIsReusedUntilItChanges(t *testing.T) {
	existing := storedCC("thunderid")
	repo, _ := keyManagerTestRepo(existing)
	svc := newKeyManagerTestService(repo, true)

	_, first, err := svc.Driver(context.Background(), keyManagerTestOU, "prod")
	require.NoError(t, err)
	_, again, err := svc.Driver(context.Background(), keyManagerTestOU, "prod")
	require.NoError(t, err)
	assert.Same(t, first, again, "the same driver, so its provisioning token is reused")

	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(nil))
	require.NoError(t, err)
	_, rebuilt, err := svc.Driver(context.Background(), keyManagerTestOU, "prod")
	require.NoError(t, err)
	assert.NotSame(t, first, rebuilt, "an update drops the cached driver")

	existing.UpdatedAt = existing.UpdatedAt.Add(time.Second)
	_, edited, err := svc.Driver(context.Background(), keyManagerTestOU, "prod")
	require.NoError(t, err)
	assert.NotSame(t, rebuilt, edited, "a newer revision is never served an older driver")

	// Deleted and recreated with the same handle, at the very same revision time.
	existing.ID = uuid.Must(uuid.NewV7())
	_, recreated, err := svc.Driver(context.Background(), keyManagerTestOU, "prod")
	require.NoError(t, err)
	assert.NotSame(t, edited, recreated, "another row is never served the old row's driver")
}

func TestKeyManagerServicePassesOnWhatItCannotDo(t *testing.T) {
	dbDown := errors.New("database is down")

	t.Run("a list the repository cannot read", func(t *testing.T) {
		repo, _ := keyManagerTestRepo(nil)
		repo.ListFunc = func(context.Context, string, repositories.Page) ([]models.KeyManager, int64, error) {
			return nil, 0, dbDown
		}
		_, err := newKeyManagerTestService(repo, true).List(context.Background(), keyManagerTestOU, repositories.Page{})
		require.ErrorIs(t, err, dbDown)
		assert.NotErrorIs(t, err, utils.ErrKeyManagerNotFound)
	})

	t.Run("an update without a spec", func(t *testing.T) {
		repo, writes := keyManagerTestRepo(storedCC("thunderid"))
		_, err := newKeyManagerTestService(repo, true).Update(auditableCtx(t), keyManagerTestOU, "prod", nil)
		assert.NotNil(t, utils.IsValidationError(err))
		assert.Empty(t, *writes)
	})

	t.Run("an update with an invalid common field", func(t *testing.T) {
		repo, writes := keyManagerTestRepo(storedCC("thunderid"))
		req := storedSpec(nil)
		req.DisplayName = " "
		_, err := newKeyManagerTestService(repo, true).Update(auditableCtx(t), keyManagerTestOU, "prod", req)
		assert.NotNil(t, utils.IsValidationError(err))
		assert.Empty(t, *writes)
	})

	t.Run("an update the repository cannot store", func(t *testing.T) {
		repo, _ := keyManagerTestRepo(storedCC("thunderid"))
		repo.UpdateFunc = func(context.Context, *models.KeyManager) error { return dbDown }
		_, err := newKeyManagerTestService(repo, true).Update(auditableCtx(t), keyManagerTestOU, "prod", storedSpec(nil))
		require.ErrorIs(t, err, dbDown)
	})

	t.Run("nothing changes without an audit recorder", func(t *testing.T) {
		repo, writes := keyManagerTestRepo(storedCC("thunderid"))
		svc := newKeyManagerTestService(repo, true)
		_, err := svc.Create(context.Background(), keyManagerTestOU, "new", registeringSpec("thunderid", ccProvisioning()))
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		_, err = svc.Update(context.Background(), keyManagerTestOU, "prod", storedSpec(nil))
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		assert.Empty(t, *writes)
	})
}

func TestKeyManagerDriverRefusesWhatItCannotBuild(t *testing.T) {
	t.Run("a provisioning credential with an unknown method", func(t *testing.T) {
		stored := storedCC("thunderid")
		stored.Config.AuthMethod = "mtls"
		repo, _ := keyManagerTestRepo(stored)
		_, _, err := newKeyManagerTestService(repo, true).Driver(context.Background(), keyManagerTestOU, "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unusable provisioning credential")
	})

	t.Run("a type this build does not provide", func(t *testing.T) {
		repo, _ := keyManagerTestRepo(storedCC("okta"))
		_, _, err := newKeyManagerTestService(repo, true).Driver(context.Background(), keyManagerTestOU, "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `of type "okta", which this build does not provide`)
	})
}

func TestDiscoveryFailureNeverEchoesAURL(t *testing.T) {
	assert.Equal(t, keyManagerDiscoveryFailed,
		discoveryFailure(fmt.Errorf("%w: redirected to https://10.0.0.7/login", utils.ErrInvalidURL)))
	assert.Equal(t, keyManagerDiscoveryFailed, discoveryFailure(errors.New("dial tcp: i/o timeout")))
	assert.Contains(t, discoveryFailure(fmt.Errorf("%w: discovery endpoint returned status 404", utils.ErrInvalidURL)),
		"that URL: discovery endpoint returned status 404.")
}

func TestDriverCacheDropsExpiredDriversAsItGrows(t *testing.T) {
	c := &driverCache{entries: map[string]cachedDriver{"old": {expires: time.Now().Add(-time.Minute)}}}
	c.put("new", nil)
	_, kept := c.entries["old"]
	assert.False(t, kept)
	_, ok := c.get("new")
	assert.True(t, ok)
}

func TestDriverCacheSharesTheFirstDriverCachedForARevision(t *testing.T) {
	build := func() keymanager.KeyManager {
		drv, ok := keymanager.New("thunderid", keymanager.Config{
			TokenEndpoint: "https://km.example.com/oauth2/token", RegistrationEndpoint: "https://km.example.com/oauth2/register",
		}, keymanager.Anonymous(http.DefaultClient))
		require.True(t, ok)
		return drv
	}
	first, second := build(), build()
	var c driverCache
	assert.Same(t, first, c.put("rev", first))
	// Two requests that both missed: the second gets the first one's driver, and its provisioning token.
	assert.Same(t, first, c.put("rev", second))
	cached, ok := c.get("rev")
	require.True(t, ok)
	assert.Same(t, first, cached)
}

func TestKeyManagerNameAndDescriptionAreCountedInCharacters(t *testing.T) {
	create := func(name, description string) error {
		repo, _ := keyManagerTestRepo(nil)
		req := registeringSpec("thunderid", ccProvisioning())
		req.DisplayName, req.Description = name, &description
		_, err := newKeyManagerTestService(repo, true).Create(auditableCtx(t), keyManagerTestOU, "x", req)
		return err
	}
	require.NoError(t, create(strings.Repeat("é", 255), strings.Repeat("名", 1024)), "multi-byte characters count once each")
	require.NotNil(t, utils.IsValidationError(create(strings.Repeat("é", 256), "")))
	require.NotNil(t, utils.IsValidationError(create("Prod", strings.Repeat("名", 1025))))

	basic := func(username string) error {
		repo, _ := keyManagerTestRepo(nil)
		p := &spec.KeyManagerProvisioning{
			RegistrationEndpoint: "https://km.example.com/oauth2/register",
			Auth:                 spec.KeyManagerProvisioningAuth{Method: keymanager.AuthBasic, Username: &username, Password: strPtr("secret")},
		}
		_, err := newKeyManagerTestService(repo, true).Create(auditableCtx(t), keyManagerTestOU, "x", registeringSpec("wso2is", p))
		return err
	}
	require.NoError(t, basic(strings.Repeat("é", 255)), "a username is counted in characters too")
	err := basic("team:operator")
	require.NotNil(t, utils.IsValidationError(err), "HTTP Basic would read the rest as the password")
	assert.Contains(t, utils.IsValidationError(err).Message, "auth.username cannot contain a colon")
	err = basic(strings.Repeat("é", 256))
	require.NotNil(t, utils.IsValidationError(err))
	assert.Equal(t, "The auth.username field must be at most 255 characters.", utils.IsValidationError(err).Message)
}

func TestKeyManagerEndpointLengthIsCountedInCharacters(t *testing.T) {
	create := func(endpoint string) error {
		repo, _ := keyManagerTestRepo(nil)
		_, err := newKeyManagerTestService(repo, true).Create(auditableCtx(t), keyManagerTestOU, "x", provisionSpec(endpoint))
		return err
	}
	base := "https://km.example.com/"
	require.NoError(t, create(base+strings.Repeat("é", keyManagerMaxURL-len(base))), "2048 characters, more bytes")
	require.NotNil(t, utils.IsValidationError(create(base+strings.Repeat("é", keyManagerMaxURL-len(base)+1))))
}

func TestKeyManagerBoundsItsLists(t *testing.T) {
	create := func(p *spec.KeyManagerProvisioning) error {
		repo, _ := keyManagerTestRepo(nil)
		_, err := newKeyManagerTestService(repo, true).Create(auditableCtx(t), keyManagerTestOU, "x", registeringSpec("thunderid", p))
		return err
	}
	// Repeated valid values: deduplicated they would pass, so only the cap, applied first, refuses them.
	repeated := func(v string, n int) []string { return slices.Repeat([]string{v}, n) }

	p := ccProvisioning()
	p.Auth.Scopes = repeated("internal_dcr_create", keyManagerMaxListItems+1)
	err := create(p)
	require.NotNil(t, utils.IsValidationError(err))
	assert.Equal(t, "The auth.scopes field can list at most 50 scopes.", utils.IsValidationError(err).Message)
	p.Auth.Scopes = repeated("internal_dcr_create", keyManagerMaxListItems)
	require.NoError(t, create(p), "the limit itself is allowed")

	p = ccProvisioning()
	p.SupportedGrantTypes = repeated("client_credentials", keyManagerMaxListItems+1)
	err = create(p)
	require.NotNil(t, utils.IsValidationError(err))
	assert.Equal(t, "The provisioning.supportedGrantTypes field can list at most 50 grant types.", utils.IsValidationError(err).Message)
	p.SupportedGrantTypes = repeated("client_credentials", keyManagerMaxListItems)
	require.NoError(t, create(p))
}

func TestKeyManagerLogsCarryTheRequestCorrelationID(t *testing.T) {
	var out strings.Builder
	l := slog.New(slog.NewTextHandler(&out, nil))
	ctx := context.WithValue(context.Background(), utils.CorrelationIdCtxKey(), "req-123")
	withCorrelation(ctx, l).Info("Key manager deleted")
	assert.Contains(t, out.String(), "correlationId=req-123")
	out.Reset()
	withCorrelation(context.Background(), l).Info("no request")
	assert.Contains(t, out.String(), "correlationId=-", "a call outside a request is marked as such")
}

func TestKeyManagerPrivateAddressesAndHTTPAreAllowedSeparately(t *testing.T) {
	create := func(allowPrivate, allowHTTP bool, endpoint string) error {
		repo, _ := keyManagerTestRepo(nil)
		svc := NewKeyManagerService(repo, config.Config{
			KeyManagerAllowPrivateEndpoints: allowPrivate, KeyManagerAllowHTTPEndpoints: allowHTTP,
		}, discardLogger())
		_, err := svc.Create(auditableCtx(t), keyManagerTestOU, "x", provisionSpec(endpoint))
		return err
	}
	message := func(err error) string {
		require.NotNil(t, utils.IsValidationError(err), "%v", err)
		return utils.IsValidationError(err).Message
	}

	// An identity server inside the network, over https: only private addresses need allowing.
	require.NoError(t, create(true, false, "https://10.0.0.5/oauth2/token"))
	assert.Equal(t, "The tokenEndpoint field must be an https URL.", message(create(true, false, "http://10.0.0.5/oauth2/token")),
		"allowing private addresses does not allow http")
	// http on its own does not open private addresses.
	assert.Equal(t, "The tokenEndpoint field must be on a public address that resolves.", message(create(false, true, "http://10.0.0.5/oauth2/token")))
	require.NoError(t, create(true, true, "http://10.0.0.5/oauth2/token"), "both, for local development")
	assert.Equal(t, "The tokenEndpoint field must be an https URL.", message(create(false, false, "http://10.0.0.5/oauth2/token")))
}

// A key manager keeps how gateways trust its tokens, whoever manages its clients, and serves it back.
func TestKeyManagerKeepsTrustFields(t *testing.T) {
	repo, writes := keyManagerTestRepo(nil)
	svc := newKeyManagerTestService(repo, true)

	req := provisionSpec("https://km.example.com/oauth2/token")
	req.Issuer = strPtr("  https://km.example.com/oauth2/token  ")
	req.JwksUri = strPtr("https://km.example.com/oauth2/jwks")
	req.JwksSkipTlsVerify = spec.PtrBool(true)
	resp, err := svc.Create(auditableCtx(t), keyManagerTestOU, "partner", req)
	require.NoError(t, err)
	stored := (*writes)[0].Config
	assert.Equal(t, "https://km.example.com/oauth2/token", stored.Issuer, "trimmed")
	assert.Equal(t, "https://km.example.com/oauth2/jwks", stored.JWKSURI)
	assert.True(t, stored.JWKSSkipTLSVerify)
	assert.Equal(t, "https://km.example.com/oauth2/token", *resp.Issuer)
	assert.Equal(t, "https://km.example.com/oauth2/jwks", *resp.JwksUri)
	assert.True(t, *resp.JwksSkipTlsVerify)

	// Skipping TLS verification is about the JWKS fetch, so it goes with the JWKS URI.
	req = provisionSpec("https://km.example.com/oauth2/token")
	req.JwksSkipTlsVerify = spec.PtrBool(true)
	resp, err = svc.Create(auditableCtx(t), keyManagerTestOU, "bare", req)
	require.NoError(t, err)
	assert.False(t, (*writes)[1].Config.JWKSSkipTLSVerify)
	assert.Nil(t, resp.Issuer)
	assert.Nil(t, resp.JwksUri)
	assert.Nil(t, resp.JwksSkipTlsVerify)

	// Changing the provisioning keeps them.
	existing := storedCC("thunderid")
	existing.Config.Issuer, existing.Config.JWKSURI = "https://km.example.com", "https://km.example.com/jwks"
	repo, writes = keyManagerTestRepo(existing)
	svc = newKeyManagerTestService(repo, true)
	update := storedSpec(ccProvisioning())
	update.Issuer, update.JwksUri = strPtr(existing.Config.Issuer), strPtr(existing.Config.JWKSURI)
	_, err = svc.Update(auditableCtx(t), keyManagerTestOU, "prod", update)
	require.NoError(t, err)
	assert.Equal(t, existing.Config.Issuer, (*writes)[0].Config.Issuer)
	assert.Equal(t, existing.Config.JWKSURI, (*writes)[0].Config.JWKSURI)
}

// The JWKS URI is fetched by gateways, not the platform, so it is checked as a URL but not resolved; the
// issuer is the iss claim, any string within the limit.
func TestKeyManagerRefusesInvalidTrustFields(t *testing.T) {
	repo, _ := keyManagerTestRepo(storedCC("thunderid"))
	strict := newKeyManagerTestService(repo, false)
	for _, tc := range []struct {
		name, issuer, jwks, message string
	}{
		{"http JWKS URI", "", "http://km.example.com/jwks", "The jwksUri field must be an https URL."},
		{"not a URL", "", "km.example.com/jwks", "The jwksUri field must be an absolute http(s) URL."},
		{"other scheme", "", "ftp://km.example.com/jwks", "The jwksUri field must be an absolute http(s) URL."},
		{
			"credentials in the JWKS URI", "", "https://u:p@km.example.com/jwks",
			"The jwksUri field must not carry user information, a query string or a fragment.",
		},
		{
			"a query in the JWKS URI", "", "https://km.example.com/jwks?token=s3cret",
			"The jwksUri field must not carry user information, a query string or a fragment.",
		},
		{"long issuer", strings.Repeat("é", 2049), "", "The issuer field must be at most 2048 characters."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := storedSpec(nil)
			update.Issuer, update.JwksUri = utils.StrAsStrPointerIfNotEmpty(tc.issuer), utils.StrAsStrPointerIfNotEmpty(tc.jwks)
			_, err := strict.Update(auditableCtx(t), keyManagerTestOU, "prod", update)
			validation := utils.IsValidationError(err)
			require.NotNil(t, validation, err)
			assert.Equal(t, tc.message, validation.Message)
		})
	}

	update := storedSpec(nil)
	update.Issuer, update.JwksUri = strPtr("agent-manager"), strPtr("https://km.example.com/jwks")
	_, err := strict.Update(auditableCtx(t), keyManagerTestOU, "prod", update)
	require.NoError(t, err, "an issuer need not be a URL, and an https JWKS URI is not resolved")
}

// Discovery fills in the issuer and the JWKS URI too, leaving out a JWKS URI saving would refuse.
func TestKeyManagerDiscoverFillsTrustFields(t *testing.T) {
	repo, _ := keyManagerTestRepo(nil)
	svc := newKeyManagerTestService(repo, false).(*keyManagerService)
	got := svc.usableEndpoints(context.Background(), &oidc.Document{
		Issuer: "https://km.example.com", JWKSURI: "https://km.example.com/jwks",
	})
	assert.Equal(t, oidc.Document{Issuer: "https://km.example.com", JWKSURI: "https://km.example.com/jwks"}, got)

	got = svc.usableEndpoints(context.Background(), &oidc.Document{
		Issuer: strings.Repeat("a", 2049), JWKSURI: "http://km.example.com/jwks",
	})
	assert.Equal(t, oidc.Document{}, got, "an over-long issuer and an http JWKS URI are left out")
}

// The audit record names the trust inputs: which tokens a gateway trusting the key manager accepts.
func TestKeyManagerAuditRecordsTrustFields(t *testing.T) {
	km := storedCC("thunderid")
	km.Config.Issuer, km.Config.JWKSURI, km.Config.JWKSSkipTLSVerify = "https://km", "https://km/jwks", true
	e := audit.BuildEvent(context.Background(), audit.ActionKeyManagerUpdate, keyManagerAuditOptions(km, false)...)
	assert.Equal(t, "https://km", e.Details["issuer"])
	assert.Equal(t, "https://km/jwks", e.Details["jwksUri"])
	assert.Equal(t, true, e.Details["jwksSkipTlsVerify"])

	km.Config.Issuer, km.Config.JWKSURI = "", ""
	e = audit.BuildEvent(context.Background(), audit.ActionKeyManagerUpdate, keyManagerAuditOptions(km, false)...)
	assert.NotContains(t, e.Details, "issuer")
	assert.NotContains(t, e.Details, "jwksSkipTlsVerify")
}
