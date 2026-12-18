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

package gwapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwkey"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const gatewayTestOU = "01900000-0000-7000-8000-0000000000a1"

type auditCapture struct {
	mu     sync.Mutex
	events []audit.Event
}

func (c *auditCapture) Record(_ context.Context, e audit.Event) { c.add(e) }
func (c *auditCapture) RecordSync(_ context.Context, e audit.Event) error {
	c.add(e)
	return nil
}
func (c *auditCapture) Close(context.Context) error { return nil }

func (c *auditCapture) add(e audit.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func (c *auditCapture) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = nil
}

// named returns the record that names the resource the handler acted on.
func (c *auditCapture) named() (audit.Event, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.events {
		if e.ResourceID != "" {
			return e, true
		}
	}
	return audit.Event{}, false
}

// gatewayFixture serves the gateway routes through the real RouteRegistrar and a real
// service over a fake repository holding one managed and one self-hosted gateway.
type gatewayFixture struct {
	mux         *http.ServeMux
	audits      *auditCapture
	managed     *gwmodels.Gateway
	selfHosted  *gwmodels.Gateway
	token       *gwmodels.GatewayToken
	gatewayKeys *fakeGatewayKeys
	mutations   []string
}

func newGatewayFixture(t *testing.T) *gatewayFixture {
	t.Helper()
	f := &gatewayFixture{audits: &auditCapture{}}
	f.managed = &gwmodels.Gateway{UUID: uuid.New(), OUID: gatewayTestOU, Name: "dev-managed", Hosting: gwmodels.GatewayHostingManaged}
	f.selfHosted = &gwmodels.Gateway{UUID: uuid.New(), OUID: gatewayTestOU, Name: "dev-edge", Hosting: gwmodels.GatewayHostingSelfHosted}
	f.token = &gwmodels.GatewayToken{UUID: uuid.New(), GatewayUUID: f.selfHosted.UUID, Status: "active"}
	byUUID := map[string]*gwmodels.Gateway{f.managed.UUID.String(): f.managed, f.selfHosted.UUID.String(): f.selfHosted}
	mutated := func(op string) { f.mutations = append(f.mutations, op) }

	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			if gw, ok := byUUID[id]; ok {
				return gw, nil
			}
			return nil, gwerr.ErrGatewayNotFound
		},
		GetByNameAndOrgIDFunc: func(name, _ string) (*gwmodels.Gateway, error) {
			for _, gw := range byUUID {
				if gw.Name == name {
					return gw, nil
				}
			}
			return nil, gwerr.ErrGatewayNotFound
		},
		GetEnvironmentMappingsByGatewayIDFunc: func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			return []gwmodels.GatewayEnvironmentMapping{}, nil
		},
		GetEnvironmentMappingsByGatewayIDsFunc: func([]string) (map[string][]gwmodels.GatewayEnvironmentMapping, error) {
			return map[string][]gwmodels.GatewayEnvironmentMapping{}, nil
		},
		CountWithFiltersFunc: func(gwrepo.GatewayFilterOptions) (int64, error) { return 1, nil },
		ListWithFiltersFunc: func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{f.selfHosted}, nil
		},
		GetActiveTokensByGatewayUUIDFunc: func(string) ([]*gwmodels.GatewayToken, error) {
			return []*gwmodels.GatewayToken{f.token}, nil
		},
		GetTokenByUUIDFunc:        func(string) (*gwmodels.GatewayToken, error) { return f.token, nil },
		CountActiveTokensFunc:     func(string) (int, error) { return 0, nil },
		HasGatewayDeploymentsFunc: func(string, string) (bool, error) { return false, nil },
		TransactionFunc: func(fn func(tx *gorm.DB) error) error {
			mutated("transaction")
			return fn(nil)
		},
		CreateTxFunc: func(_ *gorm.DB, gw *gwmodels.Gateway) error {
			mutated("create")
			byUUID[gw.UUID.String()] = gw
			return nil
		},
		UpdateGatewayFunc: func(*gwmodels.Gateway) error { mutated("update"); return nil },
		DeleteFunc:        func(string, string) error { mutated("delete"); return nil },
		CreateTokenFunc:   func(*gwmodels.GatewayToken) error { mutated("create-token"); return nil },
		RevokeTokenFunc:   func(string) error { mutated("revoke-token"); return nil },
	}
	repo.WithTxFunc = func(*gorm.DB) gwrepo.GatewayRepository { return repo }
	repo.AcquireGatewayLockFunc = func(*gorm.DB, string) error { return nil }
	repo.AcquireEnvironmentLockFunc = func(*gorm.DB, string) error { return nil }
	repo.EnvironmentMappingExistsFunc = func(string, string) (bool, error) { return false, nil }
	repo.CreateEnvironmentMappingTxFunc = func(*gorm.DB, *gwmodels.GatewayEnvironmentMapping) error {
		mutated("map-environment")
		return nil
	}

	ocClient := &gwtest.Core{
		GetEnvironmentFunc: func(context.Context, string, string) (*modkit.Environment, error) {
			return &modkit.Environment{ID: uuid.NewString(), Name: gwmodels.DefaultEnvironmentName}, nil
		},
	}
	ctrl := gwctl.NewGatewayController(gwsvc.NewPlatformGatewayService(repo), ocClient, nil)
	f.mux = http.NewServeMux()
	f.gatewayKeys = &fakeGatewayKeys{f: f}
	RegisterGatewayRoutes(coreRouter{middleware.NewRouteRegistrar(f.mux, nil, f.audits)}, ctrl,
		gwctl.NewGatewayKeyController(f.gatewayKeys))
	return f
}

