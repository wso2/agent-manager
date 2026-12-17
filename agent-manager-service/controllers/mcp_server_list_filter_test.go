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

	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// No parameter lists organization servers; project adds one project's, allProjects every project's; both is refused.
func TestMCPServerListFilter(t *testing.T) {
	for _, c := range []struct {
		query string
		want  repositories.MCPServerListFilter
		ok    bool
	}{
		{"", repositories.MCPServerListFilter{}, true},
		{"project=shop", repositories.MCPServerListFilter{Project: "shop"}, true},
		{"allProjects=true", repositories.MCPServerListFilter{AllProjects: true}, true},
		{"allProjects=false&project=shop", repositories.MCPServerListFilter{Project: "shop"}, true},
		{"allProjects=true&project=shop", repositories.MCPServerListFilter{}, false},
		{"allProjects=maybe", repositories.MCPServerListFilter{}, false},
	} {
		t.Run(c.query, func(t *testing.T) {
			w := httptest.NewRecorder()
			got, ok := mcpServerListFilter(w, httptest.NewRequest(http.MethodGet, "/mcp-servers?"+c.query, nil))
			assert.Equal(t, c.ok, ok)
			if c.ok {
				assert.Equal(t, c.want, got)
				return
			}
			assert.Equal(t, http.StatusBadRequest, w.Code)
		})
	}
}
