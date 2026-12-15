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

package thundersvc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSyncThunder is an in-memory Thunder admin API serving what the platform
// sync calls. It records every write request.
type fakeSyncThunder struct {
	mu        sync.Mutex
	seq       int
	resources []map[string]any            // id, name, handle, description, parent
	actions   map[string][]map[string]any // resource id -> actions
	roles     map[string]map[string]any   // id -> role, with "assignments"
	roleOrder []string
	apps      map[string]map[string]any // id -> application as GET returns it
	appOrder  []string
	writes    []string
	appPuts   map[string]map[string]any
	failOn    string // "METHOD /path" prefix answered with 500
}

const fakeRSID = "rs-amp"

func newFakeSyncThunder() *fakeSyncThunder {
	f := &fakeSyncThunder{
		actions: map[string][]map[string]any{},
		roles:   map[string]map[string]any{},
		apps:    map[string]map[string]any{},
		appPuts: map[string]map[string]any{},
	}
	f.resources = append(f.resources, map[string]any{"id": "res-amp", "name": "Agent Manager", "handle": "amp"})
	f.addResource("res-project", "project", "res-amp", "read")
	f.addRole("amp-role-admin", "Agent Manager Admin", []string{"amp:project:read"})
	for _, a := range syncApps {
		f.addApp(a.ID, a.ClientID, []string{"openid", "amp:project:read"})
	}
	return f
}

func (f *fakeSyncThunder) addResource(id, handle, parent string, actions ...string) {
	f.resources = append(f.resources, map[string]any{"id": id, "name": handle, "handle": handle, "parent": parent})
	for _, a := range actions {
		f.actions[id] = append(f.actions[id], map[string]any{"id": id + "-" + a, "name": a, "handle": a})
	}
}

func (f *fakeSyncThunder) addRole(id, name string, perms []string) {
	f.roles[id] = map[string]any{
		"id": id, "name": name, "description": name + " role", "ouId": syncDefaultOUID,
		"permissions": []any{map[string]any{"resourceServerId": fakeRSID, "permissions": toAny(perms)}},
		"assignments": []any{map[string]any{"id": "grp-admins", "type": "group"}},
	}
	f.roleOrder = append(f.roleOrder, id)
}

