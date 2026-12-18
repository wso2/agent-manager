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

package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unset(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		require.NoError(t, os.Unsetenv(k))
	}
}

func TestDataDirDefaults(t *testing.T) {
	reloadAfter(t)
	unset(t, "AMP_DATA_DIR", "AMP_SECRETS_DIR", "DB_PATH", "INTERNAL_SERVER_CERT_DIR")
	require.NoError(t, loadWith(t, "log_level: INFO\n"))
	assert.Equal(t, "data", DataDir())
	assert.Equal(t, filepath.Join("data", "secrets"), SecretsDir())
	assert.Equal(t, filepath.Join("data", "agent-manager.db"), GetConfig().Database.SQLitePath)
	assert.Equal(t, filepath.Join("data", "certs"), GetConfig().InternalServer.CertDir)

	require.NoError(t, loadWith(t, "amp: {data_dir: /var/lib/amp}\n"))
	assert.Equal(t, "/var/lib/amp", DataDir())
	assert.Equal(t, "/var/lib/amp/secrets", SecretsDir())
	assert.Equal(t, "/var/lib/amp/agent-manager.db", GetConfig().Database.SQLitePath)

	t.Setenv("AMP_SECRETS_DIR", "/run/amp-secrets")
	assert.Equal(t, "/run/amp-secrets", SecretsDir())
}

func TestDerivedDefaults(t *testing.T) {
	reloadAfter(t)
	unset(t, "KEY_MANAGER_JWKS_URL", "KEY_MANAGER_ISSUER", "KEY_MANAGER_AUDIENCE",
		"IDP_CLIENT_ID", "THUNDER_CLIENT_ID", "OAUTH_AUTHORIZATION_SERVERS", "THUNDER_RESOLVE_TO_HOST",
		"SERVER_PUBLIC_URL", "THUNDER_BASE_URL", "PLATFORM_ADMIN_OU_ID", "AUTH_MODE",
		"FILE_AUTH_USERS_PATH", "SERVER_PORT")
	t.Setenv("THUNDER_CLIENT_SECRET", "s")

	require.NoError(t, loadWith(t, `
server: {port: 9000, public_url: "http://localhost:9000"}
thunder: {base_url: "http://thunder.amp.localhost:8080", resolve_to_host: "thunder:8080"}
auth: {mode: file}
file_auth: {users_path: /tmp/users.yaml}
`))
	c := GetConfig()
	assert.Equal(t, "http://127.0.0.1:9000/auth/external/jwks.json", c.KeyManagerConfigurations.JWKSUrl)
	assert.Equal(t, []string{"Agent Management Platform Local", "http://thunder.amp.localhost:8080", "amp-file-auth"}, c.KeyManagerConfigurations.Issuer)
	assert.Equal(t, []string{
		"urn:wso2:amp", "localhost", "amp-api-client", "amp-console-client", "amctl", "am-mcp",
		"http://localhost:9000/mcp",
	}, c.KeyManagerConfigurations.Audience)
	assert.Equal(t, "amp-api-client", c.IDP.ClientID)
	assert.Equal(t, "amp-system-client", c.Thunder.ClientID)
	assert.Empty(t, c.OAuthAuthorizationServers, "file sign-in has no authorization server to advertise")
	assert.Equal(t, DefaultTrialOrgOUID, c.PlatformAdminOUID, "file sign-in's organization is the platform one")

	require.NoError(t, loadWith(t, `
server: {port: 9000, public_url: "http://localhost:9000"}
thunder: {base_url: "http://thunder.amp.localhost:8080", resolve_to_host: "thunder:8080"}
auth: {mode: idp}
`))
	assert.Equal(t, "http://thunder:8080/oauth2/jwks", GetConfig().KeyManagerConfigurations.JWKSUrl)
	assert.Equal(t, "http://thunder:8080/oauth2/jwks", GetConfig().Thunder.JWKSURL)

	// The dial address is ThunderID's plain-HTTP listener, as the admin client
	// dials it, whatever scheme the public URL has.
	require.NoError(t, loadWith(t, `
thunder: {base_url: "https://id.example.com", resolve_to_host: "thunder:8080"}
auth: {mode: idp}
`))
	assert.Equal(t, "http://thunder:8080/oauth2/jwks", GetConfig().KeyManagerConfigurations.JWKSUrl)
	assert.Equal(t, "http://thunder:8080/oauth2/jwks", GetConfig().Thunder.JWKSURL)

	t.Setenv("KEY_MANAGER_JWKS_URL", "http://explicit/jwks")
	require.NoError(t, loadWith(t, "auth: {mode: idp}\n"))
	assert.Equal(t, "http://explicit/jwks", GetConfig().KeyManagerConfigurations.JWKSUrl)
}

