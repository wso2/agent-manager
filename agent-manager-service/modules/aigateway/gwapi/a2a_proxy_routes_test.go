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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwctl"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// capturingRouter keeps each registered handler by its pattern.
type capturingRouter struct{ handlers map[string]http.HandlerFunc }

func (c *capturingRouter) HandleFuncWithValidationAndAuthz(pattern string, _ string, h http.HandlerFunc) {
	c.handlers[pattern] = h
}

func (c *capturingRouter) HandleFuncWithValidationAndAllAuthz(pattern string, h http.HandlerFunc, _ ...string) {
	c.handlers[pattern] = h
}

func (c *capturingRouter) HandleFuncWithValidationAndAnyAuthz(pattern string, h http.HandlerFunc, _ ...string) {
	c.handlers[pattern] = h
}

func (c *capturingRouter) HandleFuncWithValidationAndPlatformAdminAuthz(pattern string, _ string, h http.HandlerFunc) {
	c.handlers[pattern] = h
}

func (c *capturingRouter) Track(_ string, _ map[string]any, h http.HandlerFunc) http.HandlerFunc {
	return h
}

// a2aCreateProbe answers the create; the other handlers are not called.
type a2aCreateProbe struct{ gwctl.A2AProxyController }

func (a2aCreateProbe) CreateA2AProxy(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusCreated)
}

// The create names no project in its query, but it lands in the default environment, so its record names that.
func TestA2AProxyCreateRecordsTheDefaultEnvironment(t *testing.T) {
	rr := &capturingRouter{handlers: map[string]http.HandlerFunc{}}
	registerA2AProxyRoutes(rr, a2aCreateProbe{})
	h := rr.handlers["POST /a2a-proxies"]
	require.NotNil(t, h)

	scope := &envScope{}
	req := httptest.NewRequest(http.MethodPost, "/a2a-proxies", nil)
	rec := httptest.NewRecorder()
	h(rec, req.WithContext(modkit.WithAuditScope(req.Context(), scope)))

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, gwmodels.DefaultEnvironmentName, scope.env)
}