func (f *fakeSyncThunder) addApp(id, clientID string, scopes []string) {
	f.apps[id] = map[string]any{
		"id": id, "name": id, "description": "the " + id, "clientId": clientID, "ouId": syncDefaultOUID,
		"type": "browser", "themeId": "amp-console-theme", "layoutId": "layout-1", "authFlowId": "flow-1",
		"allowedUserTypes": []any{"Person"}, "logoUrl": "https://example.com/logo.png",
		"inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{
			"clientId": clientID, "redirectUris": []any{"https://console.example.com/callback"},
			"grantTypes": []any{"authorization_code", "refresh_token"}, "responseTypes": []any{"code"},
			"tokenEndpointAuthMethod": "none", "pkceRequired": true, "publicClient": true,
			"scopes": toAny(scopes),
			"token": map[string]any{"accessToken": map[string]any{"userConfig": map[string]any{
				"validityPeriod": float64(3600), "attributes": []any{"email"},
			}}},
		}}},
	}
	f.appOrder = append(f.appOrder, id)
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// complete adds everything the sync adds, so a run finds nothing to change.
func (f *fakeSyncThunder) complete() {
	f.addResource("res-shadow", "shadow-agent", "res-amp", "read", "manage", "publish")
	f.addResource("res-registry", "agent-registry", "res-amp", "read")
	f.addResource("res-audit", "audit", "res-amp", "read")
	f.addResource("res-events", "events", "res-amp", "read", "manage")
	f.addRole("amp-role-shadow-scan-client", syncScanRoleName, []string{syncScanClientScope})
	role := f.roles["amp-role-admin"]
	perms := role["permissions"].([]any)[0].(map[string]any)
	perms["permissions"] = append(perms["permissions"].([]any), toAny(syncScopes)...)
	for _, id := range f.appOrder {
		cfg := f.apps[id]["inboundAuthConfig"].([]any)[0].(map[string]any)["config"].(map[string]any)
		cfg["scopes"] = append(cfg["scopes"].([]any), toAny(syncScopes)...)
	}
	f.addApp("amp-shadow-scan-client", DefaultShadowScanClientID, []string{syncScanClientScope})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeSyncThunder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	if r.Method == http.MethodPost && path == "/oauth2/token" {
		writeJSON(w, http.StatusOK, map[string]any{"access_token": "tok", "expires_in": 3600})
		return
	}
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+path)
	}
	if f.failOn != "" && strings.HasPrefix(r.Method+" "+path, f.failOn) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "SSE-5000"})
		return
	}
	var body map[string]any
	if r.Body != nil && r.Method != http.MethodGet {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	f.seq++
	newID := fmt.Sprintf("new-%d", f.seq)

	switch {
	case path == "/resource-servers":
		writeJSON(w, http.StatusOK, map[string]any{"totalResults": 1, "resourceServers": []any{
			map[string]any{"id": fakeRSID, "name": "Agent Manager API", "identifier": "urn:wso2:amp"},
		}})
	case len(parts) == 3 && parts[2] == "resources" && r.Method == http.MethodGet:
		parent := r.URL.Query().Get("parentId")
		list := []any{}
		for _, res := range f.resources {
			p, _ := res["parent"].(string)
			if p == parent {
				list = append(list, res)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"totalResults": len(list), "resources": list})
	case len(parts) == 3 && parts[2] == "resources":
		body["id"] = newID
		f.resources = append(f.resources, body)
		writeJSON(w, http.StatusCreated, body)
	case len(parts) == 5 && parts[4] == "actions" && r.Method == http.MethodGet:
		list := f.actions[parts[3]]
		writeJSON(w, http.StatusOK, map[string]any{"totalResults": len(list), "actions": list})
	case len(parts) == 5 && parts[4] == "actions":
		body["id"] = newID
		f.actions[parts[3]] = append(f.actions[parts[3]], body)
		writeJSON(w, http.StatusCreated, body)
	case path == "/roles" && r.Method == http.MethodGet:
		list := []any{}
		for _, id := range f.roleOrder {
			role := f.roles[id]
			list = append(list, map[string]any{"id": role["id"], "name": role["name"], "ouId": role["ouId"]})
		}
		writeJSON(w, http.StatusOK, map[string]any{"totalResults": len(list), "roles": list})
	case path == "/roles":
		body["id"] = newID
		f.roles[newID] = body
		f.roleOrder = append(f.roleOrder, newID)
		writeJSON(w, http.StatusCreated, body)
	case len(parts) == 2 && parts[0] == "roles" && r.Method == http.MethodGet:
		role, ok := f.roles[parts[1]]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{})
			return
		}
		out := map[string]any{}
		for k, v := range role {
			if k != "assignments" {
				out[k] = v
			}
		}
		writeJSON(w, http.StatusOK, out)
	case len(parts) == 2 && parts[0] == "roles" && r.Method == http.MethodPut:
		role := f.roles[parts[1]]
		for _, k := range []string{"name", "description", "ouId", "permissions"} {
			role[k] = body[k]
		}
		writeJSON(w, http.StatusOK, role)
	case path == "/applications" && r.Method == http.MethodGet:
		list := []any{}
		for _, id := range f.appOrder {
			app := f.apps[id]
			clientID := app["clientId"]
			if clientID == nil {
				clientID = oauthConfigOf(app)["clientId"]
			}
			list = append(list, map[string]any{"id": app["id"], "name": app["name"], "clientId": clientID})
		}
		writeJSON(w, http.StatusOK, map[string]any{"totalResults": len(list), "count": len(list), "applications": list})
	case path == "/applications":
		body["id"] = newID
		f.apps[newID] = body
		f.appOrder = append(f.appOrder, newID)
		writeJSON(w, http.StatusCreated, body)
	case len(parts) == 2 && parts[0] == "applications" && r.Method == http.MethodGet:
		app, ok := f.apps[parts[1]]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{})
			return
		}
		writeJSON(w, http.StatusOK, app)
	case len(parts) == 2 && parts[0] == "applications" && r.Method == http.MethodPut:
		f.appPuts[parts[1]] = body
		stored := map[string]any{"id": parts[1]}
		for k, v := range body {
			stored[k] = v
		}
		f.apps[parts[1]] = stored
		writeJSON(w, http.StatusOK, stored)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"path": path})
	}
}

