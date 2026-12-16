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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
)

// A saved change the gateway has not applied is its own response: it says so and never repeats the internal error.
func TestWriteIssuerErrorNotApplied(t *testing.T) {
	err := fmt.Errorf("%w (retry by redeploying the proxy): %w", gwerr.ErrMCPProxyIssuerNotApplied, errors.New("dial tcp 10.0.0.1: refused"))
	rec := httptest.NewRecorder()
	writeIssuerError(rec, httptest.NewRequest(http.MethodPost, "/", nil), "create MCP proxy issuer", err)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, gwerr.ErrCodeMCPProxyIssuerNotApplied)
	assert.Contains(t, body, "was saved")
	assert.Contains(t, body, "Redeploy the MCP proxy")
	assert.NotContains(t, body, "10.0.0.1")
	assert.NotContains(t, body, "refused")
}

// A saved change whose response could not be built tells the client to read the issuer, not to repeat the request.
func TestWriteIssuerErrorSaved(t *testing.T) {
	err := fmt.Errorf("%w (read the issuer instead of repeating the request): %w", gwerr.ErrMCPProxyIssuerSaved, errors.New("lookup 10.0.0.2: refused"))
	rec := httptest.NewRecorder()
	writeIssuerError(rec, httptest.NewRequest(http.MethodPut, "/", nil), "update MCP proxy issuer", err)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, gwerr.ErrCodeMCPProxyIssuerSaved)
	assert.Contains(t, body, "Read the issuer")
	assert.NotContains(t, body, "10.0.0.2")
}
