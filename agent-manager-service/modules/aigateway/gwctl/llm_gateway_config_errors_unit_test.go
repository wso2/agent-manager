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
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// Making a provider Models only while LLM proxies use its route is the caller's to fix: a 409
// with a code the console explains, not a 500.
func TestWriteGatewayConfigErrorExposureInUse(t *testing.T) {
	w := httptest.NewRecorder()
	err := fmt.Errorf("update: %w", gwerr.ErrLLMProviderExposureInUse)
	writeGatewayConfigError(w, context.Background(), "UpdateLLMProviderGatewayConfig", "org", "prov", err)

	assert.Equal(t, http.StatusConflict, w.Code)
	var body httpx.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "PROVIDER_ROUTE_IN_USE", body.Code)
	assert.Contains(t, body.Message, "used by LLM proxies")
}