func runSync(t *testing.T, f *fakeSyncThunder, opts PlatformSyncOptions) ([]string, error) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s := NewPlatformSyncer(srv.URL, "amp-system-client", "system-secret", "", srv.URL+"/mcp")
	return s.Sync(context.Background(), opts)
}

func (f *fakeSyncThunder) handles(parent string) []string {
	var out []string
	for _, r := range f.resources {
		if p, _ := r["parent"].(string); p == parent {
			out = append(out, r["handle"].(string))
		}
	}
	return out
}

func (f *fakeSyncThunder) actionHandles(handle string) []string {
	var out []string
	for _, r := range f.resources {
		if r["handle"] == handle {
			for _, a := range f.actions[r["id"].(string)] {
				out = append(out, a["handle"].(string))
			}
		}
	}
	return out
}

func appScopes(app map[string]any) []string {
	var out []string
	for _, s := range oauthConfigOf(app)["scopes"].([]any) {
		out = append(out, s.(string))
	}
	return out
}

func rolePerms(role map[string]any) []string {
	var out []string
	for _, p := range role["permissions"].([]any) {
		for _, s := range p.(map[string]any)["permissions"].([]any) {
			out = append(out, s.(string))
		}
	}
	return out
}

func TestPlatformSync_NothingPresent_AddsEverything(t *testing.T) {
	f := newFakeSyncThunder()
	added, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
	require.NoError(t, err)
	assert.NotEmpty(t, added)

	assert.ElementsMatch(t, []string{"project", "shadow-agent", "agent-registry", "audit", "events"}, f.handles("res-amp"))
	assert.Equal(t, []string{"read", "manage", "publish"}, f.actionHandles("shadow-agent"))
	assert.Equal(t, []string{"read"}, f.actionHandles("agent-registry"))
	assert.Equal(t, []string{"read"}, f.actionHandles("audit"))
	assert.Equal(t, []string{"read", "manage"}, f.actionHandles("events"))

	admin := f.roles["amp-role-admin"]
	assert.Equal(t, append([]string{"amp:project:read"}, syncScopes...), rolePerms(admin))
	assert.Equal(t, "Agent Manager Admin", admin["name"])
	assert.Equal(t, syncDefaultOUID, admin["ouId"])
	assert.Len(t, admin["assignments"], 1, "a role update must keep the role's assignments")

	for _, a := range syncApps {
		assert.Equal(t, append([]string{"openid", "amp:project:read"}, syncScopes...), appScopes(f.apps[a.ID]), a.ID)
	}

	// The scan client is created as the bootstrap does, with the configured secret.
	scanID := f.appOrder[len(f.appOrder)-1]
	scan := f.apps[scanID]
	assert.Equal(t, syncScanClientName, scan["name"])
	assert.Equal(t, "m2m", scan["type"])
	assert.Equal(t, syncDefaultOUID, scan["ouId"])
	cfg := oauthConfigOf(scan)
	assert.Equal(t, DefaultShadowScanClientID, cfg["clientId"])
	assert.Equal(t, "scan-secret", cfg["clientSecret"])
	assert.Equal(t, []any{"client_credentials"}, cfg["grantTypes"])
	assert.Equal(t, "client_secret_basic", cfg["tokenEndpointAuthMethod"])
	assert.Equal(t, false, cfg["pkceRequired"])
	assert.Equal(t, false, cfg["publicClient"])
	assert.Equal(t, []any{syncScanClientScope}, cfg["scopes"])
	assert.Equal(t, map[string]any{"accessToken": map[string]any{"clientConfig": map[string]any{
		"validityPeriod": float64(3600), "attributes": []any{"ouId", "ouHandle"},
	}}}, cfg["token"])

	// Its role grants only publish, and is assigned to the scan client only.
	scanRole := f.roles[f.roleOrder[len(f.roleOrder)-1]]
	assert.Equal(t, syncScanRoleName, scanRole["name"])
	assert.Equal(t, []any{map[string]any{"resourceServerId": fakeRSID, "permissions": []any{syncScanClientScope}}}, scanRole["permissions"])
	assert.Equal(t, []any{map[string]any{"id": scanID, "type": "app"}}, scanRole["assignments"])

	for _, a := range added {
		assert.NotContains(t, a, "scan-secret")
	}
}