// The trial organization is file sign-in's; with file sign-in it is also the platform organization, so the trial
// admin keeps the cross-organization routes. With an identity provider the platform organization stays ThunderID's.
func TestPlatformAdminDefaultFollowsAuthMode(t *testing.T) {
	reloadAfter(t)
	unset(t, "PLATFORM_ADMIN_OU_ID", "DEFAULT_ORG_OU_ID", "DEFAULT_ORG_HANDLE", "AUTH_MODE", "FILE_AUTH_USERS_PATH")
	t.Setenv("THUNDER_CLIENT_SECRET", "s")
	base := "server: {port: 9000, public_url: \"http://localhost:9000\"}\n" +
		"thunder: {base_url: \"http://thunder.amp.localhost:8080\"}\n"
	file := base + "auth: {mode: file}\nfile_auth: {users_path: /tmp/users.yaml}\n"

	require.NoError(t, loadWith(t, file))
	assert.Equal(t, "00000000-0000-0000-0000-000000000001", GetConfig().DefaultOrg.OUID)
	assert.Equal(t, "default", GetConfig().DefaultOrg.Handle)
	t.Setenv("DEFAULT_ORG_HANDLE", "  Acme ")
	require.NoError(t, loadWith(t, file))
	assert.Equal(t, "acme", GetConfig().DefaultOrg.Handle, "normalised as amp init writes it into users.yaml")
	unset(t, "DEFAULT_ORG_HANDLE")
	assert.Equal(t, "00000000-0000-0000-0000-000000000001", GetConfig().PlatformAdminOUID)

	t.Setenv("DEFAULT_ORG_OU_ID", "   ")
	require.NoError(t, loadWith(t, file))
	assert.Equal(t, "00000000-0000-0000-0000-000000000001", GetConfig().DefaultOrg.OUID, "blank is unset")
	assert.Equal(t, "00000000-0000-0000-0000-000000000001", GetConfig().PlatformAdminOUID)
	unset(t, "DEFAULT_ORG_OU_ID")

	require.NoError(t, loadWith(t, file+"default: {org_ou_id: 0190a000-0000-7000-8000-0000000000bb}\n"))
	assert.Equal(t, "0190a000-0000-7000-8000-0000000000bb", GetConfig().PlatformAdminOUID, "follows the trial organization")

	require.NoError(t, loadWith(t, base+"auth: {mode: idp}\ndefault: {org_ou_id: 0190a000-0000-7000-8000-0000000000bb}\n"))
	assert.Equal(t, "01900000-0000-7000-8000-000000000001", GetConfig().PlatformAdminOUID, "an identity provider's stays ThunderID's")

	// Set but empty denies every caller the cross-organization routes, in either mode.
	t.Setenv("PLATFORM_ADMIN_OU_ID", "")
	for _, cfg := range []string{file, base + "auth: {mode: idp}\n"} {
		require.NoError(t, loadWith(t, cfg))
		assert.Empty(t, GetConfig().PlatformAdminOUID, "an explicitly empty value stays empty")
	}

	t.Setenv("PLATFORM_ADMIN_OU_ID", "0190a000-0000-7000-8000-0000000000cc")
	for _, cfg := range []string{file, base + "auth: {mode: idp}\n"} {
		require.NoError(t, loadWith(t, cfg))
		assert.Equal(t, "0190a000-0000-7000-8000-0000000000cc", GetConfig().PlatformAdminOUID, "an explicit value wins")
	}
}

