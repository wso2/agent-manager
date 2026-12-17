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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/oidc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const identityProviderTestOU = "01900000-0000-7000-8000-0000000000aa"

// identityProviderTestRepo records what the service stores and serves it back.
func identityProviderTestRepo(stored *models.IdentityProvider) (*repomocks.IdentityProviderRepositoryMock, *[]models.IdentityProvider) {
	var writes []models.IdentityProvider
	repo := &repomocks.IdentityProviderRepositoryMock{
		CreateFunc: func(_ context.Context, idp *models.IdentityProvider) error {
			idp.ID = uuid.Must(uuid.NewV7())
			idp.CreatedAt, idp.UpdatedAt = time.Now(), time.Now()
			if idp.Credential != "" {
				id := uuid.Must(uuid.NewV7())
				idp.CredentialRef = &id
			}
			writes = append(writes, *idp)
			return nil
		},
		UpdateFunc: func(_ context.Context, idp *models.IdentityProvider) error {
			if idp.Credential != "" && idp.CredentialRef == nil {
				id := uuid.Must(uuid.NewV7())
				idp.CredentialRef = &id
			}
			writes = append(writes, *idp)
			return nil
		},
		GetByHandleFunc: func(_ context.Context, _, handle string) (*models.IdentityProvider, error) {
			if stored == nil || stored.Handle != handle {
				return nil, utils.ErrIdentityProviderNotFound
			}
			c := *stored
			return &c, nil
		},
		GetWithSecretFunc: func(_ context.Context, _, handle string) (*models.IdentityProvider, error) {
			if stored == nil || stored.Handle != handle {
				return nil, utils.ErrIdentityProviderNotFound
			}
			c := *stored
			c.Credential = "s3cret"
			return &c, nil
		},
		DeleteFunc: func(context.Context, string, uuid.UUID) error { return nil },
		// No other identity provider, unless a test serves some.
		ListFunc: func(context.Context, string, repositories.Page) ([]models.IdentityProvider, int64, error) {
			return nil, 0, nil
		},
	}
	return repo, &writes
}

// newIdentityProviderTestService builds the service. Tests not about the SSRF checks allow private
// endpoints, so example.com hosts are not resolved.
func newIdentityProviderTestService(repo *repomocks.IdentityProviderRepositoryMock, allowPrivate bool) IdentityProviderService {
	return NewIdentityProviderService(repo, config.Config{
		IdentityProviderAllowPrivateEndpoints: allowPrivate, IdentityProviderAllowHTTPEndpoints: allowPrivate,
	}, discardLogger())
}

func ccProvisioning() *apiv1.IdentityProviderProvisioning {
	return &apiv1.IdentityProviderProvisioning{
		RegistrationEndpoint: "https://idp.example.com/oauth2/register",
		Auth: apiv1.IdentityProviderProvisioningAuth{
			Method: keymanager.AuthClientCredentials, ClientId: strPtr("admin-client"), ClientSecret: strPtr("s3cret"),
			Scopes: []string{"internal_dcr_create", " ", "internal_dcr_create"},
		},
	}
}

// registeringSpec is a spec of a type the platform registers clients on, with provisioning p to send.
func registeringSpec(typ string, p *apiv1.IdentityProviderProvisioning) *apiv1.IdentityProviderSpec {
	return &apiv1.IdentityProviderSpec{
		DisplayName: "Prod", Type: typ,
		TokenEndpoint: "https://idp.example.com/oauth2/token", Provisioning: p,
	}
}

// provisionSpec is a provision spec with the given token endpoint.
func provisionSpec(tokenEndpoint string) *apiv1.IdentityProviderSpec {
	return &apiv1.IdentityProviderSpec{DisplayName: "x", Type: models.IdentityProviderTypeProvision, TokenEndpoint: tokenEndpoint}
}

// storedSpec is the spec of storedCC as its document reads it back, with provisioning to send.
func storedSpec(p *apiv1.IdentityProviderProvisioning) *apiv1.IdentityProviderSpec {
	return registeringSpec("thunderid", p)
}

// storedCC is a registered client_credentials identity provider as the repository returns it.
func storedCC(typ string) *models.IdentityProvider {
	secretID := uuid.Must(uuid.NewV7())
	return &models.IdentityProvider{
		ID: uuid.Must(uuid.NewV7()), OUID: identityProviderTestOU, Handle: "prod", DisplayName: "Prod",
		Type: typ, CredentialRef: &secretID, UpdatedAt: time.Now(),
		Config: models.IdentityProviderConfig{
			TokenEndpoint:        "https://idp.example.com/oauth2/token",
			RegistrationEndpoint: "https://idp.example.com/oauth2/register",
			AuthMethod:           keymanager.AuthClientCredentials, ClientID: "admin-client",
		},
	}
}

func TestIdentityProviderCreateProvision(t *testing.T) {
	repo, writes := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, true)

	resp, err := svc.Create(auditableCtx(t), identityProviderTestOU, "asgardeo", &apiv1.IdentityProviderSpec{
		DisplayName: "  Asgardeo  ", Type: models.IdentityProviderTypeProvision,
		TokenEndpoint: "https://api.asgardeo.io/t/acme/oauth2/token", Description: strPtr("  Partner apps  "),
		AuthorizationEndpoint: strPtr("https://api.asgardeo.io/t/acme/oauth2/authorize"),
	})
	require.NoError(t, err)
	require.Len(t, *writes, 1)

	// No provisioning: the platform registers nothing, so there is no endpoint or credential to keep.
	stored := (*writes)[0]
	assert.Equal(t, models.IdentityProviderTypeProvision, stored.Type)
	assert.False(t, stored.RegistersClients())
	assert.Equal(t, models.IdentityProviderConfig{
		TokenEndpoint:         "https://api.asgardeo.io/t/acme/oauth2/token",
		AuthorizationEndpoint: "https://api.asgardeo.io/t/acme/oauth2/authorize",
	}, stored.Config)
	assert.Equal(t, "Partner apps", *stored.Description)
	assert.Empty(t, stored.Credential)

	assert.Equal(t, utils.DocumentGroupVersion, resp.ApiVersion)
	assert.Equal(t, utils.KindIdentityProvider, resp.Kind)
	assert.Equal(t, "asgardeo", resp.Metadata.Name)
	assert.Equal(t, "Asgardeo", resp.Spec.DisplayName)
	assert.Equal(t, models.IdentityProviderTypeProvision, resp.Spec.Type)
	assert.Nil(t, resp.Spec.Provisioning)
	assert.Equal(t, "https://api.asgardeo.io/t/acme/oauth2/authorize", resp.Spec.GetAuthorizationEndpoint())
	// A key on it records a client made there: its name here and its client ID.
	var names []string
	for _, p := range resp.Status.KeyProperties {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{"client_name", "consumerKey"}, names)
}

func TestIdentityProviderCreateKeepsSecretOutOfConfigAndResponse(t *testing.T) {
	repo, writes := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, true)

	resp, err := svc.Create(auditableCtx(t), identityProviderTestOU, "thunder-prod", registeringSpec("thunderid", ccProvisioning()))
	require.NoError(t, err)

	stored := (*writes)[0]
	assert.Equal(t, "s3cret", stored.Credential, "the credential goes to the repository, which seals it in the secret store")
	config, err := json.Marshal(stored.Config)
	require.NoError(t, err)
	assert.NotContains(t, string(config), "s3cret", "the secret never goes into the readable JSON")

	assert.Equal(t, "thunder-prod", resp.Metadata.Name)
	assert.Equal(t, "thunderid", resp.Spec.Type)
	assert.True(t, resp.Status.CredentialStored)
	assert.NotEmpty(t, resp.Status.KeyProperties)
	require.NotNil(t, resp.Spec.Provisioning)
	assert.Equal(t, []string{"internal_dcr_create"}, resp.Spec.Provisioning.Auth.Scopes, "blank and repeated scopes are dropped")

	body, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "s3cret", "no secret in the response")
}