func TestPlatformSync_EverythingPresent_NoWrites(t *testing.T) {
	f := newFakeSyncThunder()
	f.complete()
	added, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
	require.NoError(t, err)
	assert.Empty(t, added)
	assert.Empty(t, f.writes)
}

func TestPlatformSync_SecondRun_NoWrites(t *testing.T) {
	f := newFakeSyncThunder()
	_, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
	require.NoError(t, err)
	f.writes = nil
	added, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
	require.NoError(t, err)
	assert.Empty(t, added)
	assert.Empty(t, f.writes)
}

func TestPlatformSync_PartlyPresent_AddsOnlyMissing(t *testing.T) {
	f := newFakeSyncThunder()
	f.addResource("res-shadow", "shadow-agent", "res-amp", "read") // manage and publish missing
	cfg := oauthConfigOf(f.apps["amp-console-client"])
	cfg["scopes"] = append(cfg["scopes"].([]any), toAny(syncScopes)...) // console already complete
	role := f.roles["amp-role-admin"]
	perms := role["permissions"].([]any)[0].(map[string]any)
	perms["permissions"] = append(perms["permissions"].([]any), "amp:shadow-agent:read")
	f.addApp("amp-shadow-scan-client", DefaultShadowScanClientID, []string{syncScanClientScope}) // role missing

	_, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
	require.NoError(t, err)

	want := []string{
		"POST /resource-servers/rs-amp/resources/res-shadow/actions",
		"POST /resource-servers/rs-amp/resources/res-shadow/actions",
		"POST /resource-servers/rs-amp/resources", // agent-registry
		"POST /resource-servers/rs-amp/resources/new-",
		"POST /resource-servers/rs-amp/resources", // audit
		"POST /resource-servers/rs-amp/resources/new-",
		"POST /resource-servers/rs-amp/resources", // events
		"POST /resource-servers/rs-amp/resources/new-",
		"POST /resource-servers/rs-amp/resources/new-",
		"PUT /roles/amp-role-admin",
	}
	for _, a := range syncApps {
		if a.ID != "amp-console-client" {
			want = append(want, "PUT /applications/"+a.ID)
		}
	}
	want = append(want, "POST /roles")
	require.Len(t, f.writes, len(want), "writes: %v", f.writes)
	for i := range want {
		assert.True(t, strings.HasPrefix(f.writes[i], want[i]), "write %d: got %q, want prefix %q", i, f.writes[i], want[i])
	}
	assert.Equal(t, []string{"read", "manage", "publish"}, f.actionHandles("shadow-agent"))
	assert.Equal(t, append([]string{"amp:project:read", "amp:shadow-agent:read"}, syncScopes[1:]...), rolePerms(f.roles["amp-role-admin"]))
	// The existing scan client gets its role, and is not changed.
	scanRole := f.roles[f.roleOrder[len(f.roleOrder)-1]]
	assert.Equal(t, []any{map[string]any{"id": "amp-shadow-scan-client", "type": "app"}}, scanRole["assignments"])
	assert.NotContains(t, f.appPuts, "amp-shadow-scan-client")
}

