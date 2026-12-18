//go:build integration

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

package repositories

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// An update built from an earlier read is refused once the row has changed since, so it cannot write back what
// another update replaced; an update that sends no revision is applied as given, as the REST update is.
func TestUpdateRefusesAStaleRevision(t *testing.T) {
	ctx := context.Background()
	secrets := testSecrets(t)
	ou := newOrg(t)

	providers := NewLLMProviderRepo(db.GetDB(), secrets)
	provider := LLMProviderInput{
		Handle: "openai-main", DisplayName: "A", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1"}},
	}
	read, err := providers.Create(ctx, ou, provider)
	require.NoError(t, err)
	renamed := provider
	renamed.DisplayName, renamed.ExpectedUpdatedAt = "B", read.UpdatedAt
	_, err = providers.Update(ctx, ou, renamed)
	require.NoError(t, err, "the revision read is current")
	stale := provider
	stale.Description, stale.ExpectedUpdatedAt = "from the first read", read.UpdatedAt
	_, err = providers.Update(ctx, ou, stale)
	assert.ErrorIs(t, err, utils.ErrStaleUpdate)
	got, err := providers.Get(ctx, ou, "openai-main")
	require.NoError(t, err)
	assert.Equal(t, "B", got.DisplayName, "the stale update wrote nothing")
	provider.DisplayName = "C"
	_, err = providers.Update(ctx, ou, provider)
	assert.NoError(t, err, "no revision, no check")

	servers := NewMCPServerRepo(db.GetDB(), secrets)
	server := MCPServerInput{Handle: "open", DisplayName: "A", Upstream: models.MCPServerUpstream{URL: "https://open.example.com/mcp"}}
	readServer, err := servers.Create(ctx, ou, server)
	require.NoError(t, err)
	renamedServer := server
	renamedServer.DisplayName, renamedServer.ExpectedUpdatedAt = "B", readServer.UpdatedAt
	_, err = servers.Update(ctx, ou, renamedServer)
	require.NoError(t, err)
	staleServer := server
	staleServer.Upstream.URL, staleServer.ExpectedUpdatedAt = "https://moved.example.com/mcp", readServer.UpdatedAt
	_, err = servers.Update(ctx, ou, staleServer)
	assert.ErrorIs(t, err, utils.ErrStaleUpdate)
	gotServer, err := servers.Get(ctx, ou, "open")
	require.NoError(t, err)
	assert.Equal(t, "B", gotServer.DisplayName)
	assert.Equal(t, "https://open.example.com/mcp", gotServer.Upstream.URL)
}