func TestIdentityProviderCreateRejectsInvalidInput(t *testing.T) {
	strict, dev := false, true
	valid := func(edit func(*apiv1.IdentityProviderSpec)) *apiv1.IdentityProviderSpec {
		req := provisionSpec("https://idp.example.com/token")
		edit(req)
		return req
	}
	registering := func(edit func(*apiv1.IdentityProviderSpec)) *apiv1.IdentityProviderSpec {
		req := registeringSpec("thunderid", ccProvisioning())
		edit(req)
		return req
	}
	cases := []struct {
		name         string
		allowPrivate bool
		handle       string
		req          *apiv1.IdentityProviderSpec
	}{
		{"missing display name", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.DisplayName = "" })},
		{"missing token endpoint", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.TokenEndpoint = "" })},
		{"http refused by default", strict, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.TokenEndpoint = "http://idp.example.com/token" })},
		{"private literal refused by default", strict, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.TokenEndpoint = "https://10.1.2.3/token" })},
		{"metadata literal refused by default", strict, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.TokenEndpoint = "https://169.254.169.254/token" })},
		{"not a URL", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.TokenEndpoint = "ftp://idp.example.com/token" })},
		{"missing handle", dev, " ", valid(func(*apiv1.IdentityProviderSpec) {})},
		{"bad handle", dev, "has space", valid(func(*apiv1.IdentityProviderSpec) {})},
		{"reserved handle", dev, "discover", valid(func(*apiv1.IdentityProviderSpec) {})},
		{"missing type", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.Type = "" })},
		{"unknown type", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.Type = "self-managed" })},
		{"provision with provisioning", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.Provisioning = ccProvisioning() })},
		{"description too long", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.Description = strPtr(strings.Repeat("d", 1025)) })},
		{"authorization endpoint not a URL", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) { r.AuthorizationEndpoint = strPtr("authorize") })},
		{"http authorization endpoint refused by default", strict, "x", valid(func(r *apiv1.IdentityProviderSpec) {
			r.TokenEndpoint, r.AuthorizationEndpoint = "https://8.8.8.8/token", strPtr("http://idp.example.com/authorize")
		})},
		{"unknown type with provisioning", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) { r.Type = "okta" })},
		{"keycloak is not registered", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) { r.Type = "keycloak" })},
		{"registering type without provisioning", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) { r.Provisioning = nil })},
		{"registering type without a registration endpoint", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) { r.Provisioning.RegistrationEndpoint = " " })},
		{"a grant the type does not offer", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) {
			r.Provisioning.SupportedGrantTypes = []string{"client_credentials", "password"}
		})},
		{"no spec", dev, "x", nil},
		{"token endpoint too long", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) {
			r.TokenEndpoint = "https://idp.example.com/" + strings.Repeat("t", 2048)
		})},
		{"authorization endpoint too long", dev, "x", valid(func(r *apiv1.IdentityProviderSpec) {
			r.AuthorizationEndpoint = strPtr("https://idp.example.com/" + strings.Repeat("a", 2048))
		})},
		{"client credentials without a client id", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) { r.Provisioning.Auth.ClientId = strPtr(" ") })},
		{"client id too long", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) { r.Provisioning.Auth.ClientId = strPtr(strings.Repeat("c", 256)) })},
		{"secret too long", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) {
			r.Provisioning.Auth.ClientSecret = strPtr(strings.Repeat("s", 4097))
		})},
		{"basic without a username", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) {
			r.Provisioning.Auth = apiv1.IdentityProviderProvisioningAuth{Method: keymanager.AuthBasic, Password: strPtr("p")}
		})},
		{"api key without the key", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) {
			r.Provisioning.Auth = apiv1.IdentityProviderProvisioningAuth{Method: keymanager.AuthAPIKey}
		})},
		{"an unknown auth method", dev, "x", registering(func(r *apiv1.IdentityProviderSpec) {
			r.Provisioning.Auth = apiv1.IdentityProviderProvisioningAuth{Method: "mtls"}
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, writes := identityProviderTestRepo(nil)
			svc := newIdentityProviderTestService(repo, tc.allowPrivate)
			_, err := svc.Create(auditableCtx(t), identityProviderTestOU, tc.handle, tc.req)
			require.Error(t, err)
			assert.NotNil(t, httpx.IsValidationError(err), "a 400, not a server error: %v", err)
			assert.Empty(t, *writes, "nothing is stored for a rejected request")
			if tc.handle == "discover" {
				assert.Equal(t, `The name "discover" is reserved. Choose another name for the identity provider.`,
					httpx.IsValidationError(err).Message)
			}
		})
	}
}

func TestIdentityProviderEndpointRefusalsSayWhichRuleFailed(t *testing.T) {
	strict, dev := false, true
	for _, tc := range []struct {
		name, endpoint string
		allowPrivate   bool
		message        string
	}{
		{"not http", "ftp://idp.example.com/token", dev, "The tokenEndpoint field is not a usable URL: url must use http or https."},
		{"credentials in it", "https://u:p@idp.example.com/token", dev, "The tokenEndpoint field is not a usable URL: url must not include user information."},
		{"not a URL", "not a url", dev, "The tokenEndpoint field is not a usable URL: it is not an absolute URL."},
		{"http where https is required", "http://idp.example.com/token", strict, "The tokenEndpoint field must be an https URL."},
		{"a private address", "https://10.1.2.3/token", strict, "The tokenEndpoint field must be on a public address that resolves."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := identityProviderTestRepo(nil)
			_, err := newIdentityProviderTestService(repo, tc.allowPrivate).Create(auditableCtx(t), identityProviderTestOU, "x",
				provisionSpec(tc.endpoint))
			validation := httpx.IsValidationError(err)
			require.NotNil(t, validation, "%v", err)
			assert.Equal(t, tc.message, validation.Message)
			assert.Empty(t, validation.Reason)
		})
	}
}

func TestIdentityProviderCreateRejectsIncompleteCredential(t *testing.T) {
	repo, writes := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, true)

	p := ccProvisioning()
	p.Auth.ClientSecret = nil
	_, err := svc.Create(auditableCtx(t), identityProviderTestOU, "x", registeringSpec("thunderid", p))
	require.Error(t, err)
	assert.Contains(t, httpx.IsValidationError(err).Message, "auth.clientSecret")

	p = ccProvisioning()
	p.Auth = apiv1.IdentityProviderProvisioningAuth{Method: keymanager.AuthAPIKey, ApiKey: strPtr("k"), HeaderName: strPtr("Bad Header")}
	_, err = svc.Create(auditableCtx(t), identityProviderTestOU, "x", registeringSpec("thunderid", p))
	require.Error(t, err)
	assert.NotNil(t, httpx.IsValidationError(err))

	p = ccProvisioning()
	p.Auth = apiv1.IdentityProviderProvisioningAuth{Method: keymanager.AuthAPIKey, ApiKey: strPtr("key\r\nX-Injected: 1")}
	_, err = svc.Create(auditableCtx(t), identityProviderTestOU, "x", registeringSpec("thunderid", p))
	require.NotNil(t, httpx.IsValidationError(err), "a key that cannot be a header value is refused before it is stored")
	assert.Equal(t, "auth.apiKey: the API key cannot contain a line break or another control character.", httpx.IsValidationError(err).Message)

	p = ccProvisioning()
	p.Auth = apiv1.IdentityProviderProvisioningAuth{Method: keymanager.AuthAPIKey, ApiKey: strPtr("k"), Scheme: strPtr("Bearer\r\nX-Injected: 1")}
	_, err = svc.Create(auditableCtx(t), identityProviderTestOU, "x", registeringSpec("thunderid", p))
	require.NotNil(t, httpx.IsValidationError(err), "the scheme is written into the same header, so it is checked too")
	assert.Equal(t, `auth.scheme: scheme must be a single word, such as "Bearer".`, httpx.IsValidationError(err).Message)
	assert.Empty(t, *writes)
}

