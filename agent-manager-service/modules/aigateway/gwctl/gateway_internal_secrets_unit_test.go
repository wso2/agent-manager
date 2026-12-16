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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// secretsFixture is a gateway that takes secrets by reference, authenticated by token, with the deployments
// syncDeployments reports.
type secretArtifacts struct{}

func (secretArtifacts) GatewayArtifact(ref gwmodels.ArtifactRef) (string, string, bool) {
	return ref.Kind, ref.ArtifactUUID.String(), true
}

type secretsFixture struct {
	controller *gatewayInternalController
	token      string
}

func newSecretsFixture(t *testing.T, syncDeployments func() ([]gwmodels.GatewaySyncRow, error)) secretsFixture {
	t.Helper()
	ouID, gatewayID := "ou-1", uuid.New()
	gateway := &gwmodels.Gateway{
		UUID: gatewayID, OUID: ouID,
		Properties: map[string]interface{}{gwmodels.SecretDeliveryProperty: gwmodels.SecretDeliveryReference},
	}
	var issued *gwmodels.GatewayToken
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:         func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		CountActiveTokensFunc: func(string) (int, error) { return 0, nil },
		CreateTokenFunc: func(token *gwmodels.GatewayToken) error {
			issued = token
			return nil
		},
		GetActiveTokenByPrefixFunc: func(context.Context, string) (*gwmodels.GatewayToken, error) {
			return issued, nil
		},
	}
	secrets := gwtest.NewSecrets()
	require.NoError(t, secrets.Put(context.Background(), ouID, "agents/test/auth", "test-credential"))
	gatewayRepo.WithContextFunc = func(context.Context) gwrepo.GatewayRepository { return gatewayRepo }
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		ListContentForGatewayFunc: func(_ context.Context, org, gw string, ids []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error) {
			require.Equal(t, ouID, org)
			require.Equal(t, gatewayID.String(), gw)
			require.Len(t, ids, 1)
			return []gwmodels.GatewayDeploymentContent{{DeploymentID: ids[0], ArtifactRef: gwmodels.ArtifactRef{Kind: gwmodels.KindAgent, OUID: org}, Content: []byte("spec: {auth: {secretRef: agents/test/auth}}")}}, nil
		},
		ListForGatewaySyncFunc: func(context.Context, string, string) ([]gwmodels.GatewaySyncRow, error) {
			return syncDeployments()
		},
	}
	gatewayService := gwsvc.NewPlatformGatewayService(gatewayRepo)
	token, err := gatewayService.RotateToken(gatewayID.String(), ouID)
	require.NoError(t, err)
	return secretsFixture{
		controller: &gatewayInternalController{
			gatewayService: gatewayService,
			gatewayInternalService: gwsvc.NewGatewayInternalAPIService(
				nil, nil, nil, deploymentRepo, nil, gatewayRepo, nil, secrets, secretArtifacts{},
			),
		},
		token: token.Token,
	}
}

func noDeployments() ([]gwmodels.GatewaySyncRow, error) { return []gwmodels.GatewaySyncRow{}, nil }

func failingDeployments() ([]gwmodels.GatewaySyncRow, error) {
	return nil, errors.New("database unavailable")
}

func (f secretsFixture) list(token, query string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/secrets"+query, nil)
	if token != "" {
		request.Header.Set("api-key", token)
	}
	recorder := httptest.NewRecorder()
	f.controller.GetSecrets(recorder, request)
	return recorder
}

func (f secretsFixture) value(token, handle string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/secrets/"+handle+"/value", nil)
	request.SetPathValue("handle", handle)
	if token != "" {
		request.Header.Set("api-key", token)
	}
	recorder := httptest.NewRecorder()
	f.controller.GetSecretValue(recorder, request)
	return recorder
}

func TestGetSecretsListsTheGatewaysSecretsUncached(t *testing.T) {
	f := newSecretsFixture(t, func() ([]gwmodels.GatewaySyncRow, error) {
		return []gwmodels.GatewaySyncRow{{DeploymentID: uuid.NewString(), State: gwmodels.GatewaySyncStateDeployed}}, nil
	})
	for _, query := range []string{"", "?includeValues=false", "?includeValues=true"} {
		recorder := f.list(f.token, query)

		require.Equal(t, http.StatusOK, recorder.Code, query)
		assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
		assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
		var body gatewaySecretList
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
		require.Len(t, body.List, 1)
		assert.Equal(t, 1, body.Count)
		if query == "?includeValues=true" {
			require.NotNil(t, body.List[0].Value)
			assert.Equal(t, "test-credential", *body.List[0].Value)
		} else {
			assert.NotContains(t, recorder.Body.String(), `"value"`)
			assert.NotContains(t, recorder.Body.String(), "test-credential")
		}
		value := f.value(f.token, body.List[0].Handle)
		require.Equal(t, http.StatusOK, value.Code)
		assert.Equal(t, "no-store", value.Header().Get("Cache-Control"))
		assert.JSONEq(t, `{"value":"test-credential"}`, value.Body.String())
	}
}

func TestGetSecretsFailsWhenTheSecretsCannotBeListed(t *testing.T) {
	f := newSecretsFixture(t, failingDeployments)

	recorder := f.list(f.token, "?includeValues=true")

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "database unavailable")
}

func TestGetSecretValueOfAnUnknownHandleIsNotFound(t *testing.T) {
	f := newSecretsFixture(t, noDeployments)

	recorder := f.value(f.token, "acp-unknown")

	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Empty(t, recorder.Header().Get("Cache-Control"))
}

func TestGetSecretValueFailsWhenTheSecretCannotBeRead(t *testing.T) {
	f := newSecretsFixture(t, failingDeployments)

	recorder := f.value(f.token, "acp-unknown")

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "database unavailable")
}

func TestSecretEndpointsNeedTheGatewaysToken(t *testing.T) {
	f := newSecretsFixture(t, noDeployments)

	assert.Equal(t, http.StatusUnauthorized, f.list("", "").Code)
	assert.Equal(t, http.StatusUnauthorized, f.value("", "acp-unknown").Code)
	assert.Equal(t, http.StatusUnauthorized, f.value(uuid.NewString()+"-wrong", "acp-unknown").Code)
}

func TestSplitSecretHandle(t *testing.T) {
	for _, tc := range []struct{ handle, id, version string }{
		{"acp-d302bd762d87ed3036664559-55ef9a791ff9413a", "acp-d302bd762d87ed3036664559", "55ef9a791ff9413a"},
		// Not a handle: kept whole, so the scrubber sees all of it.
		{"A1b2C3d4E5f6G7h8I9j0-K1l2M3n4O5p6Q7r8S9t0", "A1b2C3d4E5f6G7h8I9j0-K1l2M3n4O5p6Q7r8S9t0", ""},
		{"acp-D302BD762D87ED3036664559-55EF9A791FF9413A", "acp-D302BD762D87ED3036664559-55EF9A791FF9413A", ""},
		{"acp-d302bd762d87ed3036664559-55ef9a791ff9413a-x", "acp-d302bd762d87ed3036664559-55ef9a791ff9413a-x", ""},
		{"nodash", "nodash", ""},
	} {
		id, version := splitSecretHandle(tc.handle)
		if id != tc.id || version != tc.version {
			t.Errorf("splitSecretHandle(%q) = %q, %q; want %q, %q", tc.handle, id, version, tc.id, tc.version)
		}
	}
}
