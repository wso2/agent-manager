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

package controllers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const identitySpec = `"identity":{"source":"trusted_idp","issuer":"https://idp.example.com/","claims":[{"claim":"sub","value":"6db"}]}`

func agentWithStoredIdentity() *models.AgentResponse {
	a := agentModel("agent")
	a.Identity = &models.AgentIdentity{
		Source: models.AgentIdentitySourceTrustedIdP, Issuer: "https://old.example.com",
		Claims: []models.AgentIdentityClaim{{Claim: "oid", Value: "1"}},
	}
	return a
}

func TestAgentDocument_RendersIdentity(t *testing.T) {
	doc := agentDocument(agentWithStoredIdentity())
	require.NotNil(t, doc.Spec.Identity.Get())
	assert.Equal(t, "trusted_idp", doc.Spec.Identity.Get().Source)
	assert.Equal(t, "https://old.example.com", doc.Spec.Identity.Get().Issuer)
	assert.Equal(t, "oid", doc.Spec.Identity.Get().Claims[0].Claim)

	assert.False(t, agentDocument(agentModel("plain")).Spec.Identity.IsSet(), "no identity, no field")
	list := agentList([]*models.AgentResponse{agentWithStoredIdentity()}, 20, 0, 1)
	require.NotNil(t, list.List[0].Spec.Identity.Get(), "list responses carry it too")
}

func TestAgentCreateFromDocument_MapsIdentity(t *testing.T) {
	_, req, err := agentCreateFromDocument([]byte(agentDoc("agent", `{"displayName":"A","provisioning":{"type":"external"},"agentType":{"type":"external-agent-api"},`+identitySpec+`}`)))
	require.NoError(t, err)
	require.NotNil(t, req.Identity.Get())
	assert.Equal(t, "https://idp.example.com/", req.Identity.Get().Issuer)

	_, req, err = agentCreateFromDocument([]byte(agentDoc("agent", `{"displayName":"A","provisioning":{"type":"external"},"agentType":{"type":"external-agent-api"}}`)))
	require.NoError(t, err)
	assert.False(t, req.Identity.IsSet())

	_, req, err = agentCreateFromDocument([]byte(agentDoc("agent", `{"displayName":"A","provisioning":{"type":"external"},"agentType":{"type":"external-agent-api"},"identity":null}`)))
	require.NoError(t, err)
	assert.True(t, req.Identity.IsSet())
	assert.Nil(t, req.Identity.Get())
}

func TestAgentUpdateFromDocument_Identity(t *testing.T) {
	t.Run("absent keeps the stored identity", func(t *testing.T) {
		_, identity, err := agentUpdateFromDocument([]byte(agentDoc("agent", `{"displayName":"x"}`)), agentWithStoredIdentity())
		require.NoError(t, err)
		assert.False(t, identity.Set, "the row is left untouched")
	})
	t.Run("null removes it", func(t *testing.T) {
		_, identity, err := agentUpdateFromDocument([]byte(agentDoc("agent", `{"displayName":"x","identity":null}`)), agentWithStoredIdentity())
		require.NoError(t, err)
		assert.True(t, identity.Set)
		assert.Nil(t, identity.Identity)
	})
	t.Run("a new one replaces it", func(t *testing.T) {
		_, identity, err := agentUpdateFromDocument([]byte(agentDoc("agent", `{"displayName":"x",`+identitySpec+`}`)), agentWithStoredIdentity())
		require.NoError(t, err)
		assert.True(t, identity.Set)
		require.NotNil(t, identity.Identity)
		assert.Equal(t, "https://idp.example.com/", identity.Identity.Issuer)
	})
	t.Run("a changed source is refused", func(t *testing.T) {
		_, _, err := agentUpdateFromDocument([]byte(agentDoc("agent",
			`{"displayName":"x","identity":{"source":"acp_managed","issuer":"https://idp.example.com/","claims":[{"claim":"sub","value":"6db"}]}}`)),
			agentWithStoredIdentity())
		require.ErrorIs(t, err, errDocument)
		assert.Contains(t, err.Error(), "spec.identity.source cannot be changed")
	})
}

// The 409 for an agent whose identity comes from a trusted IdP names no issuer.
func TestHandleCommonErrors_ExternalIdentityReasonNamesNoIssuer(t *testing.T) {
	w := httptest.NewRecorder()
	HandleCommonErrors(w, utils.ErrAgentAccessDecidedByIdP, "fallback")
	assert.Equal(t, http.StatusConflict, w.Code)
	body := decodeError(t, w)
	assert.NotEmpty(t, body.Reason)
	assert.NotContains(t, body.Reason, "https://")
	assert.NotContains(t, body.Message, "https://")
}