func TestIdentityProviderUpdateKeepsWhatItLeavesOut(t *testing.T) {
	existing := storedCC("thunderid")
	repo, writes := identityProviderTestRepo(existing)
	svc := newIdentityProviderTestService(repo, true)

	// Provisioning left out keeps the stored block, credential included.
	update := storedSpec(nil)
	resp, err := svc.Update(auditableCtx(t), identityProviderTestOU, "prod", update)
	require.NoError(t, err)
	require.Len(t, *writes, 1)

	stored := (*writes)[0]
	assert.Equal(t, existing.DisplayName, stored.DisplayName)
	assert.Equal(t, existing.Config, stored.Config)
	assert.Empty(t, stored.Credential, "no new secret: the stored one is kept")
	assert.Equal(t, existing.UpdatedAt, stored.UpdatedAt, "the revision read is what the repository checks against")
	assert.True(t, resp.Status.CredentialStored)
}

func TestIdentityProviderUpdateKeepsSecretWhileMethodIsUnchanged(t *testing.T) {
	repo, writes := identityProviderTestRepo(storedCC("thunderid"))
	svc := newIdentityProviderTestService(repo, true)

	p := ccProvisioning()
	p.Auth.ClientSecret = nil
	_, err := svc.Update(auditableCtx(t), identityProviderTestOU, "prod", storedSpec(p))
	require.NoError(t, err)
	assert.Empty(t, (*writes)[0].Credential)

	// Switching method needs the new method's credential: the stored one belongs to the old method.
	p.Auth = apiv1.IdentityProviderProvisioningAuth{Method: keymanager.AuthBasic, Username: strPtr("admin")}
	_, err = svc.Update(auditableCtx(t), identityProviderTestOU, "prod", storedSpec(p))
	require.Error(t, err)
	assert.Contains(t, httpx.IsValidationError(err).Message, "auth.password")
}

func TestIdentityProviderUpdateDoesNotSendAKeptCredentialToAnotherServer(t *testing.T) {
	update := func(stored *models.IdentityProvider, req *apiv1.IdentityProviderSpec) error {
		repo, _ := identityProviderTestRepo(stored)
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod", req)
		return err
	}
	moved := func(p *apiv1.IdentityProviderProvisioning) *apiv1.IdentityProviderSpec {
		req := storedSpec(p)
		req.TokenEndpoint = "https://elsewhere.example.com/oauth2/token"
		return req
	}

	// A client secret is sent to the token endpoint.
	err := update(storedCC("thunderid"), moved(nil))
	require.NotNil(t, httpx.IsValidationError(err), "provisioning left out keeps the secret, which must not follow the endpoint: %v", err)
	assert.Equal(t, "The tokenEndpoint is on another server now, and the stored credential is only sent to the server it "+
		"was entered for. Enter auth.clientSecret again to use it there.", httpx.IsValidationError(err).Message)
	kept := ccProvisioning()
	kept.Auth.ClientSecret = nil
	require.NotNil(t, httpx.IsValidationError(update(storedCC("thunderid"), moved(kept))), "nor when the block is sent without it")
	require.NoError(t, update(storedCC("thunderid"), moved(ccProvisioning())), "entered again, it may go there")
	samePlace := storedSpec(kept)
	samePlace.TokenEndpoint = "https://idp.example.com:443/oauth2/v2/token"
	require.NoError(t, update(storedCC("thunderid"), samePlace), "another path on the same server keeps it")
	// The client secret stays at the token endpoint, but the token minted with it goes to the
	// registration endpoint.
	err = update(storedCC("thunderid"), func() *apiv1.IdentityProviderSpec {
		p := ccProvisioning()
		p.Auth.ClientSecret = nil
		p.RegistrationEndpoint = "https://elsewhere.example.com/register"
		return storedSpec(p)
	}())
	require.NotNil(t, httpx.IsValidationError(err), "a token minted with the kept secret must not follow the registration endpoint: %v", err)
	assert.Equal(t, "The provisioning.registrationEndpoint is on another server now, and the stored credential is only "+
		"sent to the server it was entered for. Enter auth.clientSecret again to use it there.", httpx.IsValidationError(err).Message)
	require.NoError(t, update(storedCC("thunderid"), func() *apiv1.IdentityProviderSpec {
		p := ccProvisioning()
		p.Auth.ClientSecret = nil
		p.RegistrationEndpoint = "https://idp.example.com/oauth2/v2/register"
		return storedSpec(p)
	}()), "another registration path on the same server keeps it")

	// A password or an API key is sent to the registration endpoint.
	for method, p := range map[string]apiv1.IdentityProviderProvisioningAuth{
		keymanager.AuthBasic:  {Method: keymanager.AuthBasic, Username: strPtr("admin")},
		keymanager.AuthAPIKey: {Method: keymanager.AuthAPIKey, HeaderName: strPtr("Authorization")},
	} {
		stored := storedCC("wso2is")
		stored.Config.AuthMethod, stored.Config.ClientID = method, ""
		req := storedSpec(&apiv1.IdentityProviderProvisioning{RegistrationEndpoint: "https://elsewhere.example.com/register", Auth: p})
		req.Type = "wso2is"
		err := update(stored, req)
		require.NotNil(t, httpx.IsValidationError(err), method)
		assert.Contains(t, httpx.IsValidationError(err).Message, "provisioning.registrationEndpoint is on another server", method)

		stored = storedCC("wso2is")
		stored.Config.AuthMethod, stored.Config.ClientID = method, ""
		req = storedSpec(&apiv1.IdentityProviderProvisioning{RegistrationEndpoint: "https://idp.example.com/oauth2/register", Auth: p})
		req.Type = "wso2is"
		req.TokenEndpoint = "https://elsewhere.example.com/oauth2/token"
		require.NoError(t, update(stored, req), "%s: not sent to the token endpoint", method)
	}
}

func TestIdentityProviderUpdateRefusesWhatIsFixedAtCreation(t *testing.T) {
	external := &models.IdentityProvider{
		ID: uuid.Must(uuid.NewV7()), OUID: identityProviderTestOU, Handle: "imported", DisplayName: "Imported",
		Type: models.IdentityProviderTypeProvision, Config: models.IdentityProviderConfig{TokenEndpoint: "https://idp.example.com/token"},
	}
	cases := []struct {
		name     string
		existing *models.IdentityProvider
		req      *apiv1.IdentityProviderSpec
	}{
		{"type change", storedCC("thunderid"), registeringSpec("custom", ccProvisioning())},
		{"registering type made provision", storedCC("thunderid"), provisionSpec("https://idp.example.com/oauth2/token")},
		{"provision made a registering type", external, registeringSpec("thunderid", ccProvisioning())},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, writes := identityProviderTestRepo(tc.existing)
			svc := newIdentityProviderTestService(repo, true)
			_, err := svc.Update(auditableCtx(t), identityProviderTestOU, tc.existing.Handle, tc.req)
			require.Error(t, err)
			assert.ErrorIs(t, err, utils.ErrIdentityProviderImmutable)
			assert.Nil(t, httpx.IsValidationError(err), "a conflict with the current state, not a malformed request")
			assert.Empty(t, *writes)
		})
	}

	// The unchanged type is accepted, so a read-modify-write round trip still works.
	repo, _ := identityProviderTestRepo(storedCC("thunderid"))
	svc := newIdentityProviderTestService(repo, true)
	_, err := svc.Update(auditableCtx(t), identityProviderTestOU, "prod", storedSpec(ccProvisioning()))
	require.NoError(t, err)

	// Provisioning sent for a provision one is malformed rather than a change of type.
	repo, _ = identityProviderTestRepo(external)
	withProvisioning := provisionSpec("https://idp.example.com/token")
	withProvisioning.Provisioning = ccProvisioning()
	_, err = newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "imported", withProvisioning)
	assert.NotNil(t, httpx.IsValidationError(err), "%v", err)
}

