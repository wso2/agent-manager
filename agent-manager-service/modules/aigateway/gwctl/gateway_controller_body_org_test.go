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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

const (
	bodyOrgTestCallerOUID = "aaaaaaaa-1111-1111-1111-11111111111a"
	bodyOrgTestOtherOUID  = "22222222-2222-2222-2222-222222222222"
)

var bodyOrgCases = []struct {
	name          string
	orgID         string
	wantForbidden bool
}{
	{name: "absent"},
	{name: "the caller's own org", orgID: bodyOrgTestCallerOUID},
	{name: "the caller's own org in upper case", orgID: strings.ToUpper(bodyOrgTestCallerOUID)},
	{name: "another org", orgID: bodyOrgTestOtherOUID, wantForbidden: true},
}

// withBodyOrg closes a JSON object body, adding orgId when one is given.
func withBodyOrg(fields, orgID string) string {
	if orgID == "" {
		return "{" + fields + "}"
	}
	if fields != "" {
		fields += ","
	}
	return "{" + fields + `"orgId":"` + orgID + `"}`
}

func bodyOrgTestRequest(method, target, body string) (*http.Request, context.Context) {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	ctx := modkit.WithOrgID(middleware.WithResolvedOrg(req.Context(), middleware.ResolvedOrg{OUID: bodyOrgTestCallerOUID}), bodyOrgTestCallerOUID)
	ctx, _ = audit.NewRequestScope(ctx)
	return req.WithContext(ctx), ctx
}

// assertBodyOrgDenied checks the refusal and the details the route's record
// carries, which name the org the body asked for.
func assertBodyOrgDenied(t *testing.T, w *httptest.ResponseRecorder, ctx context.Context, requestedOrg string) {
	t.Helper()
	assert.Equal(t, http.StatusForbidden, w.Code, "response body: %s", w.Body.String())
	denial := audit.BuildEvent(ctx, "ai-gateway:gateways.create")
	assert.Equal(t, "body-org-mismatch", denial.Details["reason"])
	assert.Equal(t, requestedOrg, denial.Details["requestedOrgId"])
}

// bodyOrgTestGatewayUUID is the gateway the rotation names; the token routes resolve a UUID by UUID.
const bodyOrgTestGatewayUUID = "0b8f3f5e-6a51-4c1e-9d7e-2f4a8c6b1d3e"

func TestRotateGatewayToken_BodyOrgID(t *testing.T) {
	for _, tt := range bodyOrgCases {
		t.Run(tt.name, func(t *testing.T) {
			// At the two-token limit the rotation stops with a conflict right
			// after finding the caller's gateway.
			gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
				GetByUUIDFunc: func(_ string) (*gwmodels.Gateway, error) {
					return &gwmodels.Gateway{OUID: bodyOrgTestCallerOUID}, nil
				},
				CountActiveTokensFunc: func(_ string) (int, error) { return 2, nil },
			}
			ctrl := NewGatewayController(gwsvc.NewPlatformGatewayService(gatewayRepo), nil, nil)

			req, recorder := bodyOrgTestRequest(http.MethodPost, "/gateways/"+bodyOrgTestGatewayUUID+"/tokens", withBodyOrg("", tt.orgID))
			req.SetPathValue("gatewayID", bodyOrgTestGatewayUUID)
			w := httptest.NewRecorder()
			ctrl.RotateGatewayToken(w, req)

			if tt.wantForbidden {
				assertBodyOrgDenied(t, w, recorder, tt.orgID)
				assert.Empty(t, gatewayRepo.GetByUUIDCalls(), "no gateway may be looked up")
				return
			}
			assert.Equal(t, http.StatusConflict, w.Code, "response body: %s", w.Body.String())
		})
	}
}
