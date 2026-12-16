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
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// shadowScanTokenClient is the scan client (AMP_SHADOW_RUNNER_CLIENT_ID), a
// client of its own; shadowServiceClient is this service's own client
// (IDP_CLIENT_ID), which never issues scan tokens.
const (
	shadowScanTokenClient = "amp-shadow-scan-client-test"
	shadowServiceClient   = "amp-api-client-test"
)

// claimsMiddleware puts the claims *current points at on every request, as
// the JWT middleware does for a verified token, with the raw token *raw.
func claimsMiddleware(current **jwtassertion.TokenClaims, raw *string) jwtassertion.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := jwtassertion.ContextWithTokenClaimsAndScope(r.Context(), *current)
			ctx = jwtassertion.ContextWithJWT(ctx, *raw)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// pendingScanWithToken creates a pending scan of conn whose scan token is
// token, as creating a scan command does.
func pendingScanWithToken(
	t *testing.T, repo repositories.ShadowAgentRepository, ouID string, connID uuid.UUID, token string,
) *models.ShadowScan {
	t.Helper()
	hash := sha256.Sum256([]byte(token))
	scan := &models.ShadowScan{
		ID: uuid.New(), OUID: ouID, Status: models.ShadowScanPending, ConnectionIDs: []string{connID.String()},
		Options: models.ShadowScanOptions{DirectUpload: true}, ScanTokenSHA256: hash[:],
	}
	require.NoError(t, repo.CreatePendingScan(context.Background(), scan))
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE id = ?", scan.ID) })
	return scan
}

func adminScopes() string {
	perms := rbac.PredefinedRolePermissions[rbac.RoleAdmin]
	scopes := make([]string, 0, len(perms))
	for _, p := range perms {
		scopes = append(scopes, p.Scope())
	}
	return strings.Join(scopes, " ")
}