func TestIdentityProviderUnknownHandleIsNotFound(t *testing.T) {
	repo, _ := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, true)
	_, err := svc.Get(context.Background(), identityProviderTestOU, "nope")
	assert.ErrorIs(t, err, utils.ErrIdentityProviderNotFound)
	_, err = svc.Update(auditableCtx(t), identityProviderTestOU, "nope", storedSpec(nil))
	assert.ErrorIs(t, err, utils.ErrIdentityProviderNotFound)
	assert.ErrorIs(t, svc.Delete(auditableCtx(t), identityProviderTestOU, "nope"), utils.ErrIdentityProviderNotFound)
}

func TestIdentityProviderDeleteRefusesWithoutAuditRecorder(t *testing.T) {
	repo, _ := identityProviderTestRepo(storedCC("thunderid"))
	svc := newIdentityProviderTestService(repo, true)
	err := svc.Delete(context.Background(), identityProviderTestOU, "prod")
	require.Error(t, err, "a credential change must not happen unrecorded")
	assert.Empty(t, repo.DeleteCalls())
}

func TestIdentityProviderDiscover(t *testing.T) {
	doc := `{"issuer":"https://idp","token_endpoint":"https://idp.example.com/oauth2/token",` +
		`"authorization_endpoint":"https://idp.example.com/oauth2/authorize"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(doc))
		case "/other/.well-known/openid-configuration":
			_, _ = w.Write([]byte(`{"hello":"world"}`))
		case "/partial/.well-known/openid-configuration":
			// Endpoints saving would refuse even with private endpoints allowed: not http(s), or
			// carrying user information.
			_, _ = w.Write([]byte(`{"token_endpoint":"ftp://idp.example.com/token",` +
				`"registration_endpoint":"https://user:pw@idp.example.com/register",` +
				`"authorization_endpoint":"https://idp.example.com/oauth2/authorize"}`))
		case "/unusable/.well-known/openid-configuration":
			_, _ = w.Write([]byte(`{"token_endpoint":"ftp://idp.example.com/token","authorization_endpoint":"file:///etc/passwd"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	repo, _ := identityProviderTestRepo(nil)
	// The test server is plain http on loopback, which only allowPrivate reaches.
	svc := newIdentityProviderTestService(repo, true)
	resp, err := svc.Discover(context.Background(), srv.URL+"/.well-known/openid-configuration")
	require.NoError(t, err)
	assert.Equal(t, "https://idp.example.com/oauth2/token", *resp.TokenEndpoint)
	assert.Equal(t, "https://idp.example.com/oauth2/authorize", *resp.AuthorizationEndpoint)
	assert.Nil(t, resp.RegistrationEndpoint, "an endpoint the document does not declare is left out")

	// Discover returns only the endpoints saving would accept.
	resp, err = svc.Discover(context.Background(), srv.URL+"/partial")
	require.NoError(t, err)
	assert.Nil(t, resp.TokenEndpoint, "an endpoint saving would refuse is left out")
	assert.Nil(t, resp.RegistrationEndpoint)
	assert.Equal(t, "https://idp.example.com/oauth2/authorize", *resp.AuthorizationEndpoint)

	// Each failure says what went wrong, in words that name nothing about the network.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for url, cause := range map[string]string{
		srv.URL + "/other":    "the discovery document names no token, authorization or registration endpoint",
		srv.URL + "/unusable": errDiscoveryNoUsableEndpoints.Error(),
		srv.URL + "/missing":  "discovery endpoint returned status 404",
		closed.URL:            "could not reach the discovery endpoint",
		"":                    "url is required",
		"ftp://idp.example":   "url must be an absolute http(s) URL",
	} {
		_, err = svc.Discover(context.Background(), url)
		validation := httpx.IsValidationError(err)
		require.NotNil(t, validation, "%q: a 400, not a server error: %v", url, err)
		assert.Equal(t, "The discovery document could not be read from that URL: "+cause+
			". Check the address, or enter the endpoints by hand.", validation.Message, url)
		assert.Empty(t, validation.Reason, "the message says it all")
	}

	strict := newIdentityProviderTestService(repo, false)
	_, err = strict.Discover(context.Background(), srv.URL+"/.well-known/openid-configuration")
	require.Error(t, err, "the SSRF check refuses a loopback URL")
	_, err = strict.Discover(context.Background(), "http://93.184.216.34")
	validation := httpx.IsValidationError(err)
	require.NotNil(t, validation, "a public http URL is refused too")
	assert.Contains(t, validation.Message, "the URL must be https")
}

func TestIdentityProviderDiscoverKeepsOnlyEndpointsSavingAccepts(t *testing.T) {
	repo, _ := identityProviderTestRepo(nil)
	// An identity provider behind an https proxy that still lists its internal http addresses.
	internal := &oidc.Document{
		TokenEndpoint:         "http://localhost:8095/oauth2/token",
		AuthorizationEndpoint: "http://localhost:8095/oauth2/authorize",
		RegistrationEndpoint:  "http://localhost:8095/oauth2/dcr/register",
	}
	strict := newIdentityProviderTestService(repo, false).(*identityProviderService)
	assert.Equal(t, oidc.Document{}, strict.usableEndpoints(context.Background(), internal),
		"none of them could be saved, so none is filled in")

	mixed := &oidc.Document{
		TokenEndpoint:         "http://idp.example.com/oauth2/token",
		AuthorizationEndpoint: "https://idp.example.com/oauth2/authorize",
	}
	got := strict.usableEndpoints(context.Background(), mixed)
	assert.Empty(t, got.TokenEndpoint, "an http endpoint the platform calls is dropped")
	assert.Equal(t, mixed.AuthorizationEndpoint, got.AuthorizationEndpoint, "an https browser endpoint is kept without resolving it")

	lenient := newIdentityProviderTestService(repo, true).(*identityProviderService)
	assert.Equal(t, *internal, lenient.usableEndpoints(context.Background(), internal),
		"with private endpoints allowed, every endpoint saving would accept is kept")

	assert.Equal(t, "The discovery document could not be read from that URL: "+errDiscoveryNoUsableEndpoints.Error()+
		". Check the address, or enter the endpoints by hand.", discoveryFailure(errDiscoveryNoUsableEndpoints))
}

func TestIdentityProviderConfigurations(t *testing.T) {
	repo, _ := identityProviderTestRepo(nil)
	byName := map[string]apiv1.IdentityProviderConfiguration{}
	for _, p := range newIdentityProviderTestService(repo, true).Configurations() {
		byName[p.Type] = p
	}
	assert.Len(t, byName, 4)
	for _, name := range []string{"thunderid", "wso2is", "asgardeo", "custom"} {
		assert.Contains(t, byName, name)
	}
	assert.NotContains(t, byName, "provision", "provision is not a type the platform registers clients on")
	assert.NotContains(t, byName, "keycloak", "keycloak is ported but not registered, as upstream")
	assert.Equal(t, "ThunderID", byName["thunderid"].DisplayName)
	var grants []string
	for _, g := range byName["thunderid"].GrantTypes {
		grants = append(grants, g.Value)
	}
	assert.Equal(t, []string{"authorization_code", "refresh_token", "client_credentials"}, grants)
	assert.Len(t, byName["asgardeo"].GrantTypes, 5)
}

