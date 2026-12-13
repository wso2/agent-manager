//go:build integration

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

package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// providersApp is the API with the AI Gateway compiled in and off, signed in
// as an admin of a fresh organization, whose id it returns too.
func providersApp(t *testing.T) (http.Handler, string) {
	t.Helper()
	aigateway.SetCurrent(nil)
	org, handle := freshOrg()
	app, _ := apitestutils.MakeAppClientOn(t, wiring.TestClients{
		PlatformRepository: repositories.NewPlatformRepo(db.GetDB()),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, signedIn(org, handle, adminScopes()), []string{aigateway.Name}, nil)
	return app, org
}

func providersPath(suffix string) string { return "/api/v1/llm-providers" + suffix }

// providerDocument is an LLM provider document on template with the upstream
// main (and sandbox, when not nil).
func providerDocument(handle, displayName, template string, main, sandbox map[string]any) map[string]any {
	upstream := map[string]any{"main": main}
	if sandbox != nil {
		upstream["sandbox"] = sandbox
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "LlmProvider",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": displayName, "template": template, "upstream": upstream,
			"modelProviders": []any{map[string]any{"id": "openai", "models": []any{map[string]any{"id": "gpt-4o"}}}},
		},
	}
}

func apiKeyEndpoint(url, value string) map[string]any {
	return map[string]any{"url": url, "auth": map[string]any{"type": "api-key", "header": "Authorization", "value": value}}
}

// providerDoc is the parts of a provider document the tests read.
type providerDoc struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid"`
	} `json:"metadata"`
	Spec struct {
		DisplayName string `json:"displayName"`
		Template    string `json:"template"`
		Upstream    struct {
			Main, Sandbox *struct {
				URL  string `json:"url"`
				Auth *struct {
					Type   string  `json:"type"`
					Header string  `json:"header"`
					Value  *string `json:"value"`
				} `json:"auth"`
			}
		} `json:"upstream"`
		ModelProviders []struct {
			ID string `json:"id"`
		} `json:"modelProviders"`
	} `json:"spec"`
}

// storedUpstream is the upstream column of a provider's row, as stored.
func storedUpstream(t *testing.T, org, handle string) string {
	t.Helper()
	var upstream string
	require.NoError(t, db.GetDB().Raw(`SELECT upstream FROM llm_providers WHERE org_id = ? AND handle = ?`, org, handle).
		Scan(&upstream).Error)
	return upstream
}