// TestShadowScanPublishThroughTheRouteStack sends a publish through the real
// route stack (the permission check, then the scan token check): a scan token
// (the scan client, the publish scope alone, an ouId and no ouHandle)
// reaches the handler and finishes the scan; an Admin's user token, whose
// role holds the publish permission, a token of this service's own client and
// tokens with other scopes do not.
func TestShadowScanPublishThroughTheRouteStack(t *testing.T) {
	enableShadowAgents(t)
	ctx := context.Background()
	cfg := config.GetConfig()
	origClient := cfg.IDP.ClientID
	origScanClient := cfg.ShadowRunner.ClientID
	origEnabled := cfg.ShadowRunner.Enabled
	cfg.IDP.ClientID = shadowServiceClient
	cfg.ShadowRunner.ClientID = shadowScanTokenClient
	cfg.ShadowRunner.Enabled = true // source code scans are off by default
	t.Cleanup(func() {
		cfg.IDP.ClientID = origClient
		cfg.ShadowRunner.ClientID = origScanClient
		cfg.ShadowRunner.Enabled = origEnabled
	})

	ouID := "ou-" + uuid.NewString()
	repo := repositories.NewShadowAgentRepository(db.GetDB())
	conn := &models.ShadowConnection{
		ID: uuid.New(), OUID: ouID, Name: "repos", Provider: models.ShadowProviderGitHub,
		Config: models.ShadowConnectionConfig{
			Endpoints: map[string]string{"api": "https://api.github.com"}, Organization: "acme", AllRepositories: true,
		},
		SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(ctx, conn))
	t.Cleanup(func() { _, _ = repo.DeleteConnection(context.Background(), ouID, conn.ID) })
	const scanToken, otherScanToken = "scan-token-1", "scan-token-2"
	scan := pendingScanWithToken(t, repo, ouID, conn.ID, scanToken)
	otherScan := pendingScanWithToken(t, repo, ouID, conn.ID, otherScanToken)

	var current *jwtassertion.TokenClaims
	raw := scanToken
	app := apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{OpenChoreoClient: apitestutils.CreateMockOpenChoreoClient()},
		claimsMiddleware(&current, &raw))
	exp := jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	body := `{"complete":true,"scannedRepositories":["acme/agent"],"failedRepositories":[],
		"agents":[{"externalId":"acme/agent:agent.py","name":"agent","repository":"agent",
		"attributes":{"reviewedBy":"rules"},
		"evidence":[{"code":"github.d2_agent_import","source":"agent.py","observed":{}}]}]}`
	send := func(path, body string, claims *jwtassertion.TokenClaims) (int, string) {
		current = claims
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, req)
		return rr.Code, rr.Body.String()
	}
	publishBodyTo := func(scanID uuid.UUID, body string, claims *jwtassertion.TokenClaims) (int, string) {
		return send("/api/v1/shadow-agent-publisher/scans/"+scanID.String()+"/results", body, claims)
	}
	publishTo := func(scanID uuid.UUID, claims *jwtassertion.TokenClaims) (int, string) {
		return publishBodyTo(scanID, body, claims)
	}
	publish := func(claims *jwtassertion.TokenClaims) (int, string) { return publishTo(scan.ID, claims) }
	adminClaims := &jwtassertion.TokenClaims{
		Sub: "admin-user", OuId: ouID, OuHandle: "acme-org", ClientID: "amp-console", Scope: adminScopes(),
		RegisteredClaims: exp,
	}

	refused := map[string]*jwtassertion.TokenClaims{
		"an Admin's user token": {
			Sub: "admin-user", OuId: ouID, OuHandle: "acme-org", ClientID: "amp-console", Scope: adminScopes(),
			RegisteredClaims: exp,
		},
		"a user token with only the publish scope": {
			Sub: "admin-user", OuId: ouID, OuHandle: "acme-org", ClientID: "amp-console",
			Scope: rbac.ShadowAgentPublish.Scope(), RegisteredClaims: exp,
		},
		"the scan client with another scope too": {
			OuId: ouID, ClientID: shadowScanTokenClient,
			Scope: rbac.ShadowAgentPublish.Scope() + " " + rbac.ShadowAgentManage.Scope(), RegisteredClaims: exp,
		},
		"the scan client with the build scope": {
			OuId: ouID, ClientID: shadowScanTokenClient, Scope: rbac.AgentBuild.Scope(), RegisteredClaims: exp,
		},
		"this service's own client with only the publish scope": {
			OuId: ouID, ClientID: shadowServiceClient, Scope: rbac.ShadowAgentPublish.Scope(), RegisteredClaims: exp,
		},
	}
	for name, claims := range refused {
		code, resp := publish(claims)
		assert.Equal(t, http.StatusForbidden, code, "%s: %s", name, resp)
	}
	scanTokenClaims := &jwtassertion.TokenClaims{
		OuId: ouID, ClientID: shadowScanTokenClient, Scope: rbac.ShadowAgentPublish.Scope(), RegisteredClaims: exp,
	}
	// A valid scan token of the same organization, issued for another scan.
	raw = otherScanToken
	code, resp := publish(scanTokenClaims)
	assert.Equal(t, http.StatusForbidden, code, "another scan's token: %s", resp)
	raw = scanToken

	got, err := repo.GetScan(ctx, ouID, scan.ID)
	require.NoError(t, err)
	require.Equal(t, models.ShadowScanPending, got.Status, "a refused token changes nothing")

	code, resp = publish(scanTokenClaims)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Contains(t, resp, `"status":"succeeded"`)
	assert.Contains(t, resp, `"findingsCount":1`)

	got, err = repo.GetScan(ctx, ouID, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	bodySum := sha256.Sum256([]byte(body))
	assert.Equal(t, bodySum[:], got.PublishBodySHA256, "the publish's body hash is stored with the scan")
	require.Len(t, got.Results, 1)
	assert.Equal(t, []string{"agent"}, got.Results[0].ScannedRepositories, "acme/agent and agent are one repository")
	rows, _, err := repo.ListFindings(ctx, ouID, repositories.ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "agent", rows[0].Scope)

	// A repeat by the same token with the same body (the scan command
	// retries when the answer was lost) gets the saved outcome and writes
	// nothing; a different body is refused.
	code, resp = publishBodyTo(scan.ID, `{"complete":true,"scannedRepositories":["acme/agent"]}`, current)
	assert.Equal(t, http.StatusConflict, code, resp)
	assert.Contains(t, resp, "already published")
	code, resp = publish(current)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Contains(t, resp, `"status":"succeeded"`)
	assert.Contains(t, resp, `"findingsCount":1`)
	again, err := repo.GetScan(ctx, ouID, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, got.UpdatedAt, again.UpdatedAt, "the repeat does not touch the scan")
	assert.Equal(t, got.Results, again.Results)
	againRows, _, err := repo.ListFindings(ctx, ouID, repositories.ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, againRows, 1)
	assert.Equal(t, rows[0].LastSeenAt, againRows[0].LastSeenAt, "the repeat does not touch the agents")

	got, err = repo.GetScan(ctx, ouID, otherScan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status, "the other scan is untouched")

	// A scan that ended without results still refuses its own token.
	cancelled, err := repo.CancelPendingScan(ctx, ouID, otherScan.ID, time.Now())
	require.NoError(t, err)
	require.True(t, cancelled)
	raw = otherScanToken
	code, resp = publishTo(otherScan.ID, scanTokenClaims)
	assert.Equal(t, http.StatusConflict, code, resp)
	assert.Contains(t, resp, models.ShadowScanCancelledMessage)

	// A scan whose results file was uploaded from the console stores no body
	// hash, so its scan token's publish of the same body is refused.
	const uploadedScanToken = "scan-token-3"
	uploaded := pendingScanWithToken(t, repo, ouID, conn.ID, uploadedScanToken)
	code, resp = send("/api/v1/orgs/acme-org/shadow-agents/scans/"+uploaded.ID.String()+"/results", body, adminClaims)
	require.Equal(t, http.StatusOK, code, resp)
	got, err = repo.GetScan(ctx, ouID, uploaded.ID)
	require.NoError(t, err)
	assert.Nil(t, got.PublishBodySHA256, "a console upload stores no body hash")
	raw = uploadedScanToken
	code, resp = publishTo(uploaded.ID, scanTokenClaims)
	assert.Equal(t, http.StatusConflict, code, resp)
	assert.Contains(t, resp, "already published")
}

