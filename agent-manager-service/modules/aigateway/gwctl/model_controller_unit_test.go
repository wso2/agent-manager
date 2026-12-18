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

package gwctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// modelGatewayController is the Model controller over the organization's gateways by name, with the deploy
// permission when canDeploy.
func modelGatewayController(gateways map[string]*gwmodels.Gateway, canDeploy bool) *modelController {
	byID := map[string]*gwmodels.Gateway{}
	for _, g := range gateways {
		byID[g.UUID.String()] = g
	}
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, _ string) (*gwmodels.Gateway, error) {
			if g, ok := gateways[name]; ok {
				return g, nil
			}
			return nil, gwerr.ErrGatewayNotFound
		},
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) { return byID[id], nil },
	}
	perms := gwsvc.NewPermissions()
	perms.Use(func(_ context.Context, perm string) bool { return canDeploy && perm == "model_gateway:deploy" })
	return &modelController{gatewayRepo: repo, permissions: perms}
}

func namedGateway(name string) *gwmodels.Gateway {
	return &gwmodels.Gateway{UUID: uuid.New(), Name: name}
}

// A PUT names gateways by handle; the controller turns them into ids, and only a change of placement needs the
// deploy permission.
func TestModelRoutesResolveGatewayHandles(t *testing.T) {
	dev, prod := namedGateway("dev"), namedGateway("prod")
	gateways := map[string]*gwmodels.Gateway{"dev": dev, "prod": prod}
	ctx := modkit.WithOrgID(context.Background(), "org")

	t.Run("an omitted list leaves the placement alone", func(t *testing.T) {
		rec := httptest.NewRecorder()
		got, ok := modelGatewayController(gateways, false).gateways(rec, ctx, "op", nil, []string{"dev"})
		require.True(t, ok)
		assert.Nil(t, got)
	})

	t.Run("an empty list undeploys everywhere", func(t *testing.T) {
		rec := httptest.NewRecorder()
		got, ok := modelGatewayController(gateways, true).gateways(rec, ctx, "op", []string{}, []string{"dev"})
		require.True(t, ok)
		require.NotNil(t, got)
		assert.Empty(t, *got)
	})

	t.Run("handles become ids", func(t *testing.T) {
		rec := httptest.NewRecorder()
		got, ok := modelGatewayController(gateways, true).gateways(rec, ctx, "op", []string{"prod", "dev"}, nil)
		require.True(t, ok)
		assert.Equal(t, []string{prod.UUID.String(), dev.UUID.String()}, *got)
	})

	t.Run("the same placement needs no deploy permission, and changes no placement", func(t *testing.T) {
		rec := httptest.NewRecorder()
		got, ok := modelGatewayController(gateways, false).gateways(rec, ctx, "op", []string{"dev"}, []string{"dev"})
		require.True(t, ok)
		assert.Nil(t, got, "an echoed list from a caller who can't deploy is dropped, so it can't put back a moved placement")
	})

	t.Run("the same placement from a caller who can deploy is kept", func(t *testing.T) {
		rec := httptest.NewRecorder()
		got, ok := modelGatewayController(gateways, true).gateways(rec, ctx, "op", []string{"dev"}, []string{"dev"})
		require.True(t, ok)
		assert.Equal(t, []string{dev.UUID.String()}, *got)
	})

	t.Run("another placement does", func(t *testing.T) {
		rec := httptest.NewRecorder()
		_, ok := modelGatewayController(gateways, false).gateways(rec, ctx, "op", []string{"dev", "prod"}, []string{"dev"})
		require.False(t, ok)
		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Contains(t, rec.Body.String(), "model_gateway:deploy")
	})

	for name, handles := range map[string][]string{
		"an unknown handle": {"staging"},
		"a UUID":            {dev.UUID.String()},
		"an empty handle":   {" "},
		"a handle twice":    {"dev", "dev"},
	} {
		t.Run(name+" is refused", func(t *testing.T) {
			rec := httptest.NewRecorder()
			_, ok := modelGatewayController(gateways, true).gateways(rec, ctx, "op", handles, nil)
			require.False(t, ok)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), httpx.ErrCodeValidation)
		})
	}
}

