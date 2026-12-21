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
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/acp/modules/observability"
	"github.com/wso2/agent-manager/acp/modules/observability/controller"
	"github.com/wso2/agent-manager/acp/modules/observability/obsproto"
)

const planeRoute = "/api/v2/observability/plane"

// planeBody connects a plane named after o.
func planeBody(o obsOrg) map[string]any {
	return map[string]any{"apiVersion": obsAPIVersion, "kind": "ObservabilityPlane", "spec": map[string]string{
		"name": "plane of " + o.handle, "otlpEndpoint": "https://otel." + o.handle + ".example.com",
		"gatewayOtlpEndpoint": "https://gateway-otel." + o.handle + ".example.com:4319", "controllerUrl": "https://traces." + o.handle + ".example.com",
	}}
}

// runPlane runs a connected plane's observability-controller channel with credential: it keeps its organization list in
// dir and signs keys with signer for those organizations only.
func (w obsWorld) runPlane(t *testing.T, credential, dir string, signer *controller.Signer) *controller.Orgs {
	t.Helper()
	orgs, err := controller.LoadOrgs(filepath.Join(dir, "plane-orgs.json"), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	w.connect(t, credential, "q-0", func(c *controller.Channel) {
		c.HandleCopy(obsproto.PartOrgs, orgs)
		c.HandleNow(obsproto.KindPlaneOrgs, orgs.Changed)
		controller.NewKeySigner(c, signer, slog.New(slog.DiscardHandler)).ServeOnly(orgs).Register()
	})
	return orgs
}

// setupOf is what GET /observability/setup tells o, each value as text.
func (w obsWorld) setupOf(t *testing.T, o obsOrg) map[string]string {
	t.Helper()
	code, body := w.call(t, o.limited, http.MethodGet, "/api/v2/observability/setup", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	var setup map[string]any
	require.NoError(t, json.Unmarshal(body, &setup))
	text := make(map[string]string, len(setup))
	for k, v := range setup {
		text[k] = fmt.Sprint(v)
	}
	return text
}

// TestObservabilityWithNoSharedPlane: with otlp_endpoint and controller_url unset the module is on and healthy with no
// shared plane: the setup says none, span keys get one clear answer and the shared plane's credential opens nothing.
// An admin connects the organization's own plane from the API; once it opens its channel it serves that organization,
// and only it, and the module's health still shows no shared plane.
func TestObservabilityWithNoSharedPlane(t *testing.T) {
	t.Setenv("MODULE_OBSERVABILITY_OTLP_ENDPOINT", "")
	t.Setenv("MODULE_OBSERVABILITY_CONTROLLER_URL", "")
	w := newObsWorld(t)
	ctx := context.Background()
	w = w.restart(observability.Name)
	w.withAgents(t)

	h, err := w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "ok", h.Status, h.Reasons)
	assert.Contains(t, h.Detail["channel"], "no shared plane")
	assert.Equal(t, map[string]string{"plane": "none"}, w.setupOf(t, w.a))
	spanKey := "/api/v2/observability/agents/" + obsAgent + "/span-key?project=" + obsProject
	code, body := w.call(t, w.a.full, http.MethodPost, spanKey, nil)
	assert.Equal(t, http.StatusConflict, code, string(body))
	assert.Contains(t, string(body), "Observability plane page")
	assert.Equal(t, http.StatusUnauthorized, w.channelStatus(t, "Bearer "+w.credential(t)), "the shared plane's credential")

	admin := w.as(w.a, "acp:"+observability.PlaneManage)
	code, _ = w.call(t, w.a.limited, http.MethodGet, planeRoute, nil)
	assert.Equal(t, http.StatusForbidden, code, "without the plane permission")
	code, _ = w.call(t, admin, http.MethodGet, planeRoute, nil)
	assert.Equal(t, http.StatusNotFound, code)
	code, body = w.call(t, admin, http.MethodPost, planeRoute, planeBody(w.a))
	require.Equal(t, http.StatusCreated, code, string(body))
	var made struct {
		Plane struct {
			Metadata struct {
				UID string `json:"uid"`
			} `json:"metadata"`
			Status struct {
				Serving bool `json:"serving"`
			} `json:"status"`
		} `json:"plane"`
		Credential string `json:"credential"`
	}
	require.NoError(t, json.Unmarshal(body, &made))
	require.NotEmpty(t, made.Credential)
	assert.False(t, made.Plane.Status.Serving)
	assert.Equal(t, map[string]string{"plane": "none"}, w.setupOf(t, w.a), "nothing moves before the plane opens")

	signer, err := controller.LoadSigner(filepath.Join(t.TempDir(), "signing-key.pem"), newObsPlane(t).db)
	require.NoError(t, err)
	orgs := w.runPlane(t, made.Credential, t.TempDir(), signer)
	eventually(t, "the plane serving its organization", func() bool { return w.setupOf(t, w.a)["plane"] == "own" })
	assert.Equal(t, map[string]string{
		"plane": "own", "otlpEndpoint": "https://otel." + w.a.handle + ".example.com",
		"gatewayOtlpEndpoint": "https://gateway-otel." + w.a.handle + ".example.com:4319", "controllerUrl": "https://traces." + w.a.handle + ".example.com",
	}, w.setupOf(t, w.a))
	assert.Equal(t, map[string]string{"plane": "none"}, w.setupOf(t, w.b), "another organization still has none")
	eventually(t, "the plane told of its organization", func() bool { return orgs.Serves(w.a.id) })
	assert.False(t, orgs.Serves(w.b.id))

	code, body = w.call(t, w.a.full, http.MethodPost, spanKey, nil)
	require.Equal(t, http.StatusOK, code, string(body))
	var key struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &key))
	assert.True(t, verifiesAt(t, signer, key.Token), "the organization's own plane signed its span key")
	code, _ = w.call(t, w.b.full, http.MethodPost, spanKey, nil)
	assert.Equal(t, http.StatusConflict, code, "another organization's span key")

	eventually(t, "the plane shown as connected", func() bool {
		_, body := w.call(t, admin, http.MethodGet, planeRoute, nil)
		return strings.Contains(string(body), `"connected":true`)
	})
	h, err = w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "ok", h.Status)
	assert.Contains(t, h.Detail["channel"], "no shared plane", "a connected plane's health is on its page, not the module's")

	records := w.audit.outcomes("observability:plane:connect")
	require.Len(t, records, 1)
	raw, err := json.Marshal(records[0])
	require.NoError(t, err)
	assert.NotContains(t, string(raw), made.Credential, "the audit record holds the credential")
	assert.Equal(t, http.StatusCreated, records[0].StatusCode)
	assert.NotContains(t, w.logs.String(), made.Credential)
}

