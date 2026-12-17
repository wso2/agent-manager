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
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// The agentId setting an identity provider is saved with comes back on create and on read, over HTTP, as the
// console sends it.
func TestCoreIdentityProviderAgentIDRoundTrip(t *testing.T) {
	w := newIdentityProviderWorld(t)
	idp := newDCRServer(t)
	const idps = "/api/v1/identity-providers"
	spec := map[string]any{
		"displayName": "Agent IdP", "type": "custom", "tokenEndpoint": idp.URL + "/token",
		"issuer":  "https://idp.example.com",
		"agentId": map[string]any{"enabled": true, "claims": []string{"tid", "oid"}},
		"provisioning": map[string]any{
			"registrationEndpoint": idp.URL + "/register",
			"auth":                 map[string]any{"method": "api_key", "scheme": "Bearer", "apiKey": "platform-key"},
		},
	}

	created := decodeAs[apiv1.IdentityProviderDocument](t, mustCall(t, w.admin, http.StatusCreated, http.MethodPost, idps, identityProviderDoc("agents", spec)))
	require.NotNil(t, created.Spec.AgentId, "the create response carries agentId")
	assert.True(t, created.Spec.AgentId.Enabled)
	assert.Equal(t, []string{"oid", "tid"}, created.Spec.AgentId.Claims)

	read := decodeAs[apiv1.IdentityProviderDocument](t, mustCall(t, w.admin, http.StatusOK, http.MethodGet, idps+"/agents", nil))
	require.NotNil(t, read.Spec.AgentId, "a read carries agentId")
	assert.Equal(t, []string{"oid", "tid"}, read.Spec.AgentId.Claims)
}