// With the gateway off, LLM providers are the core's: one is created with
// credentials for both endpoints, read with them redacted, changed, listed and
// deleted. Only the gateway's parts of a provider answer 501.
func TestCoreProvidersWithGatewayOff(t *testing.T) {
	app, org := providersApp(t)

	created := decodeAs[providerDoc](t, mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("openai-main", "OpenAI", "openai",
			apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-main-secret"),
			apiKeyEndpoint("https://sandbox.openai.com/v1", "Bearer sk-sandbox-secret"))))
	assert.Equal(t, "openai-main", created.Metadata.Name)
	assert.NotEmpty(t, created.Metadata.UID)

	stored := storedUpstream(t, org, "openai-main")
	require.NotEmpty(t, stored)
	assert.NotContains(t, stored, "sk-main-secret", "the main credential is sealed in the secrets store")
	assert.NotContains(t, stored, "sk-sandbox-secret", "the sandbox credential is sealed in the secrets store")
	var upstream struct {
		Main, Sandbox struct {
			Auth struct {
				SecretID string `json:"secretId"`
			} `json:"auth"`
		}
	}
	require.NoError(t, json.Unmarshal([]byte(stored), &upstream))
	assert.NotEmpty(t, upstream.Main.Auth.SecretID)
	assert.NotEmpty(t, upstream.Sandbox.Auth.SecretID)

	status, body := call(t, app, http.MethodPost, providersPath(""),
		providerDocument("openai-main", "Again", "openai", apiKeyEndpoint("https://api.openai.com/v1", "x"), nil))
	assert.Equal(t, http.StatusConflict, status, string(body))

	got := decodeAs[providerDoc](t, mustCall(t, app, http.StatusOK, http.MethodGet, providersPath("/openai-main"), nil))
	assert.Equal(t, "OpenAI", got.Spec.DisplayName)
	assert.Equal(t, "openai", got.Spec.Template)
	require.NotNil(t, got.Spec.Upstream.Main)
	require.NotNil(t, got.Spec.Upstream.Sandbox)
	assert.Equal(t, "https://api.openai.com/v1", got.Spec.Upstream.Main.URL)
	require.NotNil(t, got.Spec.Upstream.Main.Auth.Value)
	assert.Equal(t, "***REDACTED***", *got.Spec.Upstream.Main.Auth.Value)
	assert.Equal(t, "***REDACTED***", *got.Spec.Upstream.Sandbox.Auth.Value)
	require.Len(t, got.Spec.ModelProviders, 1)

	// A PUT that sends the redacted value back keeps the credential.
	doc := providerDocument("openai-main", "OpenAI v2", "openai",
		apiKeyEndpoint("https://api.openai.com/v2", "***REDACTED***"), apiKeyEndpoint("https://sandbox.openai.com/v1", "***REDACTED***"))
	updated := decodeAs[providerDoc](t, mustCall(t, app, http.StatusOK, http.MethodPut, providersPath("/openai-main"), doc))
	assert.Equal(t, "OpenAI v2", updated.Spec.DisplayName)
	assert.Equal(t, "https://api.openai.com/v2", updated.Spec.Upstream.Main.URL)
	var after struct {
		Main struct {
			Auth struct {
				SecretID string `json:"secretId"`
			} `json:"auth"`
		}
	}
	require.NoError(t, json.Unmarshal([]byte(storedUpstream(t, org, "openai-main")), &after))
	assert.Equal(t, upstream.Main.Auth.SecretID, after.Main.Auth.SecretID, "the credential was kept")

	status, body = call(t, app, http.MethodPut, providersPath("/openai-main"),
		providerDocument("renamed", "x", "openai", apiKeyEndpoint("https://api.openai.com/v1", "x"), nil))
	assert.Equal(t, http.StatusBadRequest, status, "the handle cannot change: %s", body)

	mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("second", "Second", "anthropic", map[string]any{"url": "https://api.anthropic.com"}, nil))
	list := decodeAs[struct {
		List []providerDoc `json:"list"`
	}](t, mustCall(t, app, http.StatusOK, http.MethodGet, providersPath(""), nil))
	names := []string{}
	for _, p := range list.List {
		names = append(names, p.Metadata.Name)
	}
	assert.ElementsMatch(t, []string{"openai-main", "second"}, names)

	// The gateway's parts of a provider are the gateway's.
	for _, path := range []string{"/openai-main/gateway-config", "/openai-main/deployments"} {
		status, body = call(t, app, http.MethodGet, providersPath(path), nil)
		assert.Equal(t, http.StatusNotImplemented, status, "%s: %s", path, body)
	}
	status, body = call(t, app, http.MethodPut, providersPath("/openai-main/gateway-config"), map[string]any{"context": "/x"})
	assert.Equal(t, http.StatusNotImplemented, status, string(body))

	status, body = call(t, app, http.MethodPost, providersPath(""),
		providerDocument("no-template", "x", "missing-template", apiKeyEndpoint("https://x.example.com", "x"), nil))
	assert.Equal(t, http.StatusBadRequest, status, "an unknown template is refused: %s", body)

	mustCall(t, app, http.StatusNoContent, http.MethodDelete, providersPath("/openai-main"), nil)
	status, body = call(t, app, http.MethodGet, providersPath("/openai-main"), nil)
	assert.Equal(t, http.StatusNotFound, status, string(body))
	var secrets int64
	require.NoError(t, db.GetDB().Raw(`SELECT count(*) FROM secrets WHERE org_id = ? AND owner_kind = 'llm_provider'`, org).
		Scan(&secrets).Error)
	assert.Zero(t, secrets, "the deleted provider's credentials went with it")
}

