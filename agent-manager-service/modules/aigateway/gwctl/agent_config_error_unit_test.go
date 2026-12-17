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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func TestWriteAgentConfigErrorConflict(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	conflict := fmt.Errorf("%w: proxy accepts external issuers", httpx.ErrConflict)
	response := httptest.NewRecorder()
	writeAgentConfigError(response, log, mcpConfigKind, "create MCP configuration", conflict)
	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, response.Body.String(), "proxy accepts external issuers")

	response = httptest.NewRecorder()
	writeAgentConfigError(response, log, mcpConfigKind, "create MCP configuration", fmt.Errorf("database unavailable"))
	assert.Equal(t, http.StatusInternalServerError, response.Code)
}
