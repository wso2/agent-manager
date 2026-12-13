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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// catalogCore serves one MCP server; its other calls are not expected.
type catalogCore struct {
	modkit.CoreAPI
	server modkit.MCPServer
	err    error
}

func (c catalogCore) GetMCPServerByID(context.Context, string, string) (modkit.MCPServer, error) {
	return c.server, c.err
}

func TestMCPCatalogReadsTheServersCapabilities(t *testing.T) {
	serverID := uuid.NewString()
	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), MCPServerID: &serverID}
	describe := func(core catalogCore, p *gwmodels.MCPProxy) (*mcpcatalogv1.Proxy, error) {
		out := &mcpcatalogv1.Proxy{}
		err := NewMCPCatalog(&MCPProxyService{coreAPI: core}).describeServer(context.Background(), "org", p, out)
		return out, err
	}

	out, err := describe(catalogCore{server: modkit.MCPServer{
		ID: serverID, Tools: json.RawMessage(`[{"name":"search"}]`), Prompts: json.RawMessage(`null`),
	}}, proxy)
	require.NoError(t, err)
	require.Len(t, out.Tools, 1)
	assert.Equal(t, "search", out.Tools[0]["name"])
	assert.Empty(t, out.Prompts)
	assert.Empty(t, out.Resources)

	_, err = describe(catalogCore{err: modkit.ErrNotFound}, proxy)
	assert.ErrorIs(t, err, modkit.ErrNotFound)

	_, err = describe(catalogCore{server: modkit.MCPServer{ID: serverID, Tools: json.RawMessage(`{"name":"x"}`)}}, proxy)
	assert.Error(t, err, "not a list")

	_, err = describe(catalogCore{err: errors.New("not called")}, &gwmodels.MCPProxy{UUID: uuid.New()})
	assert.NoError(t, err, "a proxy that fronts no server lists nothing")
}