// A template a provider uses cannot be deleted; the refusal names the
// provider. Once the provider is gone the template can go.
func TestTemplateInUseCannotBeDeleted(t *testing.T) {
	app, _ := providersApp(t)
	mustCall(t, app, http.StatusCreated, http.MethodPost, templatesPath(""),
		templateDocument("inhouse", "In-house", map[string]any{"endpointUrl": "https://llm.internal/v1"}))
	mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("uses-inhouse", "Uses in-house", "inhouse", map[string]any{"url": "https://llm.internal/v1"}, nil))

	status, body := call(t, app, http.MethodDelete, templatesPath("/inhouse"), nil)
	require.Equal(t, http.StatusConflict, status, string(body))
	assert.Equal(t, "TEMPLATE_IN_USE", errorOf(t, body).Code)
	assert.Contains(t, string(body), "uses-inhouse")
	mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath("/inhouse"), nil)

	mustCall(t, app, http.StatusNoContent, http.MethodDelete, providersPath("/uses-inhouse"), nil)
	mustCall(t, app, http.StatusNoContent, http.MethodDelete, templatesPath("/inhouse"), nil)
}

// A PUT that leaves an endpoint's auth block out removes its credential, even
// when the provider's template has an auth scheme: the secret is released and
// modules find no credential to read.
func TestProviderUpdateWithoutAuthRemovesTheCredential(t *testing.T) {
	app, org := providersApp(t)
	mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("drop-auth", "Drop auth", "openai",
			apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-main"), apiKeyEndpoint("https://sandbox.example.com", "sk-sandbox")))
	core := repositories.NewCoreReadAPI(db.GetDB(), nil, nil)
	before, err := core.GetLLMProvider(context.Background(), org, "drop-auth")
	require.NoError(t, err)
	require.False(t, before.Main.Credential.IsZero())
	secrets := func() int64 {
		var n int64
		require.NoError(t, db.GetDB().Raw(`SELECT count(*) FROM secrets WHERE org_id = ? AND owner_kind = 'llm_provider'`, org).
			Scan(&n).Error)
		return n
	}
	require.EqualValues(t, 2, secrets())

	// The sandbox keeps its URL but drops its auth block.
	got := decodeAs[providerDoc](t, mustCall(t, app, http.StatusOK, http.MethodPut, providersPath("/drop-auth"),
		providerDocument("drop-auth", "Drop auth", "openai",
			apiKeyEndpoint("https://api.openai.com/v1", "***REDACTED***"), map[string]any{"url": "https://sandbox.example.com"})))
	assert.Nil(t, got.Spec.Upstream.Sandbox.Auth, "the sandbox has no auth")
	assert.EqualValues(t, 1, secrets(), "the sandbox secret is released")

	// The main endpoint drops its auth block, although openai has an auth scheme.
	got = decodeAs[providerDoc](t, mustCall(t, app, http.StatusOK, http.MethodPut, providersPath("/drop-auth"),
		providerDocument("drop-auth", "Drop auth", "openai", map[string]any{"url": "https://api.openai.com/v1"}, nil)))
	assert.Nil(t, got.Spec.Upstream.Main.Auth, "the main endpoint has no auth")
	assert.Zero(t, secrets(), "the main secret is released")

	after, err := core.GetLLMProvider(context.Background(), org, "drop-auth")
	require.NoError(t, err)
	assert.True(t, after.Main.Credential.IsZero(), "no credential to read")
	_, err = core.ReadCredential(context.Background(), before.Main.Credential)
	assert.ErrorIs(t, err, modkit.ErrNotFound)
}

// An empty api-key value is refused on either endpoint (400), so it never
// removes a credential unseen; the stored credentials are kept.
func TestProviderEmptyAPIKeyValueIsRefused(t *testing.T) {
	app, org := providersApp(t)
	status, body := call(t, app, http.MethodPost, providersPath(""),
		providerDocument("empty-key", "Empty key", "openai", apiKeyEndpoint("https://api.openai.com/v1", ""), nil))
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "spec.upstream.main.auth.value is empty")

	mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("empty-key", "Empty key", "openai",
			apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-main"), apiKeyEndpoint("https://sandbox.example.com", "sk-sandbox")))
	core := repositories.NewCoreReadAPI(db.GetDB(), nil, nil)
	before, err := core.GetLLMProvider(context.Background(), org, "empty-key")
	require.NoError(t, err)

	for name, doc := range map[string]map[string]any{
		"main": providerDocument("empty-key", "Empty key", "openai",
			apiKeyEndpoint("https://api.openai.com/v1", ""), apiKeyEndpoint("https://sandbox.example.com", "***REDACTED***")),
		"sandbox": providerDocument("empty-key", "Empty key", "openai",
			apiKeyEndpoint("https://api.openai.com/v1", "***REDACTED***"), apiKeyEndpoint("https://sandbox.example.com", "")),
	} {
		status, body := call(t, app, http.MethodPut, providersPath("/empty-key"), doc)
		require.Equal(t, http.StatusBadRequest, status, "%s: %s", name, body)
		assert.Contains(t, string(body), "spec.upstream."+name+".auth.value is empty")
	}

	after, err := core.GetLLMProvider(context.Background(), org, "empty-key")
	require.NoError(t, err)
	assert.Equal(t, before.Main.Credential, after.Main.Credential, "the main credential is kept")
	assert.Equal(t, before.Sandbox.Credential, after.Sandbox.Credential, "the sandbox credential is kept")
	assert.False(t, after.Sandbox.Credential.IsZero())
}

// seedLLMProxy writes the gateway's rows of an LLM proxy with the handle that fronts the provider, as the gateway
// would: its tables exist, and its delete hooks run, whether it is on or off.
func seedLLMProxy(t *testing.T, org, providerID, handle string) {
	t.Helper()
	gdb := db.GetDB()
	project := dbtest.Project(t, gdb, org, "proj-"+uuid.NewString()[:8])
	id := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_artifacts (id, org_id, kind, handle, name, version, in_catalog,
		created_at, updated_at) VALUES (?, ?, 'LlmProxy', ?, ?, 'v1.0', ?, ?, ?)`, id, org, handle, handle, false, now, now).Error)
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_llm_proxies (id, org_id, project_id, provider_id, status, configuration)
		VALUES (?, ?, ?, ?, 'CREATED', '{}')`, id, org, project, providerID).Error)
}