// An install upgraded from a build whose sync already added the Shadow Agent
// Discovery, Agent Registry and Audit permissions, but not Events: the sync
// adds the events resource, its actions and their scopes, and nothing else.
func TestPlatformSync_EventsMissing_AddsOnlyEvents(t *testing.T) {
	f := newFakeSyncThunder()
	var withoutEvents []string
	for _, s := range syncScopes {
		if !strings.HasPrefix(s, "amp:events:") {
			withoutEvents = append(withoutEvents, s)
		}
	}
	f.addResource("res-shadow", "shadow-agent", "res-amp", "read", "manage", "publish")
	f.addResource("res-registry", "agent-registry", "res-amp", "read")
	f.addResource("res-audit", "audit", "res-amp", "read")
	f.addRole("amp-role-shadow-scan-client", syncScanRoleName, []string{syncScanClientScope})
	perms := f.roles["amp-role-admin"]["permissions"].([]any)[0].(map[string]any)
	perms["permissions"] = append(perms["permissions"].([]any), toAny(withoutEvents)...)
	for _, id := range f.appOrder {
		cfg := oauthConfigOf(f.apps[id])
		cfg["scopes"] = append(cfg["scopes"].([]any), toAny(withoutEvents)...)
	}
	f.addApp("amp-shadow-scan-client", DefaultShadowScanClientID, []string{syncScanClientScope})

	added, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
	require.NoError(t, err)

	events := []string{"amp:events:read", "amp:events:manage"}
	assert.Equal(t, []string{"read", "manage"}, f.actionHandles("events"))
	assert.Equal(t, append(append([]string{"amp:project:read"}, withoutEvents...), events...),
		rolePerms(f.roles["amp-role-admin"]))
	for _, a := range syncApps {
		assert.Equal(t, append(append([]string{"openid", "amp:project:read"}, withoutEvents...), events...),
			appScopes(f.apps[a.ID]), a.ID)
	}
	assert.NotContains(t, f.appPuts, "amp-shadow-scan-client")
	// The events resource, its two actions, the Admin role and each application.
	assert.Len(t, f.writes, 3+1+len(syncApps), "writes: %v", f.writes)
	assert.Len(t, added, 3+1+len(syncApps), "added: %v", added)
}

// An install upgraded from a build without the org audit trail: the sync adds
// the audit resource, its read action, amp:audit:read on the Admin role and in
// every application's scopes (as a fresh install's bootstrap does), and
// nothing else.
func TestPlatformSync_AuditMissing_AddsOnlyAudit(t *testing.T) {
	f := newFakeSyncThunder()
	const auditScope = "amp:audit:read"
	var withoutAudit []string
	for _, s := range syncScopes {
		if s != auditScope {
			withoutAudit = append(withoutAudit, s)
		}
	}
	f.addResource("res-shadow", "shadow-agent", "res-amp", "read", "manage", "publish")
	f.addResource("res-registry", "agent-registry", "res-amp", "read")
	f.addResource("res-events", "events", "res-amp", "read", "manage")
	f.addRole("amp-role-shadow-scan-client", syncScanRoleName, []string{syncScanClientScope})
	perms := f.roles["amp-role-admin"]["permissions"].([]any)[0].(map[string]any)
	perms["permissions"] = append(perms["permissions"].([]any), toAny(withoutAudit)...)
	for _, id := range f.appOrder {
		cfg := oauthConfigOf(f.apps[id])
		cfg["scopes"] = append(cfg["scopes"].([]any), toAny(withoutAudit)...)
	}
	f.addApp("amp-shadow-scan-client", DefaultShadowScanClientID, []string{syncScanClientScope})

	added, err := runSync(t, f, PlatformSyncOptions{ScanClientSecret: "scan-secret"})
	require.NoError(t, err)

	assert.Equal(t, []string{"read"}, f.actionHandles("audit"))
	assert.Equal(t, append(append([]string{"amp:project:read"}, withoutAudit...), auditScope),
		rolePerms(f.roles["amp-role-admin"]))
	for _, a := range syncApps {
		assert.Equal(t, append(append([]string{"openid", "amp:project:read"}, withoutAudit...), auditScope),
			appScopes(f.apps[a.ID]), a.ID)
	}
	// The scan client only publishes; it never gets the audit scope.
	assert.NotContains(t, f.appPuts, "amp-shadow-scan-client")
	// The audit resource, its action, the Admin role and each application.
	assert.Len(t, f.writes, 2+1+len(syncApps), "writes: %v", f.writes)
	assert.Len(t, added, 2+1+len(syncApps), "added: %v", added)
}

func TestPlatformSync_ScanSecretMissing_SkipsScanClient(t *testing.T) {
	f := newFakeSyncThunder()
	added, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true})
	require.NoError(t, err)
	assert.NotEmpty(t, added)
	for _, w := range f.writes {
		assert.NotEqual(t, "POST /applications", w)
		assert.NotEqual(t, "POST /roles", w)
	}
	assert.Len(t, f.roleOrder, 1)
	assert.Len(t, f.appOrder, len(syncApps))
	assert.Equal(t, []string{"read", "manage", "publish"}, f.actionHandles("shadow-agent"))
	assert.Equal(t, append([]string{"openid", "amp:project:read"}, syncScopes...), appScopes(f.apps["amp-api-client"]))
}