// fakeGatewayKeys is a gateway key service holding one key, "key-1", of the self-hosted gateway. It records the
// fixture's mutations as each cancel of deleted gateways' keys finds them.
type fakeGatewayKeys struct {
	f              *gatewayFixture
	cancelsDeleted [][]string
}

func (k *fakeGatewayKeys) Make(_ context.Context, orgID, _ string) (gwkey.Made, error) {
	if orgID != gatewayTestOU {
		return gwkey.Made{}, gwerr.ErrGatewayNotFound
	}
	return gwkey.Made{ID: "key-2", Key: "header.claims.signature", CreatedAt: time.Now()}, nil
}

func (k *fakeGatewayKeys) List(context.Context, string, string) ([]gwkey.Key, error) {
	return []gwkey.Key{{ID: "key-1", OrgID: gatewayTestOU, GatewayID: "gw", CreatedAt: time.Now()}}, nil
}

func (k *fakeGatewayKeys) Cancel(_ context.Context, _, _, keyID string) error {
	if keyID != "key-1" {
		return gwkey.ErrKeyNotFound
	}
	return nil
}

func (k *fakeGatewayKeys) CancelDeleted(context.Context) error {
	k.cancelsDeleted = append(k.cancelsDeleted, append([]string(nil), k.f.mutations...))
	return nil
}

func (f *gatewayFixture) call(method, path, body string, perm rbac.Permission) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/gateways"+path, strings.NewReader(body))
	req = req.WithContext(jwtassertion.ContextWithTokenClaimsAndScope(req.Context(), &jwtassertion.TokenClaims{
		Sub: "user-a", OuId: gatewayTestOU, OuHandle: "acme", Scope: perm.Scope(),
	}))
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func TestGatewayRoutes_SelfHostedGatewaySucceeds(t *testing.T) {
	f := newGatewayFixture(t)
	id := f.selfHosted.UUID.String()
	tokenPath := "/" + id + "/tokens"

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		perm   rbac.Permission
		want   int
		named  bool
	}{
		{"list", http.MethodGet, "", "", gwperm.Read, http.StatusOK, false},
		{"create", http.MethodPost, "", edgeDoc, gwperm.Create, http.StatusCreated, true},
		{"get", http.MethodGet, "/" + id, "", gwperm.Read, http.StatusOK, false},
		{"update", http.MethodPut, "/" + id, gatewayDoc("dev-edge", `{"displayName":"Edge","description":"edge site"}`), gwperm.Update, http.StatusOK, true},
		{"list tokens", http.MethodGet, tokenPath, "", gwperm.TokenManage, http.StatusOK, false},
		{"rotate token", http.MethodPost, tokenPath, "", gwperm.TokenManage, http.StatusCreated, true},
		{"revoke token", http.MethodDelete, tokenPath + "/" + f.token.UUID.String(), "", gwperm.TokenManage, http.StatusNoContent, true},
		{"list gateway keys", http.MethodGet, "/" + id + "/gateway-keys", "", gwperm.TokenManage, http.StatusOK, false},
		{"make gateway key", http.MethodPost, "/" + id + "/gateway-keys", "", gwperm.TokenManage, http.StatusCreated, true},
		{"cancel gateway key", http.MethodDelete, "/" + id + "/gateway-keys/key-1", "", gwperm.TokenManage, http.StatusNoContent, true},
		{"delete", http.MethodDelete, "/" + id, "", gwperm.Delete, http.StatusNoContent, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.audits.reset()

			rec := f.call(tt.method, tt.path, tt.body, tt.perm)

			require.Equal(t, tt.want, rec.Code, "body: %s", rec.Body.String())
			if !tt.named {
				return
			}
			event, ok := f.audits.named()
			require.True(t, ok, "the route's record must name the gateway")
			assert.Equal(t, gatewayTestOU, event.OUID)
			if tt.method != http.MethodPost || tt.path != "" {
				assert.Equal(t, id, event.ResourceID)
			} else {
				assert.NotEmpty(t, event.ResourceID)
			}
		})
	}
}

