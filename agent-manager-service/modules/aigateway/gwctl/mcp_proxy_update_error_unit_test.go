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
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// An update refused because another update removed a plan it keeps is a 409 that says to reload,
// not a 500.
func TestWriteMCPProxyUpdateError_ConflictIs409WithReason(t *testing.T) {
	w := httptest.NewRecorder()
	err := fmt.Errorf("%w: subscription plan %q was removed from the MCP proxy while saving; reload it and save again",
		httpx.ErrConflict, "retired")

	writeMCPProxyUpdateError(w, slog.New(slog.NewTextHandler(io.Discard, nil)), "org1", "proxy1", err)

	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "reload it and save again")
}

func TestWriteMCPProxyUpdateError_UnknownIs500(t *testing.T) {
	w := httptest.NewRecorder()

	writeMCPProxyUpdateError(w, slog.New(slog.NewTextHandler(io.Discard, nil)), "org1", "proxy1", fmt.Errorf("boom"))

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// A save of an MCP proxy a gateway manages is refused as read only, not reported as a failure.
func TestWriteMCPProxyUpdateError_ReadOnlyIs403(t *testing.T) {
	w := httptest.NewRecorder()

	writeMCPProxyUpdateError(w, slog.New(slog.NewTextHandler(io.Discard, nil)), "org1", "proxy1", gwerr.ErrArtifactReadOnly)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "ARTIFACT_READ_ONLY")
}