// TestObservabilityPlaneSharing: another organization joins a plane with a join code and leaves it, each move at once,
// and its gateway keys and span keys follow; the owner can't disconnect a plane others are on. No record or log holds
// the credential or the code.
func TestObservabilityPlaneSharing(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	scope := "acp:" + observability.PlaneManage
	owner, member := w.as(w.a, scope), w.as(w.b, scope)

	code, body := w.call(t, owner, http.MethodPost, planeRoute, planeBody(w.a))
	require.Equal(t, http.StatusCreated, code, string(body))
	var made struct {
		Credential string `json:"credential"`
	}
	require.NoError(t, json.Unmarshal(body, &made))
	code, _ = w.call(t, owner, http.MethodPost, planeRoute+"/join-codes", nil)
	assert.Equal(t, http.StatusConflict, code, "no join code before the plane opens")
	signer, err := controller.LoadSigner(filepath.Join(t.TempDir(), "signing-key.pem"), newObsPlane(t).db)
	require.NoError(t, err)
	orgs := w.runPlane(t, made.Credential, t.TempDir(), signer)
	eventually(t, "the plane serving its organization", func() bool { return w.setupOf(t, w.a)["plane"] == "own" })
	assert.Equal(t, "shared", w.setupOf(t, w.b)["plane"])

	code, body = w.call(t, owner, http.MethodPost, planeRoute+"/join-codes", nil)
	require.Equal(t, http.StatusCreated, code, string(body))
	var joinCode struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(body, &joinCode))
	code, body = w.call(t, member, http.MethodPost, planeRoute+"/join", map[string]string{"code": joinCode.Code})
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Equal(t, "own", w.setupOf(t, w.b)["plane"], "the join moves the organization at once")
	eventually(t, "the plane told of its new organization", func() bool { return orgs.Serves(w.b.id) })
	spanKey := "/api/v2/observability/agents/" + obsAgent + "/span-key?project=" + obsProject
	code, body = w.call(t, w.b.full, http.MethodPost, spanKey, nil)
	require.Equal(t, http.StatusOK, code, string(body))
	var key struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &key))
	assert.True(t, verifiesAt(t, signer, key.Token), "the joined plane signed the member's span key")
	code, _ = w.call(t, member, http.MethodPost, planeRoute+"/join", map[string]string{"code": joinCode.Code})
	assert.Equal(t, http.StatusBadRequest, code, "a used code")

	code, _ = w.call(t, owner, http.MethodDelete, planeRoute, nil)
	assert.Equal(t, http.StatusConflict, code, "the owner can't disconnect a plane another organization is on")
	code, _ = w.call(t, member, http.MethodPost, planeRoute+"/credential", nil)
	assert.Equal(t, http.StatusForbidden, code, "a member can't make the plane's credential")
	code, body = w.call(t, member, http.MethodDelete, planeRoute, nil)
	require.Equal(t, http.StatusNoContent, code, string(body))
	assert.Equal(t, "shared", w.setupOf(t, w.b)["plane"], "leaving moves the organization back at once")
	eventually(t, "the plane told the organization left", func() bool { return !orgs.Serves(w.b.id) })
	code, body = w.call(t, owner, http.MethodDelete, planeRoute, nil)
	require.Equal(t, http.StatusNoContent, code, string(body))
	assert.Equal(t, "shared", w.setupOf(t, w.a)["plane"])
	assert.Equal(t, http.StatusUnauthorized, w.channelStatus(t, "Bearer "+made.Credential), "a disconnected plane's credential")

	for _, action := range []string{"connect", "make_join_code", "join", "disconnect"} {
		records := w.audit.outcomes("observability:plane:" + action)
		require.NotEmpty(t, records, action)
		for _, r := range records {
			raw, err := json.Marshal(r)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), made.Credential, action)
			assert.NotContains(t, string(raw), joinCode.Code, action)
		}
	}
	assert.NotContains(t, w.logs.String(), made.Credential)
	assert.NotContains(t, w.logs.String(), joinCode.Code)
}