// IDP_ISSUER names any OpenID Connect provider: the token check, the MCP
// authorization server and the console follow it, its key set is discovered,
// and none of the bundled ThunderID's clients or organization is assumed.
func TestExternalIdentityProvider(t *testing.T) {
	reloadAfter(t)
	unset(t, "KEY_MANAGER_JWKS_URL", "KEY_MANAGER_ISSUER", "KEY_MANAGER_AUDIENCE", "IDP_ISSUER", "IDP_AUDIENCE",
		"OAUTH_AUTHORIZATION_SERVERS", "THUNDER_RESOLVE_TO_HOST", "SERVER_PUBLIC_URL", "THUNDER_BASE_URL",
		"PLATFORM_ADMIN_OU_ID", "AUTH_MODE", "FILE_AUTH_USERS_PATH", "SERVER_PORT")
	t.Setenv("THUNDER_CLIENT_SECRET", "s")
	base := `
server: {port: 9000, public_url: "http://localhost:9000"}
thunder: {base_url: "http://thunder.amp.localhost:8080"}
auth: {mode: idp}
`

	require.NoError(t, loadWith(t, base+`idp: {issuer: "https://idp.example.com/", audience: "amp-api,amp-console"}`+"\n"))
	c := GetConfig()
	assert.Equal(t, IdentityProviderConfig{Issuer: "https://idp.example.com/", Bundled: false, Provider: IdentityProviderThunderID}, c.IdentityProvider)
	assert.Equal(t, []string{"Agent Management Platform Local", "https://idp.example.com/"}, c.KeyManagerConfigurations.Issuer,
		"the issuer is kept exactly as given")
	assert.Equal(t, []string{"amp-api", "amp-console", "http://localhost:9000/mcp"}, c.KeyManagerConfigurations.Audience)
	assert.Empty(t, c.KeyManagerConfigurations.JWKSUrl)
	assert.Equal(t, "https://idp.example.com/", c.KeyManagerConfigurations.DiscoveryIssuer)
	assert.Equal(t, []string{"https://idp.example.com/"}, c.OAuthAuthorizationServers)
	assert.Empty(t, c.PlatformAdminOUID, "another provider's platform organization is not known")

	t.Setenv("KEY_MANAGER_JWKS_URL", "https://idp.example.com/keys")
	require.NoError(t, loadWith(t, base+`idp: {issuer: "https://idp.example.com/", audience: amp-api}`+"\n"))
	assert.Equal(t, "https://idp.example.com/keys", GetConfig().KeyManagerConfigurations.JWKSUrl)
	assert.Empty(t, GetConfig().KeyManagerConfigurations.DiscoveryIssuer, "an explicit key set needs no discovery")
	unset(t, "KEY_MANAGER_JWKS_URL")

	require.NoError(t, loadWith(t, base+`idp: {issuer: "http://thunder.amp.localhost:8080/"}`+"\n"))
	c = GetConfig()
	assert.True(t, c.IdentityProvider.Bundled, "naming the bundled ThunderID is the bundled ThunderID")
	assert.Equal(t, "http://thunder.amp.localhost:8080/oauth2/jwks", c.KeyManagerConfigurations.JWKSUrl)
	assert.Equal(t, DefaultPlatformAdminOUID, c.PlatformAdminOUID)
	assert.Contains(t, c.KeyManagerConfigurations.Audience, "amp-console-client")
}

func TestValidateIdentityProviderAudience(t *testing.T) {
	for _, tc := range []struct {
		name, idpAudience, keyManagerAudience string
		effective                             []string
		wantErr                               string
	}{
		{"neither set", "", " ", nil, "IDP_AUDIENCE is required"},
		{"IDP_AUDIENCE set", "amp-api", "", []string{"amp-api"}, ""},
		{"KEY_MANAGER_AUDIENCE set", "", "amp-api", []string{"amp-api"}, ""},
		{"only separators", ",", "", nil, "name no audience"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &configReader{}
			validateIdentityProviderAudience("https://idp.example.com", tc.idpAudience, tc.keyManagerAudience, tc.effective, r)
			if tc.wantErr != "" {
				require.Len(t, r.errors, 1)
				assert.Contains(t, r.errors[0].Error(), tc.wantErr)
			} else {
				assert.Empty(t, r.errors)
			}
		})
	}
}