// keyProperty finds a property by name in an identity provider's status.
func keyProperty(t *testing.T, doc *apiv1.IdentityProviderDocument, name string) apiv1.IdentityProviderKeyProperty {
	t.Helper()
	for _, p := range doc.Status.KeyProperties {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("%s declares no %s property", doc.Metadata.Name, name)
	return apiv1.IdentityProviderKeyProperty{}
}

func TestIdentityProviderKeyProperties(t *testing.T) {
	// The OAuth2 key form is built from these: declared defaults reach it, and the grants it offers
	// are the ones the identity provider allows.
	for _, typ := range []string{"wso2is", "asgardeo"} {
		repo, _ := identityProviderTestRepo(nil)
		doc, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "x",
			registeringSpec(typ, ccProvisioning()))
		require.NoError(t, err)
		assert.Equal(t, "JWT", keyProperty(t, doc, "token_type_extension").Default, typ)
		assert.Equal(t, []string{"client_credentials"}, keyProperty(t, doc, keymanager.PropertyGrantTypes).Default, typ)
		assert.Len(t, keyProperty(t, doc, keymanager.PropertyGrantTypes).Options, 5, typ)
		assert.Nil(t, keyProperty(t, doc, "client_name").Default, "no default is declared for the application name")
		assert.Equal(t, keymanager.PropertyGrantTypes, keyProperty(t, doc, "redirect_uris").RequiredWhen.Property)
	}

	p := ccProvisioning()
	p.SupportedGrantTypes = []string{" refresh_token ", "client_credentials", "refresh_token"}
	repo, writes := identityProviderTestRepo(nil)
	doc, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "x", registeringSpec("asgardeo", p))
	require.NoError(t, err)
	assert.Equal(t, []string{"refresh_token", "client_credentials"}, (*writes)[0].Config.SupportedGrantTypes, "trimmed and deduplicated")
	assert.Equal(t, []string{"refresh_token", "client_credentials"}, doc.Spec.Provisioning.SupportedGrantTypes)
	grants := keyProperty(t, doc, keymanager.PropertyGrantTypes)
	require.Len(t, grants.Options, 2)
	assert.Equal(t, "refresh_token", grants.Options[0].Value)
	assert.Equal(t, "client_credentials", grants.Options[1].Value)
	assert.Equal(t, []string{"client_credentials"}, grants.Default, "the default survives when it is allowed")
}

func TestIdentityProviderDriverIsReusedUntilItChanges(t *testing.T) {
	existing := storedCC("thunderid")
	repo, _ := identityProviderTestRepo(existing)
	svc := newIdentityProviderTestService(repo, true)

	_, first, err := svc.Driver(context.Background(), identityProviderTestOU, "prod")
	require.NoError(t, err)
	_, again, err := svc.Driver(context.Background(), identityProviderTestOU, "prod")
	require.NoError(t, err)
	assert.Same(t, first, again, "the same driver, so its provisioning token is reused")

	_, err = svc.Update(auditableCtx(t), identityProviderTestOU, "prod", storedSpec(nil))
	require.NoError(t, err)
	_, rebuilt, err := svc.Driver(context.Background(), identityProviderTestOU, "prod")
	require.NoError(t, err)
	assert.NotSame(t, first, rebuilt, "an update drops the cached driver")

	existing.UpdatedAt = existing.UpdatedAt.Add(time.Second)
	_, edited, err := svc.Driver(context.Background(), identityProviderTestOU, "prod")
	require.NoError(t, err)
	assert.NotSame(t, rebuilt, edited, "a newer revision is never served an older driver")

	// Deleted and recreated with the same handle, at the very same revision time.
	existing.ID = uuid.Must(uuid.NewV7())
	_, recreated, err := svc.Driver(context.Background(), identityProviderTestOU, "prod")
	require.NoError(t, err)
	assert.NotSame(t, edited, recreated, "another row is never served the old row's driver")
}

func TestIdentityProviderServicePassesOnWhatItCannotDo(t *testing.T) {
	dbDown := errors.New("database is down")

	t.Run("a list the repository cannot read", func(t *testing.T) {
		repo, _ := identityProviderTestRepo(nil)
		repo.ListFunc = func(context.Context, string, repositories.Page) ([]models.IdentityProvider, int64, error) {
			return nil, 0, dbDown
		}
		_, err := newIdentityProviderTestService(repo, true).List(context.Background(), identityProviderTestOU, repositories.Page{})
		require.ErrorIs(t, err, dbDown)
		assert.NotErrorIs(t, err, utils.ErrIdentityProviderNotFound)
	})

	t.Run("an update without a spec", func(t *testing.T) {
		repo, writes := identityProviderTestRepo(storedCC("thunderid"))
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod", nil)
		assert.NotNil(t, httpx.IsValidationError(err))
		assert.Empty(t, *writes)
	})

	t.Run("an update with an invalid common field", func(t *testing.T) {
		repo, writes := identityProviderTestRepo(storedCC("thunderid"))
		req := storedSpec(nil)
		req.DisplayName = " "
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod", req)
		assert.NotNil(t, httpx.IsValidationError(err))
		assert.Empty(t, *writes)
	})

	t.Run("an update the repository cannot store", func(t *testing.T) {
		repo, _ := identityProviderTestRepo(storedCC("thunderid"))
		repo.UpdateFunc = func(context.Context, *models.IdentityProvider) error { return dbDown }
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod", storedSpec(nil))
		require.ErrorIs(t, err, dbDown)
	})

	t.Run("nothing changes without an audit recorder", func(t *testing.T) {
		repo, writes := identityProviderTestRepo(storedCC("thunderid"))
		svc := newIdentityProviderTestService(repo, true)
		_, err := svc.Create(context.Background(), identityProviderTestOU, "new", registeringSpec("thunderid", ccProvisioning()))
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		_, err = svc.Update(context.Background(), identityProviderTestOU, "prod", storedSpec(nil))
		require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
		assert.Empty(t, *writes)
	})
}

func TestIdentityProviderDriverRefusesWhatItCannotBuild(t *testing.T) {
	t.Run("a provisioning credential with an unknown method", func(t *testing.T) {
		stored := storedCC("thunderid")
		stored.Config.AuthMethod = "mtls"
		repo, _ := identityProviderTestRepo(stored)
		_, _, err := newIdentityProviderTestService(repo, true).Driver(context.Background(), identityProviderTestOU, "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unusable provisioning credential")
	})

	t.Run("a type this build does not provide", func(t *testing.T) {
		repo, _ := identityProviderTestRepo(storedCC("keycloak"))
		_, _, err := newIdentityProviderTestService(repo, true).Driver(context.Background(), identityProviderTestOU, "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `of type "keycloak", which this build does not provide`)
	})
}

func TestDiscoveryFailureNeverEchoesAURL(t *testing.T) {
	assert.Equal(t, identityProviderDiscoveryFailed,
		discoveryFailure(fmt.Errorf("%w: redirected to https://10.0.0.7/login", ssrf.ErrInvalidURL)))
	assert.Equal(t, identityProviderDiscoveryFailed, discoveryFailure(errors.New("dial tcp: i/o timeout")))
	assert.Contains(t, discoveryFailure(fmt.Errorf("%w: discovery endpoint returned status 404", ssrf.ErrInvalidURL)),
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
		km, ok := keymanager.New("thunderid", keymanager.Config{
			TokenEndpoint: "https://idp.example.com/oauth2/token", RegistrationEndpoint: "https://idp.example.com/oauth2/register",
		}, keymanager.Anonymous(http.DefaultClient))
		require.True(t, ok)
		return km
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

func TestIdentityProviderNameAndDescriptionAreCountedInCharacters(t *testing.T) {
	create := func(name, description string) error {
		repo, _ := identityProviderTestRepo(nil)
		req := registeringSpec("thunderid", ccProvisioning())
		req.DisplayName, req.Description = name, &description
		_, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "x", req)
		return err
	}
	require.NoError(t, create(strings.Repeat("é", 255), strings.Repeat("名", 1024)), "multi-byte characters count once each")
	require.NotNil(t, httpx.IsValidationError(create(strings.Repeat("é", 256), "")))
	require.NotNil(t, httpx.IsValidationError(create("Prod", strings.Repeat("名", 1025))))

	basic := func(username string) error {
		repo, _ := identityProviderTestRepo(nil)
		p := &apiv1.IdentityProviderProvisioning{
			RegistrationEndpoint: "https://idp.example.com/oauth2/register",
			Auth:                 apiv1.IdentityProviderProvisioningAuth{Method: keymanager.AuthBasic, Username: &username, Password: strPtr("secret")},
		}
		_, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "x", registeringSpec("wso2is", p))
		return err
	}
	require.NoError(t, basic(strings.Repeat("é", 255)), "a username is counted in characters too")
	err := basic("team:operator")
	require.NotNil(t, httpx.IsValidationError(err), "HTTP Basic would read the rest as the password")
	assert.Contains(t, httpx.IsValidationError(err).Message, "auth.username cannot contain a colon")
	err = basic(strings.Repeat("é", 256))
	require.NotNil(t, httpx.IsValidationError(err))
	assert.Equal(t, "The auth.username field must be at most 255 characters.", httpx.IsValidationError(err).Message)
}

func TestIdentityProviderEndpointLengthIsCountedInCharacters(t *testing.T) {
	create := func(endpoint string) error {
		repo, _ := identityProviderTestRepo(nil)
		_, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "x", provisionSpec(endpoint))
		return err
	}
	base := "https://idp.example.com/"
	require.NoError(t, create(base+strings.Repeat("é", identityProviderMaxURL-len(base))), "2048 characters, more bytes")
	require.NotNil(t, httpx.IsValidationError(create(base+strings.Repeat("é", identityProviderMaxURL-len(base)+1))))
}