func TestWriteModelGatewayError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not found", gwerr.ErrModelNotFound, http.StatusNotFound, "MODEL_NOT_FOUND"},
		{"endpoint not found", gwerr.ErrModelEndpointNotFound, http.StatusNotFound, "MODEL_ENDPOINT_NOT_FOUND"},
		{"built-in endpoint", gwerr.ErrModelEndpointReserved, http.StatusBadRequest, "MODEL_ENDPOINT_BUILT_IN"},
		{"built-in endpoint not pushed yet", gwerr.ErrModelEndpointNotImported, http.StatusConflict, "MODEL_ENDPOINT_NOT_IMPORTED"},
		{"provider or endpoint missing on the gateway", fmt.Errorf("%w: providers p", gwerr.ErrModelNotOnGateway), http.StatusConflict, "PREREQUISITE_NOT_DEPLOYED"},
		{"provider route closed", fmt.Errorf("%w: providers p", gwerr.ErrModelProviderRouteClosed), http.StatusConflict, "PROVIDER_ROUTE_CLOSED"},
		{"a second gateway in an environment", fmt.Errorf("%w: fixed", httpx.ErrConflict), http.StatusConflict, "GATEWAY_PLACEMENT"},
		{"a bad request", fmt.Errorf("%w: x", httpx.ErrInvalidInput), http.StatusBadRequest, httpx.ErrCodeValidation},
		{"an unknown gateway", fmt.Errorf("%w: g", gwerr.ErrGatewayNotFound), http.StatusBadRequest, httpx.ErrCodeValidation},
		{"an endpoint that would stop serving a Model", &gwerr.EndpointModelsError{
			Err: gwerr.ErrModelEndpointUnservable, Models: []gwerr.EndpointModel{{Model: "gpt", Reason: "r"}},
		}, http.StatusConflict, "MODEL_ENDPOINT_UNSERVABLE"},
		{"an endpoint Models are deployed with", &gwerr.EndpointModelsError{
			Err: gwerr.ErrModelEndpointInUse, Models: []gwerr.EndpointModel{{Model: "gpt"}},
		}, http.StatusConflict, "MODEL_ENDPOINT_IN_USE"},
		{"agents bound to the Model", &gwerr.BoundAgentsError{
			Err: gwerr.ErrModelInUse, Uses: []gwerr.BoundAgentUse{{AgentName: "a"}},
		}, http.StatusConflict, "MODEL_IN_USE"},
		{"agents bound through the endpoint", &gwerr.BoundAgentsError{
			Err: gwerr.ErrModelEndpointInUse, Uses: []gwerr.BoundAgentUse{{AgentName: "a"}},
		}, http.StatusConflict, "MODEL_ENDPOINT_IN_USE"},
		{"an agent's key", fmt.Errorf("%w: agent-chat", gwerr.ErrModelKeyAgentManaged), http.StatusConflict, "AGENT_MANAGED_KEY"},
		{"a key on an endpoint that checks none", gwerr.ErrEndpointKeyUncheckable, http.StatusConflict, "ENDPOINT_KEY_UNCHECKABLE"},
		{"a context taken on the gateway", fmt.Errorf("%w: /chat", gwerr.ErrContextInUse), http.StatusConflict, "CONTEXT_IN_USE"},
		{"an unknown key", gwerr.ErrAPIKeyNotFound, http.StatusNotFound, "API_KEY_NOT_FOUND"},
		{"a gateway's own artifact", gwerr.ErrArtifactReadOnly, http.StatusForbidden, "ARTIFACT_READ_ONLY"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeModelGatewayError(rec, context.Background(), "op", tc.err)
			assert.Equal(t, tc.status, rec.Code)
			assert.Contains(t, rec.Body.String(), `"code":"`+tc.code+`"`)
		})
	}

	rec := httptest.NewRecorder()
	writeModelGatewayError(rec, context.Background(), "op", errors.New("boom"))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), "boom", "an unexpected error is not shown")
}

// A refusal for providers or an endpoint missing on a gateway carries them and the gateway as additionalData, so a
// client can say what to deploy where; its message is unchanged.
func TestPrerequisiteRefusalNamesWhatToDeploy(t *testing.T) {
	rec := httptest.NewRecorder()
	writeModelGatewayError(rec, context.Background(), "op",
		&gwerr.PrerequisiteError{Providers: []string{"openai-backup", "openai-main"}, Gateway: "default"})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.JSONEq(t, `{
		"message": "the gateway lacks something the model needs: providers openai-backup, openai-main are not deployed on gateway default; deploy them first",
		"code": "PREREQUISITE_NOT_DEPLOYED",
		"additionalData": {"gateway": "default", "providers": ["openai-backup", "openai-main"]}
	}`, rec.Body.String())

	rec = httptest.NewRecorder()
	writeModelGatewayError(rec, context.Background(), "op",
		&gwerr.PrerequisiteError{Endpoints: []string{"partners"}, Gateway: "edge"})
	assert.Contains(t, rec.Body.String(), `"additionalData":{"endpoints":["partners"],"gateway":"edge"}`)
}

// A PUT that saved but could not deploy to or remove from some gateways says which, by name.
func TestPlacementWarningsNameTheGateways(t *testing.T) {
	dev := namedGateway("dev")
	c := modelGatewayController(map[string]*gwmodels.Gateway{"dev": dev}, true)
	missing := uuid.NewString()

	got := placementWarnings(c, &gwsvc.PlacementOutcome{Results: []gwsvc.PlacementResult{
		{GatewayID: dev.UUID.String(), Placed: true},
		{GatewayID: dev.UUID.String(), Err: errors.New("provider missing")},
		{GatewayID: missing, Removed: true, Err: errors.New("timeout")},
	}})

	assert.Equal(t, []string{
		"failed to deploy to gateway dev: provider missing",
		"failed to remove from gateway " + missing + ": timeout",
	}, got)
	assert.Empty(t, placementWarnings(c, nil))
}

// Policies cross the API unchanged both ways, and none is nil on the way in.
func TestGatewayPoliciesRoundTrip(t *testing.T) {
	assert.Nil(t, toGatewayPolicies(nil))
	cond := "request.path == '/chat'"
	in := []apiv1.GatewayPolicy{{Name: "token-limit", Version: "v1", Params: map[string]interface{}{"max": float64(10)}, ExecutionCondition: &cond}}
	out := toGatewayPolicies(in)
	require.Len(t, out, 1)
	assert.Equal(t, "token-limit", out[0].Name)
	assert.Equal(t, in, fromGatewayPolicies(out))
	assert.Empty(t, fromGatewayPolicies(nil))
}
