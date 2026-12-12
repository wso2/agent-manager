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
package managed

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// capturing keeps the resource events raised.
type capturing struct {
	mu     sync.Mutex
	events []modkit.Event
}

func (c *capturing) Begin(context.Context, string) coreext.Operation { return c }
func (c *capturing) Capability(string) (any, bool)                   { return nil, false }
func (c *capturing) Run(context.Context, *gorm.DB, modkit.Phase, modkit.HookRequest) error {
	return nil
}

func (c *capturing) Emit(_ context.Context, _ *gorm.DB, e modkit.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
	return nil
}

// last is the managed block of the last event, or nil.
func (c *capturing) last(t *testing.T) map[string]any {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	require.NotEmpty(t, c.events)
	var data map[string]any
	require.NoError(t, json.Unmarshal(c.events[len(c.events)-1].Data, &data))
	m, _ := data["managed"].(map[string]any)
	return m
}

// An event about a managed row says which module manages it and from where, whoever made the change, so the
// module's own handlers can tell its imports from a user's resources.
func TestManagedEventPayloadNamesTheManager(t *testing.T) {
	f := newFixture(t)
	events := &capturing{}
	coreext.Set(events)
	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })

	_, err := f.apply("ai-gateway", models.ManagedKindLLMProvider, provider("imported", "sk"), 1)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"manager": "ai-gateway", "sourceLabel": "prod-eu"}, events.last(t), "the create")

	_, err = f.repos.providers.Update(context.Background(), f.ou, repositories.LLMProviderInput{
		Handle: "imported", DisplayName: "imported", Description: "a user's note", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ai-gateway", events.last(t)["manager"], "a user's edit of the managed row")

	_, err = f.apply("ai-gateway", models.ManagedKindMCPServer, server("imported"), 1)
	require.NoError(t, err)
	assert.Equal(t, "ai-gateway", events.last(t)["manager"], "an MCP server")

	_, err = f.repos.servers.Create(context.Background(), f.ou, repositories.MCPServerInput{
		Handle: "users", DisplayName: "users", Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com"},
	})
	require.NoError(t, err)
	assert.Nil(t, events.last(t), "a user's row is not managed")
}