// TestShadowScanUploadByAUserThroughTheRouteStack uploads a results file the
// way the console does: an Admin's user token, the org in the path.
func TestShadowScanUploadByAUserThroughTheRouteStack(t *testing.T) {
	enableShadowAgents(t)
	ctx := context.Background()
	cfg := config.GetConfig()
	origEnabled := cfg.ShadowRunner.Enabled
	cfg.ShadowRunner.Enabled = true
	t.Cleanup(func() { cfg.ShadowRunner.Enabled = origEnabled })

	ouID := "ou-" + uuid.NewString()
	repo := repositories.NewShadowAgentRepository(db.GetDB())
	conn := &models.ShadowConnection{
		ID: uuid.New(), OUID: ouID, Name: "repos", Provider: models.ShadowProviderGitHub,
		Config: models.ShadowConnectionConfig{
			Endpoints: map[string]string{"api": "https://api.github.com"}, Organization: "acme", AllRepositories: true,
		},
		SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(ctx, conn))
	t.Cleanup(func() { _, _ = repo.DeleteConnection(context.Background(), ouID, conn.ID) })
	scan := &models.ShadowScan{
		ID: uuid.New(), OUID: ouID, Status: models.ShadowScanPending, ConnectionIDs: []string{conn.ID.String()},
	}
	require.NoError(t, repo.CreateScan(ctx, scan))
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE id = ?", scan.ID) })

	exp := jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	current := &jwtassertion.TokenClaims{
		Sub: "admin-user", OuId: ouID, OuHandle: "acme-org", ClientID: "amp-console", Scope: adminScopes(),
		RegisteredClaims: exp,
	}
	raw := "user-token"
	app := apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{OpenChoreoClient: apitestutils.CreateMockOpenChoreoClient()},
		claimsMiddleware(&current, &raw))
	body := `{"complete":true,"scannedRepositories":["acme/agent"],"failedRepositories":[],
		"agents":[{"externalId":"acme/agent:agent.py","name":"agent","repository":"agent",
		"attributes":{"reviewedBy":"rules"},
		"evidence":[{"code":"github.d2_agent_import","source":"agent.py","observed":{}}]}]}`
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/orgs/acme-org/shadow-agents/scans/"+scan.ID.String()+"/results", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	app.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Body.String(), `"findingsCount":1`)
}