func TestPlatformSync_ScanSecretMissing_ExistingClientGetsItsRole(t *testing.T) {
	f := newFakeSyncThunder()
	f.complete()
	delete(f.roles, f.roleOrder[len(f.roleOrder)-1]) // the scan client's role
	f.roleOrder = f.roleOrder[:len(f.roleOrder)-1]

	added, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true})
	require.NoError(t, err)
	assert.Equal(t, []string{"POST /roles"}, f.writes, "the role needs no secret; the client is not changed")
	assert.Len(t, added, 1)
	scanRole := f.roles[f.roleOrder[len(f.roleOrder)-1]]
	assert.Equal(t, []any{map[string]any{"id": "amp-shadow-scan-client", "type": "app"}}, scanRole["assignments"])
}

func TestPlatformSync_APIError_ReturnsError(t *testing.T) {
	for _, failOn := range []string{"POST /resource-servers/", "PUT /roles/", "PUT /applications/", "POST /applications", "POST /roles"} {
		t.Run(failOn, func(t *testing.T) {
			f := newFakeSyncThunder()
			f.failOn = failOn
			_, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "500")
		})
	}
}

func TestPlatformSync_WaitsForThunder(t *testing.T) {
	syncTokenRetryInterval = 0
	t.Cleanup(func() { syncTokenRetryInterval = 5 * time.Second })
	f := newFakeSyncThunder()
	f.complete()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			if calls++; calls < 3 {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{})
				return
			}
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	added, err := NewPlatformSyncer(srv.URL, "c", "s", "", "").Sync(context.Background(), PlatformSyncOptions{ScanClientSecret: "x"})
	require.NoError(t, err)
	assert.Empty(t, added)
	assert.Equal(t, 3, calls)
}

func TestPlatformSync_TokenRefused_FailsAtOnce(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				writeJSON(w, status, map[string]any{"error": "invalid_client"})
			}))
			t.Cleanup(srv.Close)
			_, err := NewPlatformSyncer(srv.URL, "c", "s", "", "").Sync(context.Background(), PlatformSyncOptions{})
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrThunderSyncNotRetryable)
			assert.Contains(t, err.Error(), strconv.Itoa(status))
			assert.Equal(t, 1, calls, "a refusal is not retried")
		})
	}
}

func TestPlatformSync_ThunderNotReady_GivesUpAfterTheWait(t *testing.T) {
	syncTokenRetryInterval = 10 * time.Millisecond
	t.Cleanup(func() { syncTokenRetryInterval = 5 * time.Second })
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{})
	}))
	t.Cleanup(srv.Close)
	_, err := NewPlatformSyncer(srv.URL, "c", "s", "", "").Sync(context.Background(),
		PlatformSyncOptions{TokenWait: 100 * time.Millisecond})
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrThunderSyncNotRetryable, "a Thunder that is not up yet is worth a retry")
	assert.Greater(t, calls, 1)
}

func TestPlatformSync_AdminAPIRefused_NotRetryable(t *testing.T) {
	f := newFakeSyncThunder()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/roles/") {
			writeJSON(w, http.StatusForbidden, map[string]any{"code": "AUTH-4030"})
			return
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	_, err := NewPlatformSyncer(srv.URL, "c", "s", "", "").Sync(context.Background(), PlatformSyncOptions{})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrThunderSyncNotRetryable)
}

func TestPlatformSync_APIServerError_Retryable(t *testing.T) {
	f := newFakeSyncThunder()
	f.failOn = "PUT /roles/"
	_, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true})
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrThunderSyncNotRetryable)
}

