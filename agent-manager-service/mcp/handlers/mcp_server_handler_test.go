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

package handlers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// listRecorder is an MCP server service that records the filter List is called with.
type listRecorder struct {
	services.MCPServerService
	filter repositories.MCPServerListFilter
}

func (r *listRecorder) List(_ context.Context, _ string, f repositories.MCPServerListFilter, _, _ int32) ([]*models.MCPServerResponse, int32, error) {
	r.filter = f
	return nil, 0, nil
}

// The tool takes no project, so it lists every project's servers along with the organization's.
func TestListMCPServersListsEveryProject(t *testing.T) {
	rec := &listRecorder{}
	_, _, err := NewMCPServerHandler(rec).ListMCPServers(context.Background(), "org1", 10, 0)
	require.NoError(t, err)
	assert.Equal(t, repositories.MCPServerListFilter{AllProjects: true}, rec.filter)
}