// TestShadowScanResultPartsThroughTheRouteStack publishes results in parts
// through the real route stack: the parts route takes a scan token only, as
// the results route does, and requires the part fields; the scan waits for
// its missing part and finishes with the last one.
func TestShadowScanResultPartsThroughTheRouteStack(t *testing.T) {
	enableShadowAgents(t)
	ctx := context.Background()
	cfg := config.GetConfig()
	origClient, origScanClient, origEnabled := cfg.IDP.ClientID, cfg.ShadowRunner.ClientID, cfg.ShadowRunner.Enabled
	cfg.IDP.ClientID, cfg.ShadowRunner.ClientID, cfg.ShadowRunner.Enabled = shadowServiceClient, shadowScanTokenClient, true
	t.Cleanup(func() {
		cfg.IDP.ClientID, cfg.ShadowRunner.ClientID, cfg.ShadowRunner.Enabled = origClient, origScanClient, origEnabled
	})

	ouID := "ou-" + uuid.NewString()
	repo := repositories.NewShadowAgentRepository(db.GetDB())
	conn := &models.ShadowConnection{
		ID: uuid.New(), OUID: ouID, Name: "repos", Provider: models.ShadowProviderGitHub,
		Config: models.ShadowConnectionConfig{
			Endpoints: map[string]string{"api": "https://api.github.com"}, Organization: "acme", AllRepositories: true,
		},
		SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(ctx, conn))
	t.Cleanup(func() { _, _ = repo.DeleteConnection(context.Background(), ouID, conn.ID) })
	const scanToken = "scan-token-parts"
	scan := pendingScanWithToken(t, repo, ouID, conn.ID, scanToken)

	var current *jwtassertion.TokenClaims
	raw := scanToken
	app := apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{OpenChoreoClient: apitestutils.CreateMockOpenChoreoClient()},
		claimsMiddleware(&current, &raw))
	exp := jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	send := func(method, path, body string, claims *jwtassertion.TokenClaims) (int, string) {
		current = claims
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, req)
		return rr.Code, rr.Body.String()
	}
	partBody := func(n int) string {
		return fmt.Sprintf(`{"part":%d,"parts":2,"resultsId":"run-1","complete":true,"scannedRepositories":["agent"],
			"failedRepositories":[],"agents":[{"externalId":"acme/agent:agent%d.py","name":"agent","repository":"agent",
			"attributes":{"reviewedBy":"rules"},
			"evidence":[{"code":"github.d2_agent_import","source":"agent.py","observed":{}}]}]}`, n, n)
	}
	partsPath := "/api/v1/shadow-agent-publisher/scans/" + scan.ID.String() + "/result-parts"
	scanTokenClaims := &jwtassertion.TokenClaims{
		OuId: ouID, ClientID: shadowScanTokenClient, Scope: rbac.ShadowAgentPublish.Scope(), RegisteredClaims: exp,
	}
	adminClaims := &jwtassertion.TokenClaims{
		Sub: "admin-user", OuId: ouID, OuHandle: "acme-org", ClientID: "amp-console", Scope: adminScopes(),
		RegisteredClaims: exp,
	}

	code, resp := send(http.MethodPost, partsPath, partBody(2), adminClaims)
	assert.Equal(t, http.StatusForbidden, code, "a user token: %s", resp)
	code, resp = send(http.MethodPost, partsPath, `{"complete":true,"scannedRepositories":["agent"]}`, scanTokenClaims)
	assert.Equal(t, http.StatusBadRequest, code, "results without the part fields: %s", resp)

	code, resp = send(http.MethodPost, partsPath, partBody(2), scanTokenClaims)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Contains(t, resp, `"status":"pending"`)
	assert.Contains(t, resp, `"partsReceived":1`)
	assert.Contains(t, resp, `"partsTotal":2`)
	code, resp = send(http.MethodGet, "/api/v1/orgs/acme-org/shadow-agents/scans/"+scan.ID.String(), "", adminClaims)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Contains(t, resp, `"partsReceived":1`, "the scan says how many parts it has")

	code, resp = send(http.MethodPost, partsPath, partBody(2), scanTokenClaims)
	require.Equal(t, http.StatusOK, code, "a repeat: %s", resp)
	assert.Contains(t, resp, `"status":"pending"`)

	code, resp = send(http.MethodPost, partsPath, partBody(1), scanTokenClaims)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Contains(t, resp, `"status":"succeeded"`)
	assert.Contains(t, resp, `"findingsCount":2`)
	assert.Contains(t, resp, `"partsReceived":2`)
	got, err := repo.GetScan(ctx, ouID, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	rows, _, err := repo.ListFindings(ctx, ouID, repositories.ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 2, "both parts' agents are kept")
}