// With idp sign-in, no provider and no key set, the server would start and
// refuse every token, so it warns. A key set of its own is enough.
func TestIdentityProviderMissing(t *testing.T) {
	assert.True(t, identityProviderMissing(AuthModeIDP, "", ""))
	assert.False(t, identityProviderMissing(AuthModeIDP, "https://idp.example.com", ""))
	assert.False(t, identityProviderMissing(AuthModeIDP, "", "https://idp.example.com/jwks"))
	assert.False(t, identityProviderMissing(AuthModeFile, "", ""))
}

// idp.provider defaults to ThunderID, so a deployment that sets nothing new
// keeps ThunderID's admin features and its console sign-in.
func TestIDPProviderDefaultsToThunderID(t *testing.T) {
	reloadAfter(t)
	unset(t, "IDP_PROVIDER", "IDP_ISSUER", "AUTH_MODE", "FILE_AUTH_USERS_PATH")
	t.Setenv("THUNDER_CLIENT_SECRET", "s")
	require.NoError(t, loadWith(t, "thunder: {base_url: \"http://thunder.amp.localhost:8080\"}\nauth: {mode: idp}\n"))
	c := GetConfig()
	assert.Equal(t, IdentityProviderThunderID, c.IdentityProvider.Provider)
	assert.True(t, c.ThunderIDAdmin())

	require.NoError(t, loadWith(t, "auth: {mode: idp}\nidp: {provider: oidc, issuer: \"https://idp.example.com\", audience: amp}\n"))
	assert.Equal(t, IdentityProviderOIDC, GetConfig().IdentityProvider.Provider)
	assert.False(t, GetConfig().ThunderIDAdmin())
}

func TestConsoleAuthProviderError(t *testing.T) {
	assert.NoError(t, consoleAuthProviderError(""), "empty follows idp.provider")
	assert.NoError(t, consoleAuthProviderError(IdentityProviderThunderID))
	assert.NoError(t, consoleAuthProviderError(IdentityProviderOIDC))
	assert.EqualError(t, consoleAuthProviderError("odic"),
		`CONSOLE_AUTH_PROVIDER must be "thunderid" or "oidc", got "odic"`)
}

// Loading reports a bad identity provider kind, for the server and for the
// console, instead of starting with it.
func TestLoadRefusesUnknownIdentityProviderKinds(t *testing.T) {
	t.Cleanup(func() { loadSettings(false) })
	t.Chdir(t.TempDir())
	t.Setenv(FileEnv, "")
	t.Setenv("AUTH_MODE", AuthModeIDP)
	t.Setenv("IDP_ISSUER", "https://idp.example.com")
	t.Setenv("IDP_PROVIDER", "keycloak")
	t.Setenv("CONSOLE_AUTH_PROVIDER", "odic")
	loadSettings(false)
	err := errors.Join(pendingErrors...)
	assert.ErrorContains(t, err, `IDP_PROVIDER must be "thunderid" or "oidc", got "keycloak"`)
	assert.ErrorContains(t, err, `CONSOLE_AUTH_PROVIDER must be "thunderid" or "oidc", got "odic"`)
}

func TestIDPProviderErrors(t *testing.T) {
	assert.EqualError(t, idpProviderError(AuthModeIDP, "keycloak", "https://idp.example.com"),
		`IDP_PROVIDER must be "thunderid" or "oidc", got "keycloak"`)
	assert.EqualError(t, idpProviderError(AuthModeIDP, IdentityProviderOIDC, ""),
		"IDP_PROVIDER is oidc but IDP_ISSUER is unset: name the identity provider's issuer")
	assert.NoError(t, idpProviderError(AuthModeIDP, IdentityProviderOIDC, "https://idp.example.com"))
	assert.NoError(t, idpProviderError(AuthModeFile, IdentityProviderOIDC, ""))
}

func TestThunderIDAdmin(t *testing.T) {
	for _, tc := range []struct {
		authMode, provider string
		want               bool
	}{
		{AuthModeFile, IdentityProviderThunderID, false},
		{AuthModeIDP, IdentityProviderOIDC, false},
		{AuthModeIDP, IdentityProviderThunderID, true},
	} {
		c := &Config{AuthMode: tc.authMode, IdentityProvider: IdentityProviderConfig{Provider: tc.provider}}
		assert.Equal(t, tc.want, c.ThunderIDAdmin(), "%s with %s", tc.authMode, tc.provider)
	}
}