func TestIdentityProviderBoundsItsLists(t *testing.T) {
	create := func(p *apiv1.IdentityProviderProvisioning) error {
		repo, _ := identityProviderTestRepo(nil)
		_, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "x", registeringSpec("thunderid", p))
		return err
	}
	// Repeated valid values: deduplicated they would pass, so only the cap, applied first, refuses them.
	repeated := func(v string, n int) []string { return slices.Repeat([]string{v}, n) }

	p := ccProvisioning()
	p.Auth.Scopes = repeated("internal_dcr_create", identityProviderMaxListItems+1)
	err := create(p)
	require.NotNil(t, httpx.IsValidationError(err))
	assert.Equal(t, "The auth.scopes field can list at most 50 scopes.", httpx.IsValidationError(err).Message)
	p.Auth.Scopes = repeated("internal_dcr_create", identityProviderMaxListItems)
	require.NoError(t, create(p), "the limit itself is allowed")

	p = ccProvisioning()
	p.SupportedGrantTypes = repeated("client_credentials", identityProviderMaxListItems+1)
	err = create(p)
	require.NotNil(t, httpx.IsValidationError(err))
	assert.Equal(t, "The provisioning.supportedGrantTypes field can list at most 50 grant types.", httpx.IsValidationError(err).Message)
	p.SupportedGrantTypes = repeated("client_credentials", identityProviderMaxListItems)
	require.NoError(t, create(p))
}

func TestIdentityProviderLogsCarryTheRequestCorrelationID(t *testing.T) {
	var out strings.Builder
	l := slog.New(slog.NewTextHandler(&out, nil))
	ctx := context.WithValue(context.Background(), logger.CorrelationIdCtxKey(), "req-123")
	withCorrelation(ctx, l).Info("Identity provider deleted")
	assert.Contains(t, out.String(), "correlationId=req-123")
	out.Reset()
	withCorrelation(context.Background(), l).Info("no request")
	assert.Contains(t, out.String(), "correlationId=-", "a call outside a request is marked as such")
}

func TestIdentityProviderPrivateAddressesAndHTTPAreAllowedSeparately(t *testing.T) {
	create := func(allowPrivate, allowHTTP bool, endpoint string) error {
		repo, _ := identityProviderTestRepo(nil)
		svc := NewIdentityProviderService(repo, config.Config{
			IdentityProviderAllowPrivateEndpoints: allowPrivate, IdentityProviderAllowHTTPEndpoints: allowHTTP,
		}, discardLogger())
		_, err := svc.Create(auditableCtx(t), identityProviderTestOU, "x", provisionSpec(endpoint))
		return err
	}
	message := func(err error) string {
		require.NotNil(t, httpx.IsValidationError(err), "%v", err)
		return httpx.IsValidationError(err).Message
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

// An identity provider keeps how gateways trust its tokens, whoever manages its clients, and serves it back.
func TestIdentityProviderKeepsTrustFields(t *testing.T) {
	repo, writes := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, true)

	spec := provisionSpec("https://idp.example.com/oauth2/token")
	spec.Issuer = strPtr("  https://idp.example.com/oauth2/token  ")
	spec.JwksUri = strPtr("https://idp.example.com/oauth2/jwks")
	spec.JwksSkipTlsVerify = apiv1.PtrBool(true)
	resp, err := svc.Create(auditableCtx(t), identityProviderTestOU, "partner", spec)
	require.NoError(t, err)
	stored := (*writes)[0].Config
	assert.Equal(t, "https://idp.example.com/oauth2/token", stored.Issuer, "trimmed")
	assert.Equal(t, "https://idp.example.com/oauth2/jwks", stored.JWKSURI)
	assert.True(t, stored.JWKSSkipTLSVerify)
	assert.Equal(t, "https://idp.example.com/oauth2/token", *resp.Spec.Issuer)
	assert.Equal(t, "https://idp.example.com/oauth2/jwks", *resp.Spec.JwksUri)
	assert.True(t, *resp.Spec.JwksSkipTlsVerify)

	// Skipping TLS verification is about the JWKS fetch, so it goes with the JWKS URI.
	spec = provisionSpec("https://idp.example.com/oauth2/token")
	spec.JwksSkipTlsVerify = apiv1.PtrBool(true)
	resp, err = svc.Create(auditableCtx(t), identityProviderTestOU, "bare", spec)
	require.NoError(t, err)
	assert.False(t, (*writes)[1].Config.JWKSSkipTLSVerify)
	assert.Nil(t, resp.Spec.Issuer)
	assert.Nil(t, resp.Spec.JwksUri)
	assert.Nil(t, resp.Spec.JwksSkipTlsVerify)

	// Changing the provisioning keeps them.
	existing := storedCC("thunderid")
	existing.Config.Issuer, existing.Config.JWKSURI = "https://idp.example.com", "https://idp.example.com/jwks"
	repo, writes = identityProviderTestRepo(existing)
	svc = newIdentityProviderTestService(repo, true)
	update := storedSpec(ccProvisioning())
	update.Issuer, update.JwksUri = strPtr(existing.Config.Issuer), strPtr(existing.Config.JWKSURI)
	_, err = svc.Update(auditableCtx(t), identityProviderTestOU, "prod", update)
	require.NoError(t, err)
	assert.Equal(t, existing.Config.Issuer, (*writes)[0].Config.Issuer)
	assert.Equal(t, existing.Config.JWKSURI, (*writes)[0].Config.JWKSURI)
}

// The JWKS URI is fetched by gateways, not the platform, so it is checked as a URL but not resolved; the
// issuer is the iss claim, any string within the limit.
func TestIdentityProviderRefusesInvalidTrustFields(t *testing.T) {
	repo, _ := identityProviderTestRepo(storedCC("thunderid"))
	strict := newIdentityProviderTestService(repo, false)
	for _, tc := range []struct {
		name, issuer, jwks, message string
	}{
		{"http JWKS URI", "", "http://idp.example.com/jwks", "The jwksUri field must be an https URL."},
		{"not a URL", "", "idp.example.com/jwks", "The jwksUri field must be an absolute http(s) URL."},
		{"other scheme", "", "ftp://idp.example.com/jwks", "The jwksUri field must be an absolute http(s) URL."},
		{"long issuer", strings.Repeat("é", 2049), "", "The issuer field must be at most 2048 characters."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := storedSpec(nil)
			update.Issuer, update.JwksUri = utils.StrAsStrPointerIfNotEmpty(tc.issuer), utils.StrAsStrPointerIfNotEmpty(tc.jwks)
			_, err := strict.Update(auditableCtx(t), identityProviderTestOU, "prod", update)
			validation := httpx.IsValidationError(err)
			require.NotNil(t, validation, err)
			assert.Equal(t, tc.message, validation.Message)
		})
	}

	update := storedSpec(nil)
	update.Issuer, update.JwksUri = strPtr("agent-manager"), strPtr("https://idp.example.com/jwks")
	_, err := strict.Update(auditableCtx(t), identityProviderTestOU, "prod", update)
	require.NoError(t, err, "an issuer need not be a URL, and an https JWKS URI is not resolved")
}

