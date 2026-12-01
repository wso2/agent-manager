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
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestHandleCommonErrorsEnvironmentHasNoGatewayIs409WithItsCode(t *testing.T) {
	w := httptest.NewRecorder()

	HandleCommonErrors(w, fmt.Errorf("%w: environment dev has no ingress gateway", utils.ErrEnvironmentHasNoGateway), "fallback")

	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"ENVIRONMENT_HAS_NO_GATEWAY"`)
	assert.Contains(t, w.Body.String(), "environment dev has no ingress gateway")
}
