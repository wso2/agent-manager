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

package gwctl_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func modelDoc(handle string, gateways []string) map[string]any {
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "Model",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Model " + handle,
			"version":     "v1.0",
			"modelName":   handle,
			"targets":     []map[string]any{{"provider": "no-such-provider", "model": "gpt-4o-mini"}},
			"gateways":    gateways,
		},
	}
}

func modelEndpointDoc(handle string, gateways []string) map[string]any {
	spec := map[string]any{"displayName": "Endpoint " + handle, "version": "v1.0", "context": "/" + handle + "/v1"}
	if gateways != nil {
		spec["gateways"] = gateways
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "ModelEndpoint",
		"metadata":   map[string]any{"name": handle},
		"spec":       spec,
	}
}

// A Model's and a model endpoint's spec.gateways name gateways by handle, as a provider's do: a UUID, an unknown
// handle and a handle listed twice are refused with 400 before anything is stored.
func TestModelRoutesGatewayHandleRefusals(t *testing.T) {
	a := newRouteAPI(t)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)

	for _, tc := range []struct {
		name     string
		gateways []string
		contains string
	}{
		{"a UUID", []string{gw.UUID.String()}, "not its UUID"},
		{"an unknown handle", []string{"no-such-gateway"}, `gateway "no-such-gateway" not found`},
		{"a handle listed twice", []string{gw.Name, gw.Name}, "listed more than once"},
	} {
		t.Run("model: "+tc.name, func(t *testing.T) {
			handle := unique("model")
			rec := a.do(http.MethodPost, "/models", modelDoc(handle, tc.gateways))
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Contains(t, errorMessage(t, rec), tc.contains)
			rec = a.do(http.MethodGet, "/models/"+handle, nil)
			require.Equal(t, http.StatusNotFound, rec.Code, "a refused create stores nothing: %s", rec.Body.String())
		})
		t.Run("endpoint: "+tc.name, func(t *testing.T) {
			handle := unique("ep")
			rec := a.do(http.MethodPost, "/model-endpoints", modelEndpointDoc(handle, tc.gateways))
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Contains(t, errorMessage(t, rec), tc.contains)
			rec = a.do(http.MethodGet, "/model-endpoints/"+handle, nil)
			require.Equal(t, http.StatusNotFound, rec.Code, "a refused create stores nothing: %s", rec.Body.String())
		})
	}
}

// A model endpoint placed by gateway handle reads the handle back, so a GET, edit and PUT round trip is stable.
func TestModelRoutesEndpointGatewaysReadBackHandles(t *testing.T) {
	a := newRouteAPI(t)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	handle := unique("ep")

	created := expectInto[gwspec.ModelEndpointDocument](t,
		a.do(http.MethodPost, "/model-endpoints", modelEndpointDoc(handle, []string{gw.Name})), http.StatusCreated)
	require.Equal(t, []string{gw.Name}, created.Spec.Gateways)

	got := expectInto[gwspec.ModelEndpointDocument](t, a.do(http.MethodGet, "/model-endpoints/"+handle, nil), http.StatusOK)
	require.Equal(t, []string{gw.Name}, got.Spec.Gateways)

	// The document read back goes straight back in.
	updated := expectInto[gwspec.ModelEndpointDocument](t,
		a.do(http.MethodPut, "/model-endpoints/"+handle, modelEndpointDoc(handle, got.Spec.Gateways)), http.StatusOK)
	require.Equal(t, []string{gw.Name}, updated.Spec.Gateways)
}
