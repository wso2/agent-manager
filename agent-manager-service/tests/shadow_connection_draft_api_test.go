//go:build integration

// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// TestShadowConnectionDraftTest_API: POST .../connections/test tests a
// connection form's values, new or of a saved connection, and stores nothing.
func TestShadowConnectionDraftTest_API(t *testing.T) {
	enableShadowAgents(t)
	allowPrivateShadowEndpoints(t)
	ctx := context.Background()
	ouID := "ou-" + uuid.NewString()
	app := apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{OpenChoreoClient: apitestutils.CreateMockOpenChoreoClient()},
		jwtassertion.NewMockMiddlewareWithOUID(t, ouID))
	api := shadowAPI{t: t, app: app, org: "shadow-org-" + uuid.NewString()[:6]}
	fake := fakeOpenAI(t)
	defer fake.Close()
	endpoints := map[string]string{"api": fake.URL + "/v1"}

	// A new connection: tested, not created.
	code, body := api.do(http.MethodPost, "/connections/test", map[string]any{
		"name": "OpenAI org", "provider": "openai", "endpoints": endpoints,
		"settings": map[string]any{"scopedKeys": map[string]any{"proj_alpha": shadowAlphaKey}},
	})
	require.Equal(t, http.StatusOK, code, string(body))
	test := decodeInto[spec.ShadowConnectionTest](t, body)
	assert.True(t, test.Ok, string(body))
	require.Len(t, test.Checks, 1)
	assert.Equal(t, "Agents (project proj_alpha)", test.Checks[0].Name)
	assert.NotContains(t, string(body), "SHADOWTESTSECRET", "a secret is never returned")
	var count int64
	require.NoError(t, db.GetDB().WithContext(ctx).Model(&models.ShadowConnection{}).Where("ou_id = ?", ouID).Count(&count).Error)
	assert.Zero(t, count, "nothing is created")

	// A saved connection: its stored key is used for an empty one, and its last
	// test is not changed.
	code, body = api.do(http.MethodPost, "/connections", map[string]any{
		"name": "OpenAI org", "provider": "openai", "endpoints": endpoints,
		"settings": map[string]any{"scopedKeys": map[string]any{"proj_alpha": shadowAlphaKey}},
	})
	require.Equal(t, http.StatusCreated, code, string(body))
	conn := decodeInto[spec.ShadowConnectionResponse](t, body)
	code, body = api.do(http.MethodPost, "/connections/test", map[string]any{
		"connectionId": conn.Id, "provider": "openai", "endpoints": endpoints,
		"settings": map[string]any{"scopedKeys": map[string]any{"proj_alpha": "", "proj_beta": shadowBetaKey}},
	})
	require.Equal(t, http.StatusOK, code, string(body))
	test = decodeInto[spec.ShadowConnectionTest](t, body)
	assert.True(t, test.Ok, string(body))
	assert.Len(t, test.Checks, 2, "the stored key and the new one")
	var stored models.ShadowConnection
	require.NoError(t, db.GetDB().WithContext(ctx).Where("id = ?", conn.Id).First(&stored).Error)
	assert.Nil(t, stored.LastTestedAt, "the test result is not saved")
	assert.Nil(t, stored.LastTestResult)
	assert.Equal(t, []string{"proj_alpha"}, stored.Config.ScopedKeyIDs, "the form's values are not saved")

	// Refused.
	code, _ = api.do(http.MethodPost, "/connections/test", map[string]any{
		"connectionId": "not-a-uuid", "provider": "openai", "settings": map[string]any{},
	})
	assert.Equal(t, http.StatusBadRequest, code, "an invalid connectionId")
	code, _ = api.do(http.MethodPost, "/connections/test", map[string]any{
		"connectionId": uuid.NewString(), "provider": "openai", "settings": map[string]any{},
	})
	assert.Equal(t, http.StatusNotFound, code, "an unknown connection")
	code, _ = api.do(http.MethodPost, "/connections/test", map[string]any{
		"provider": "github", "settings": map[string]any{"organization": "acme"},
	})
	assert.Equal(t, http.StatusBadRequest, code, "GitHub has no credential to test")
}

// TestShadowConnectionDraftTest_API_Limit: testing a form shares the source
// test limit, so it cannot get around it: a new connection's test counts for
// the organization (20 a minute), and past it the route answers 429.
func TestShadowConnectionDraftTest_API_Limit(t *testing.T) {
	enableShadowAgents(t)
	allowPrivateShadowEndpoints(t)
	app := apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{OpenChoreoClient: apitestutils.CreateMockOpenChoreoClient()},
		jwtassertion.NewMockMiddlewareWithOUID(t, "ou-"+uuid.NewString()))
	api := shadowAPI{t: t, app: app, org: "shadow-org-" + uuid.NewString()[:6]}
	fake := fakeOpenAI(t)
	defer fake.Close()
	form := map[string]any{
		"provider": "openai", "endpoints": map[string]string{"api": fake.URL + "/v1"},
		"settings": map[string]any{"scopedKeys": map[string]any{"proj_alpha": shadowAlphaKey}},
	}
	for i := 0; i < 20; i++ {
		code, body := api.do(http.MethodPost, "/connections/test", form)
		require.Equal(t, http.StatusOK, code, string(body))
	}
	code, body := api.do(http.MethodPost, "/connections/test", form)
	assert.Equal(t, http.StatusTooManyRequests, code, string(body))
	assert.Contains(t, string(body), "Too many source tests in the last minute")
}