// Discovery fills in the issuer and the JWKS URI too, leaving out a JWKS URI saving would refuse.
func TestIdentityProviderDiscoverFillsTrustFields(t *testing.T) {
	repo, _ := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, false).(*identityProviderService)
	got := svc.usableEndpoints(context.Background(), &oidc.Document{
		Issuer: "https://idp.example.com", JWKSURI: "https://idp.example.com/jwks",
	})
	assert.Equal(t, oidc.Document{Issuer: "https://idp.example.com", JWKSURI: "https://idp.example.com/jwks"}, got)

	got = svc.usableEndpoints(context.Background(), &oidc.Document{
		Issuer: strings.Repeat("a", 2049), JWKSURI: "http://idp.example.com/jwks",
	})
	assert.Equal(t, oidc.Document{}, got, "an over-long issuer and an http JWKS URI are left out")
}

// The audit record names the trust inputs: which tokens a gateway trusting the identity provider accepts.
func TestIdentityProviderAuditRecordsTrustFields(t *testing.T) {
	idp := storedCC("thunderid")
	idp.Config.Issuer, idp.Config.JWKSURI, idp.Config.JWKSSkipTLSVerify = "https://idp", "https://idp/jwks", true
	e := audit.BuildEvent(context.Background(), audit.ActionIdentityProviderUpdate, identityProviderAuditOptions(idp, false)...)
	assert.Equal(t, "https://idp", e.Details["issuer"])
	assert.Equal(t, "https://idp/jwks", e.Details["jwksUri"])
	assert.Equal(t, true, e.Details["jwksSkipTlsVerify"])

	idp.Config.Issuer, idp.Config.JWKSURI = "", ""
	e = audit.BuildEvent(context.Background(), audit.ActionIdentityProviderUpdate, identityProviderAuditOptions(idp, false)...)
	assert.NotContains(t, e.Details, "issuer")
	assert.NotContains(t, e.Details, "jwksSkipTlsVerify")
}

// agentIDSpec is a provision spec with an issuer, enabled for agent identity with the given claim names.
func agentIDSpec(issuer string, claims ...string) *apiv1.IdentityProviderSpec {
	spec := provisionSpec("https://idp.example.com/oauth2/token")
	spec.Issuer = strPtr(issuer)
	spec.AgentId = &apiv1.IdentityProviderAgentID{Enabled: true, Claims: claims}
	return spec
}

func TestIdentityProviderStoresAgentIDClaimsSorted(t *testing.T) {
	repo, writes := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, true)

	resp, err := svc.Create(auditableCtx(t), identityProviderTestOU, "entra", agentIDSpec("https://login.example.com/t/v2.0", "tid", "oid"))
	require.NoError(t, err)
	require.NotNil(t, (*writes)[0].Config.AgentID)
	assert.Equal(t, models.IdentityProviderAgentID{Enabled: true, Claims: []string{"oid", "tid"}}, *(*writes)[0].Config.AgentID)
	require.NotNil(t, resp.Spec.AgentId)
	assert.True(t, resp.Spec.AgentId.Enabled)
	assert.Equal(t, []string{"oid", "tid"}, resp.Spec.AgentId.Claims)

	// Not enabled, or left out, stores nothing and reads back as absent.
	for _, block := range []*apiv1.IdentityProviderAgentID{nil, {Enabled: false}} {
		spec := agentIDSpec("https://login.example.com/t/v2.0", "oid")
		spec.AgentId = block
		resp, err = svc.Create(auditableCtx(t), identityProviderTestOU, "plain", spec)
		require.NoError(t, err)
		assert.Nil(t, (*writes)[len(*writes)-1].Config.AgentID)
		assert.Nil(t, resp.Spec.AgentId)
	}
}

func TestIdentityProviderRefusesInvalidAgentID(t *testing.T) {
	const issuer = "https://login.example.com/t/v2.0"
	repo, writes := identityProviderTestRepo(nil)
	svc := NewIdentityProviderService(repo, config.Config{
		IdentityProviderAllowPrivateEndpoints: true, IdentityProviderAllowHTTPEndpoints: true,
		Thunder: config.ThunderConfig{BaseURL: "https://thunder.example.com/"},
	}, discardLogger())

	noIssuer := agentIDSpec(issuer, "oid")
	noIssuer.Issuer = nil
	disabledWithClaims := agentIDSpec(issuer, "oid")
	disabledWithClaims.AgentId.Enabled = false
	tooMany := make([]string, maxIdentityClaims+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("c%d", i)
	}
	cases := map[string]*apiv1.IdentityProviderSpec{
		"an http issuer":             agentIDSpec("http://login.example.com/t/v2.0", "oid"),
		"an issuer with a query":     agentIDSpec(issuer+"?tenant=a", "oid"),
		"an issuer with a fragment":  agentIDSpec(issuer+"#x", "oid"),
		"an issuer with user info":   agentIDSpec("https://user@login.example.com", "oid"),
		"an issuer with a space":     agentIDSpec("https://login.example.com/a b", "oid"),
		"an issuer over 512 bytes":   agentIDSpec("https://login.example.com/"+strings.Repeat("a", 500), "oid"),
		"no issuer":                  noIssuer,
		"no claims":                  agentIDSpec(issuer),
		"too many claims":            agentIDSpec(issuer, tooMany...),
		"an access claim":            agentIDSpec(issuer, "oid", "Scope"),
		"a time claim":               agentIDSpec(issuer, "exp"),
		"a duplicate":                agentIDSpec(issuer, "oid", "oid"),
		"a malformed name":           agentIDSpec(issuer, "oid tid"),
		"an empty name":              agentIDSpec(issuer, ""),
		"claims when not enabled":    disabledWithClaims,
		"the platform's own issuer":  agentIDSpec("https://thunder.example.com", "sub"),
		"its issuer with a trailing": agentIDSpec("https://thunder.example.com/", "sub"),
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Create(auditableCtx(t), identityProviderTestOU, "entra", spec)
			require.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.Empty(t, *writes)
		})
	}
}