func TestGatewayRoutes_GatewayKeys(t *testing.T) {
	f := newGatewayFixture(t)
	path := "/" + f.selfHosted.UUID.String() + "/gateway-keys"

	rec := f.call(http.MethodPost, path, "", gwperm.TokenManage)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"key":"header.claims.signature"`, "a made key is shown once")

	rec = f.call(http.MethodGet, path, "", gwperm.TokenManage)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"id":"key-1"`)
	assert.NotContains(t, rec.Body.String(), `"key"`, "a listed key is never shown")

	rec = f.call(http.MethodDelete, path+"/key-9", "", gwperm.TokenManage)
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	rec = f.call(http.MethodPost, path, "", gwperm.Read)
	assert.Equal(t, http.StatusForbidden, rec.Code, "making a key needs token_manage")

	// No other path serves the keys.
	old := "/" + f.selfHosted.UUID.String() + "/span-keys"
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, old}, {http.MethodPost, old}, {http.MethodDelete, old + "/key-1"},
	} {
		rec = f.call(call.method, call.path, "", gwperm.TokenManage)
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s %s", call.method, call.path)
	}

	rec = f.call(http.MethodDelete, "/"+f.selfHosted.UUID.String(), "", gwperm.Delete)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, [][]string{{"delete"}}, f.gatewayKeys.cancelsDeleted,
		"deleting a gateway queues its keys' cancel once, after it is deleted")
}

func TestGatewayRoutes_CreateReturnsNoToken(t *testing.T) {
	f := newGatewayFixture(t)

	rec := f.call(http.MethodPost, "", edgeDoc, gwperm.Create)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), `"token"`)
	assert.Contains(t, rec.Body.String(), `"SELF_HOSTED"`)
}

// A managed gateway is readable and its tokens can be managed, but it cannot be changed or removed.
func TestGatewayRoutes_ManagedGatewayIsReadOnly(t *testing.T) {
	f := newGatewayFixture(t)
	id := f.managed.UUID.String()

	rec := f.call(http.MethodGet, "/"+id, "", gwperm.Read)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"MANAGED"`)

	for name, tt := range map[string]struct {
		method, body string
		perm         rbac.Permission
	}{
		"update": {http.MethodPut, gatewayDoc("dev-managed", `{"displayName":"Hijacked"}`), gwperm.Update},
		"delete": {http.MethodDelete, "", gwperm.Delete},
	} {
		rec := f.call(tt.method, "/"+id, tt.body, tt.perm)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s: %s", name, rec.Body.String())
	}
	assert.Empty(t, f.mutations, "a managed gateway is never mutated")
	assert.Equal(t, "", f.managed.DisplayName)

	rec = f.call(http.MethodGet, "/"+id+"/tokens", "", gwperm.TokenManage)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestGatewayRoutes_CreateRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"placeholder endpoint", gatewayDoc("edge", `{"displayName":"Edge","endpoint":"pending://awaiting-connection"}`)},
		{"missing name", gatewayDoc("", `{"displayName":"Edge","endpoint":"https://edge.example.com"}`)},
		{"managed", gatewayDoc("edge", `{"displayName":"Edge","hosting":"MANAGED","endpoint":"https://edge.example.com"}`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newGatewayFixture(t)

			rec := f.call(http.MethodPost, "", tt.body, gwperm.Create)

			assert.Equal(t, http.StatusBadRequest, rec.Code, "body: %s", rec.Body.String())
			assert.Empty(t, f.mutations)
		})
	}
}

// gatewayDoc builds a Gateway document body with the given name and raw spec.
func gatewayDoc(name, rawSpec string) string {
	return `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Gateway","metadata":{"name":"` + name + `"},"spec":` + rawSpec + `}`
}

var edgeDoc = gatewayDoc("edge", `{"displayName":"Edge","endpoint":"https://edge.example.com"}`)