// With the gateway off, a provider an LLM proxy fronts cannot be deleted: the
// gateway's delete hooks run whether it is on or off, and the refusal names
// the proxy.
func TestProviderInUseRefusesDeleteWhenGatewayOff(t *testing.T) {
	app, org := providersApp(t)
	created := decodeAs[providerDoc](t, mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("in-use", "In use", "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-x"), nil)))
	seedLLMProxy(t, org, created.Metadata.UID, "fronting-proxy")

	status, body := call(t, app, http.MethodDelete, providersPath("/in-use"), nil)
	require.Equal(t, http.StatusConflict, status, string(body))
	assert.Contains(t, string(body), "fronting-proxy")
	mustCall(t, app, http.StatusOK, http.MethodGet, providersPath("/in-use"), nil)
}

// A gateway finalize hook that fails rolls the provider delete back: the
// provider and the gateway's rows of it stay.
func TestProviderDeleteRollsBackWhenTheGatewayCannotCleanUp(t *testing.T) {
	app, org := providersApp(t)
	created := decodeAs[providerDoc](t, mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("kept", "Kept", "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-x"), nil)))
	gdb := db.GetDB()
	now := time.Now().UTC()
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_artifacts (id, org_id, kind, handle, name, version, in_catalog,
		created_at, updated_at) VALUES (?, ?, 'LlmProvider', 'kept', 'kept', 'v1.0', ?, ?, ?)`, created.Metadata.UID, org, true, now, now).Error)
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_llm_providers (provider_id, org_id, created_at, updated_at)
		VALUES (?, ?, ?, ?)`, created.Metadata.UID, org, now, now).Error)
	// A teardown already recorded under the provider's id makes the finalize hook's insert fail.
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_llm_provider_teardowns (provider_id, org_id, gateways, created_at, updated_at)
		VALUES (?, ?, '[]', ?, ?)`, created.Metadata.UID, org, now, now).Error)
	t.Cleanup(func() {
		gdb.Exec(`DELETE FROM mod_ai_gateway_llm_provider_teardowns WHERE provider_id = ?`, created.Metadata.UID)
	})

	status, body := call(t, app, http.MethodDelete, providersPath("/kept"), nil)
	require.GreaterOrEqual(t, status, http.StatusBadRequest, string(body))
	mustCall(t, app, http.StatusOK, http.MethodGet, providersPath("/kept"), nil)
	var left int64
	require.NoError(t, gdb.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_llm_providers WHERE provider_id = ?`, created.Metadata.UID).
		Scan(&left).Error)
	assert.EqualValues(t, 1, left, "the gateway's config of the provider stays")
}