func TestIdentityProviderAgentIDStaysWhileAgentsUseIt(t *testing.T) {
	const issuer = "https://login.example.com/t/v2.0"
	stored := func() *models.IdentityProvider {
		idp := storedCC("thunderid")
		idp.Config.Issuer = issuer
		idp.Config.AgentID = &models.IdentityProviderAgentID{Enabled: true, Claims: []string{"oid", "tid"}}
		return idp
	}
	update := func(mutate func(*apiv1.IdentityProviderSpec)) *apiv1.IdentityProviderSpec {
		spec := storedSpec(ccProvisioning())
		spec.Issuer = strPtr(issuer)
		spec.AgentId = &apiv1.IdentityProviderAgentID{Enabled: true, Claims: []string{"tid", "oid"}}
		mutate(spec)
		return spec
	}
	changes := map[string]func(*apiv1.IdentityProviderSpec){
		"another issuer": func(s *apiv1.IdentityProviderSpec) { s.Issuer = strPtr("https://other.example.com") },
		"other claims":   func(s *apiv1.IdentityProviderSpec) { s.AgentId.Claims = []string{"oid"} },
		"turned off":     func(s *apiv1.IdentityProviderSpec) { s.AgentId = &apiv1.IdentityProviderAgentID{Enabled: false} },
		"block left out": func(s *apiv1.IdentityProviderSpec) { s.AgentId = nil },
		"issuer removed": func(s *apiv1.IdentityProviderSpec) { s.Issuer, s.AgentId = nil, nil },
	}
	for name, mutate := range changes {
		t.Run(name+" is refused while agents use the issuer", func(t *testing.T) {
			repo, writes := identityProviderTestRepo(stored())
			repo.IssuerInUseFunc = func(context.Context, string, string) (bool, error) { return true, nil }
			_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod", update(mutate))
			require.ErrorIs(t, err, utils.ErrIdentityProviderImmutable)
			assert.Empty(t, *writes)
			require.Len(t, repo.IssuerInUseCalls(), 1)
			assert.Equal(t, issuer, repo.IssuerInUseCalls()[0].Issuer)
		})
		t.Run(name+" is allowed when no agent uses the issuer", func(t *testing.T) {
			repo, writes := identityProviderTestRepo(stored())
			repo.IssuerInUseFunc = func(context.Context, string, string) (bool, error) { return false, nil }
			_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod", update(mutate))
			require.NoError(t, err)
			assert.Len(t, *writes, 1)
		})
	}

	t.Run("an unchanged block never checks the agents", func(t *testing.T) {
		repo, _ := identityProviderTestRepo(stored())
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod", update(func(*apiv1.IdentityProviderSpec) {}))
		require.NoError(t, err)
		assert.Empty(t, repo.IssuerInUseCalls())
	})

	t.Run("a provider not enabled never checks the agents", func(t *testing.T) {
		idp := stored()
		idp.Config.AgentID = nil
		repo, _ := identityProviderTestRepo(idp)
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod",
			update(func(s *apiv1.IdentityProviderSpec) { s.AgentId = nil }))
		require.NoError(t, err)
		assert.Empty(t, repo.IssuerInUseCalls())
	})

	t.Run("delete is refused while agents use the issuer", func(t *testing.T) {
		repo, _ := identityProviderTestRepo(stored())
		repo.IssuerInUseFunc = func(context.Context, string, string) (bool, error) { return true, nil }
		err := newIdentityProviderTestService(repo, true).Delete(auditableCtx(t), identityProviderTestOU, "prod")
		require.ErrorIs(t, err, utils.ErrIdentityProviderImmutable)
		assert.Empty(t, repo.DeleteCalls())

		repo.IssuerInUseFunc = func(context.Context, string, string) (bool, error) { return false, nil }
		require.NoError(t, newIdentityProviderTestService(repo, true).Delete(auditableCtx(t), identityProviderTestOU, "prod"))
		assert.Len(t, repo.DeleteCalls(), 1)
	})

	t.Run("a failed check refuses rather than allows", func(t *testing.T) {
		boom := errors.New("db down")
		repo, writes := identityProviderTestRepo(stored())
		repo.IssuerInUseFunc = func(context.Context, string, string) (bool, error) { return false, boom }
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "prod",
			update(func(s *apiv1.IdentityProviderSpec) { s.AgentId = nil }))
		require.ErrorIs(t, err, boom)
		assert.Empty(t, *writes)
	})
}

func TestIdentityProviderAuditRecordsAgentID(t *testing.T) {
	idp := storedCC("thunderid")
	e := audit.BuildEvent(context.Background(), audit.ActionIdentityProviderUpdate, identityProviderAuditOptions(idp, false)...)
	assert.NotContains(t, e.Details, "agentId")

	idp.Config.AgentID = &models.IdentityProviderAgentID{Enabled: true, Claims: []string{"oid", "tid"}}
	e = audit.BuildEvent(context.Background(), audit.ActionIdentityProviderUpdate, identityProviderAuditOptions(idp, false)...)
	assert.Equal(t, true, e.Details["agentId"])
	assert.Equal(t, []string{"oid", "tid"}, e.Details["agentIdClaims"])
}

// Agents are identified through one identity provider of the organization.
func TestIdentityProviderAgentIDIsOnOnlyOneProvider(t *testing.T) {
	const issuer = "https://login.example.com/t/v2.0"
	entra := storedCC("thunderid")
	entra.DisplayName, entra.Handle = "Entra", "entra"
	entra.Config.Issuer = issuer
	entra.Config.AgentID = &models.IdentityProviderAgentID{Enabled: true, Claims: []string{"oid", "tid"}}
	plain := storedCC("thunderid")
	plain.DisplayName, plain.Handle = "Plain", "plain"
	plain.Config.Issuer = "https://plain.example.com"

	serving := func(idps ...models.IdentityProvider) *repomocks.IdentityProviderRepositoryMock {
		repo, _ := identityProviderTestRepo(&idps[0])
		repo.ListFunc = func(context.Context, string, repositories.Page) ([]models.IdentityProvider, int64, error) {
			return idps, int64(len(idps)), nil
		}
		return repo
	}

	t.Run("a second provider is refused, naming the first", func(t *testing.T) {
		repo := serving(*entra, *plain)
		repo.GetByHandleFunc = func(_ context.Context, _, handle string) (*models.IdentityProvider, error) {
			c := *plain
			return &c, nil
		}
		spec := storedSpec(ccProvisioning())
		spec.Issuer = strPtr("https://plain.example.com")
		spec.AgentId = &apiv1.IdentityProviderAgentID{Enabled: true, Claims: []string{"sub"}}
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "plain", spec)
		require.ErrorIs(t, err, utils.ErrIdentityProviderImmutable)
		assert.Contains(t, err.Error(), "Entra is already configured to use for AgentID")
		assert.Empty(t, repo.UpdateCalls())

		// Creating one is refused the same way.
		repo = serving(*entra)
		created := agentIDSpec("https://other.example.com", "sub")
		_, err = newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "second", created)
		require.ErrorIs(t, err, utils.ErrIdentityProviderImmutable)
		assert.Contains(t, err.Error(), "Entra is already configured to use for AgentID")
		assert.Empty(t, repo.CreateCalls())
	})

	t.Run("the provider that has it can be saved again", func(t *testing.T) {
		repo := serving(*entra, *plain)
		repo.IssuerInUseFunc = func(context.Context, string, string) (bool, error) { return false, nil }
		spec := storedSpec(ccProvisioning())
		spec.Issuer = strPtr(issuer)
		spec.AgentId = &apiv1.IdentityProviderAgentID{Enabled: true, Claims: []string{"oid", "sub"}}
		_, err := newIdentityProviderTestService(repo, true).Update(auditableCtx(t), identityProviderTestOU, "entra", spec)
		require.NoError(t, err)
		assert.Len(t, repo.UpdateCalls(), 1)
	})

	t.Run("providers not used for agent identity never count", func(t *testing.T) {
		repo := serving(*plain)
		_, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "first",
			agentIDSpec("https://other.example.com", "sub"))
		require.NoError(t, err)
		// Saving one without agent identity is never refused because another has it.
		repo = serving(*entra)
		_, err = newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "plain2",
			provisionSpec("https://idp.example.com/oauth2/token"))
		require.NoError(t, err)
	})

	t.Run("a failed read refuses rather than allows", func(t *testing.T) {
		boom := errors.New("db down")
		repo := serving(*plain)
		repo.ListFunc = func(context.Context, string, repositories.Page) ([]models.IdentityProvider, int64, error) {
			return nil, 0, boom
		}
		_, err := newIdentityProviderTestService(repo, true).Create(auditableCtx(t), identityProviderTestOU, "first",
			agentIDSpec("https://other.example.com", "sub"))
		require.ErrorIs(t, err, boom)
		assert.Empty(t, repo.CreateCalls())
	})
}

// The limit on an issuer counts bytes, as agent identities do; characters within 2048 are not enough.
func TestIdentityProviderAgentIDIssuerLimitIsInBytes(t *testing.T) {
	repo, writes := identityProviderTestRepo(nil)
	svc := newIdentityProviderTestService(repo, true)
	long := "https://login.example.com/" + strings.Repeat("é", 300)
	_, err := svc.Create(auditableCtx(t), identityProviderTestOU, "long", agentIDSpec(long, "oid"))
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Empty(t, *writes)

	// Not used for agent identity, the same issuer keeps the looser rule.
	spec := agentIDSpec(long, "oid")
	spec.AgentId = nil
	_, err = svc.Create(auditableCtx(t), identityProviderTestOU, "long", spec)
	require.NoError(t, err)
}