func TestPlatformSync_ResourceServerMissing_ChangesNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			writeJSON(w, http.StatusOK, map[string]any{"access_token": "tok", "expires_in": 3600})
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("unexpected write %s %s", r.Method, r.URL.Path)
		}
		writeJSON(w, http.StatusOK, map[string]any{"totalResults": 0, "resourceServers": []any{}})
	}))
	t.Cleanup(srv.Close)
	added, err := NewPlatformSyncer(srv.URL, "c", "s", "", "").Sync(context.Background(), PlatformSyncOptions{})
	require.NoError(t, err, "a Thunder without the Agent Manager resource server must not fail the upgrade")
	assert.Empty(t, added)
}

func TestPlatformSync_AMPResourceMissing_ChangesNothing(t *testing.T) {
	f := newFakeSyncThunder()
	f.resources = nil
	added, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true, ScanClientSecret: "scan-secret"})
	require.NoError(t, err)
	assert.Empty(t, added)
	assert.Empty(t, f.writes)
}

func TestPlatformSync_AppUpdate_KeepsEveryOtherField(t *testing.T) {
	f := newFakeSyncThunder()
	before := map[string]map[string]any{}
	for _, a := range syncApps {
		raw, err := json.Marshal(f.apps[a.ID])
		require.NoError(t, err)
		var copyOf map[string]any
		require.NoError(t, json.Unmarshal(raw, &copyOf))
		before[a.ID] = copyOf
	}
	_, err := runSync(t, f, PlatformSyncOptions{ShadowAgentsEnabled: true})
	require.NoError(t, err)

	for _, a := range syncApps {
		put, ok := f.appPuts[a.ID]
		require.True(t, ok, a.ID)
		got := oauthConfigOf(put)
		assert.Equal(t, append([]string{"openid", "amp:project:read"}, syncScopes...), appScopes(put))
		assert.NotContains(t, got, "clientSecret", "a PUT without a secret keeps the stored one")
		// Apart from the scopes and the id (sent in the URL), the PUT body is the GET body.
		want := before[a.ID]
		delete(want, "id")
		oauthConfigOf(want)["scopes"] = got["scopes"]
		assert.Equal(t, want, put, a.ID)
	}
}

// While SHADOW_AGENTS_ENABLED is off, the sync adds the Events resource and its
// scopes as usual, and nothing of Shadow Agent Discovery or the Agent Registry:
// no resource, no scope on the Admin role or an application, no scan client
// and no scan client role, even with the scan client's secret.
func TestPlatformSync_ShadowAgentsOff_AddsOnlyTheRest(t *testing.T) {
	f := newFakeSyncThunder()
	added, err := runSync(t, f, PlatformSyncOptions{ScanClientSecret: "scan-secret"})
	require.NoError(t, err)
	assert.NotEmpty(t, added)

	events := []string{"amp:events:read", "amp:events:manage"}
	assert.ElementsMatch(t, []string{"project", "events"}, f.handles("res-amp"))
	assert.Equal(t, []string{"read", "manage"}, f.actionHandles("events"))
	assert.Equal(t, append([]string{"amp:project:read"}, events...), rolePerms(f.roles["amp-role-admin"]))
	for _, a := range syncApps {
		assert.Equal(t, append([]string{"openid", "amp:project:read"}, events...), appScopes(f.apps[a.ID]), a.ID)
	}
	for _, w := range f.writes {
		assert.NotEqual(t, "POST /applications", w)
		assert.NotEqual(t, "POST /roles", w)
	}
	assert.Len(t, f.roleOrder, 1)
	assert.Len(t, f.appOrder, len(syncApps))
	for _, a := range added {
		assert.NotContains(t, a, "shadow")
		assert.NotContains(t, a, "agent-registry")
	}
}

// Turning the switch off later removes nothing: what an earlier run added stays,
// and a run that finds the rest present makes no write call.
func TestPlatformSync_ShadowAgentsOff_KeepsWhatExists(t *testing.T) {
	f := newFakeSyncThunder()
	f.complete()
	added, err := runSync(t, f, PlatformSyncOptions{ScanClientSecret: "scan-secret"})
	require.NoError(t, err)
	assert.Empty(t, added)
	assert.Empty(t, f.writes)
	assert.Equal(t, []string{"read", "manage", "publish"}, f.actionHandles("shadow-agent"))
	assert.Equal(t, append([]string{"amp:project:read"}, syncScopes...), rolePerms(f.roles["amp-role-admin"]))
}
