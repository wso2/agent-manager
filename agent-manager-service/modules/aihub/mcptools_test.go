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

package aihub

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// registeredTool is one rt.MCPTool call.
type registeredTool struct {
	tool    modkit.MCPTool
	perm    string
	handler modkit.MCPToolHandler
	opts    modkit.RouteOptions
}

// fakeToolRegistrar records the tools registered on it, as the module runtime would take them.
type fakeToolRegistrar struct{ tools map[string]registeredTool }

func (f *fakeToolRegistrar) MCPTool(tool modkit.MCPTool, perm string, h modkit.MCPToolHandler, opts ...modkit.RouteOption) {
	if f.tools == nil {
		f.tools = map[string]registeredTool{}
	}
	f.tools[tool.Name] = registeredTool{tool: tool, perm: perm, handler: h, opts: modkit.Options(opts)}
}

// fakeHubMCPPublishing records calls and answers with listing, or err.
type fakeHubMCPPublishing struct {
	listing *Listing
	err     error
	calls   []string
}

func (f *fakeHubMCPPublishing) record(method, orgID, portal, proxy string) {
	f.calls = append(f.calls, strings.Join([]string{method, orgID, portal, proxy}, " "))
}

func (f *fakeHubMCPPublishing) GetPublication(_ context.Context, orgID, portal, proxy string) (*Listing, error) {
	f.record("GetPublication", orgID, portal, proxy)
	return f.listing, f.err
}

func (f *fakeHubMCPPublishing) Publish(_ context.Context, orgID, portal, proxy string, _ ListingMatch) (*Listing, bool, error) {
	f.record("Publish", orgID, portal, proxy)
	return f.listing, true, f.err
}

func (f *fakeHubMCPPublishing) Unpublish(_ context.Context, orgID, portal, proxy string, _ ListingMatch) error {
	f.record("Unpublish", orgID, portal, proxy)
	return f.err
}

func (f *fakeHubMCPPublishing) Deprecate(_ context.Context, orgID, portal, proxy string, _ ListingMatch) (*Listing, error) {
	f.record("Deprecate", orgID, portal, proxy)
	return f.listing, f.err
}

func (f *fakeHubMCPPublishing) ListForProxy(_ context.Context, orgID, proxy string) ([]ListingSummary, string, error) {
	f.record("ListForProxy", orgID, "", proxy)
	if f.err != nil {
		return nil, "", f.err
	}
	return []ListingSummary{{Portal: f.listing.Portal, Live: f.listing.Publication, ViewURL: f.listing.ViewURL}},
		"https://gw.example.com/mcp", nil
}

// fakeHubAgentPublishing records calls and answers with listing, or err.
type fakeHubAgentPublishing struct {
	listing *AgentListing
	err     error
	calls   []string
}

func (f *fakeHubAgentPublishing) record(method, orgID, portal string, a AgentRef) {
	f.calls = append(f.calls, strings.Join([]string{method, orgID, portal, a.Project, a.Name}, " "))
}

func (f *fakeHubAgentPublishing) GetPublication(_ context.Context, orgID, portal string, a AgentRef) (*AgentListing, error) {
	f.record("GetPublication", orgID, portal, a)
	return f.listing, f.err
}

func (f *fakeHubAgentPublishing) Publish(_ context.Context, orgID, portal string, a AgentRef, _ ListingMatch) (*AgentListing, bool, error) {
	f.record("Publish", orgID, portal, a)
	return f.listing, false, f.err
}

func (f *fakeHubAgentPublishing) Unpublish(_ context.Context, orgID, portal string, a AgentRef, _ ListingMatch) error {
	f.record("Unpublish", orgID, portal, a)
	return f.err
}

func (f *fakeHubAgentPublishing) Deprecate(_ context.Context, orgID, portal string, a AgentRef, _ ListingMatch) (*AgentListing, error) {
	f.record("Deprecate", orgID, portal, a)
	return f.listing, f.err
}

func (f *fakeHubAgentPublishing) ListForAgent(_ context.Context, orgID string, a AgentRef) ([]ListingSummary, *AgentSource, error) {
	f.record("ListForAgent", orgID, "", a)
	if f.err != nil {
		return nil, nil, f.err
	}
	return []ListingSummary{{Portal: f.listing.Portal, Draft: f.listing.Publication}},
		&AgentSource{URL: "https://gw.example.com/a2a/agent"}, nil
}

// toolFixture is the tools over a registry whose one portal's shared key is in secrets.
type toolFixture struct {
	reg     *fakeToolRegistrar
	mcp     *fakeHubMCPPublishing
	agents  *fakeHubAgentPublishing
	portal  *Portal
	granted map[string]bool
}

func newToolFixture(t *testing.T) *toolFixture {
	t.Helper()
	secrets := newFakeSecrets()
	portal := storedPortal(t, secrets, PortalStatusActive)
	portal.CreatedAt = portal.UpdatedAt
	repo := &PortalRepositoryMock{
		GetByHandleFunc: func(_ context.Context, orgID, handle string) (*Portal, error) {
			if orgID != testPortalOU || handle != portal.Handle {
				return nil, gorm.ErrRecordNotFound
			}
			return portal, nil
		},
		ListFunc: func(_ context.Context, orgID string, _ PortalListQuery) ([]Portal, int64, error) {
			if orgID != testPortalOU {
				return nil, 0, nil
			}
			return []Portal{*portal}, 1, nil
		},
	}
	status := StatusPublished
	pub := &Publication{
		ID: uuid.New(), OrgID: testPortalOU, PortalID: portal.ID, Status: &status, DisplayName: "Weather",
		Version: "v1", UpdatedAt: time.Now().UTC(),
	}
	f := &toolFixture{
		reg:     &fakeToolRegistrar{},
		portal:  portal,
		mcp:     &fakeHubMCPPublishing{listing: &Listing{Publication: pub, Portal: portal, ProxyHandle: "weather", ViewURL: "https://portal/view", Plans: []PlanRef{{Handle: "gold", Name: "Gold"}}}},
		agents:  &fakeHubAgentPublishing{listing: &AgentListing{Publication: pub, Portal: portal, Agent: AgentRef{Project: "p1", Name: "a1"}}},
		granted: map[string]bool{coreAgentRead: true},
	}
	(&hubTools{
		portals: newTestRegistry(repo, secrets), mcp: f.mcp, agents: f.agents,
		can: func(_ context.Context, perm string) bool { return f.granted[perm] },
	}).register(f.reg)
	return f
}

// call runs a tool with args as the caller's organization, and returns its result as JSON.
func (f *toolFixture) call(t *testing.T, name string, args any) (string, error) {
	t.Helper()
	tool, ok := f.reg.tools[name]
	require.True(t, ok, "tool %s is registered", name)
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	out, err := tool.handler(modkit.WithOrgID(context.Background(), testPortalOU), raw)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(out)
	require.NoError(t, err)
	return string(data), nil
}

// shownError is the message a tool's error shows the model; "" when it shows none.
func shownError(err error) string {
	var shown *modkit.Error
	if errors.As(err, &shown) {
		return shown.Message
	}
	return ""
}

// Each tool has its REST route's permission and audit action, and says whether it only reads or can
// destroy something.
func TestHubToolsRegistration(t *testing.T) {
	f := newToolFixture(t)
	mf := Module().Manifest()
	short := func(p string) string { return portalperm.Short(p) }
	want := map[string]struct {
		perm, action          string
		readOnly, destructive bool
	}{
		toolListAIHubs:        {short(portalperm.APIPortalRead), "", true, false},
		toolGetAIHub:          {short(portalperm.APIPortalRead), "", true, false},
		toolListPublications:  {short(portalperm.PublicationRead), "", true, false},
		toolGetPublication:    {short(portalperm.PublicationRead), "", true, false},
		toolPublishMCPProxy:   {short(portalperm.PublicationMCPProxyPublish), ActionChangeStatus, false, false},
		toolDeprecateMCPProxy: {short(portalperm.PublicationMCPProxyPublish), ActionChangeStatus, false, false},
		toolUnpublishMCPProxy: {short(portalperm.PublicationMCPProxyPublish), ActionChangeStatus, false, true},
		toolPublishAgent:      {short(portalperm.PublicationAgentPublish), ActionChangeStatus, false, false},
		toolDeprecateAgent:    {short(portalperm.PublicationAgentPublish), ActionChangeStatus, false, false},
		toolUnpublishAgent:    {short(portalperm.PublicationAgentPublish), ActionChangeStatus, false, true},
	}
	require.Len(t, f.reg.tools, len(want))
	namePattern := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	for name, w := range want {
		got, ok := f.reg.tools[name]
		require.True(t, ok, name)
		assert.Regexp(t, namePattern, name)
		assert.LessOrEqual(t, len(name), 64, name)
		assert.NotEmpty(t, got.tool.Description, name)
		assert.Equal(t, w.perm, got.perm, name)
		assert.Equal(t, w.action, got.opts.AuditAction, name)
		assert.Equal(t, w.readOnly, got.tool.ReadOnly, name)
		assert.Equal(t, w.destructive, got.tool.Destructive, name)
		assert.True(t, slices.ContainsFunc(mf.Permissions, func(p modkit.Permission) bool { return p.Name == got.perm }),
			"%s: permission %s is in the manifest", name, got.perm)
		if w.action != "" {
			assert.True(t, slices.ContainsFunc(mf.AuditActions, func(a modkit.AuditAction) bool { return a.Name == w.action }),
				"%s: audit action %s is in the manifest", name, w.action)
		}
		var schema map[string]any
		require.NoError(t, json.Unmarshal(got.tool.InputSchema, &schema), name)
		assert.Equal(t, "object", schema["type"], name)
		assert.Equal(t, false, schema["additionalProperties"], name)
		props, _ := schema["properties"].(map[string]any)
		assert.NotContains(t, props, "shared_key", name)
		assert.NotContains(t, props, "sharedKey", name)
	}
}

func TestHubToolsRejectUnknownArguments(t *testing.T) {
	f := newToolFixture(t)
	_, err := f.call(t, toolGetAIHub, map[string]any{"hub_handle": "partners", "shared_key": "x"})
	assert.Contains(t, shownError(err), "invalid arguments")
	_, err = f.call(t, toolPublishMCPProxy, map[string]any{"hub_handle": "partners", "proxy_id": "weather", "org": "other"})
	assert.Contains(t, shownError(err), "invalid arguments")
	assert.Empty(t, f.mcp.calls)
}

// A portal's shared key is kept in secrets; no tool reads it back.
func TestAIHubToolsNeverReturnTheSharedKey(t *testing.T) {
	f := newToolFixture(t)
	list, err := f.call(t, toolListAIHubs, map[string]any{})
	require.NoError(t, err)
	got, err := f.call(t, toolGetAIHub, map[string]any{"hub_handle": "partners"})
	require.NoError(t, err)
	for _, out := range []string{list, got} {
		assert.Contains(t, out, `"handle":"partners"`)
		assert.NotContains(t, out, testPortalKey)
		assert.NotContains(t, strings.ToLower(out), "key")
	}
	assert.Contains(t, list, `"total":1`)
}

func TestAIHubToolsValidateAndMapErrors(t *testing.T) {
	f := newToolFixture(t)
	_, err := f.call(t, toolGetAIHub, map[string]any{"hub_handle": "missing"})
	assert.Contains(t, shownError(err), "AI Hub not found. Call list_ai_hubs")
	_, err = f.call(t, toolGetAIHub, map[string]any{"hub_handle": "  "})
	assert.Contains(t, shownError(err), "hub_handle is required")
	_, err = f.call(t, toolListAIHubs, map[string]any{"limit": 0})
	assert.Contains(t, shownError(err), "limit must be between 1 and")
	_, err = f.call(t, toolListAIHubs, map[string]any{"offset": -1})
	assert.Contains(t, shownError(err), "offset")
	_, err = f.call(t, toolListAIHubs, map[string]any{"query": "a\x00b"})
	assert.Contains(t, shownError(err), "NUL")
}

func TestListPublicationsTool(t *testing.T) {
	f := newToolFixture(t)
	out, err := f.call(t, toolListPublications, map[string]any{"proxy_id": "weather"})
	require.NoError(t, err)
	assert.Equal(t, []string{"ListForProxy " + testPortalOU + "  weather"}, f.mcp.calls)
	assert.Contains(t, out, `"state":"PUBLISHED"`)
	assert.Contains(t, out, `"gateway_url":"https://gw.example.com/mcp"`)
	assert.NotContains(t, out, testPortalKey)

	out, err = f.call(t, toolListPublications, map[string]any{"project_name": "p1", "agent_name": "a1"})
	require.NoError(t, err)
	assert.Equal(t, []string{"ListForAgent " + testPortalOU + "  p1 a1"}, f.agents.calls)
	assert.Contains(t, out, `"state":"DRAFT"`)
	assert.Contains(t, out, `"kind":"agent"`)

	_, err = f.call(t, toolListPublications, map[string]any{})
	assert.Contains(t, shownError(err), "give proxy_id")
	_, err = f.call(t, toolListPublications, map[string]any{"proxy_id": "w", "agent_name": "a1"})
	assert.Contains(t, shownError(err), "not both")
	_, err = f.call(t, toolListPublications, map[string]any{"agent_name": "a1"})
	assert.Contains(t, shownError(err), "project_name is required")
}

// As the REST agent routes (AlsoRequires agent:read), an agent's listings need the core's agent:read.
func TestAgentHubToolsNeedAgentRead(t *testing.T) {
	f := newToolFixture(t)
	f.granted = map[string]bool{}
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{toolListPublications, map[string]any{"project_name": "p1", "agent_name": "a1"}},
		{toolGetPublication, map[string]any{"hub_handle": "partners", "project_name": "p1", "agent_name": "a1"}},
		{toolPublishAgent, map[string]any{"hub_handle": "partners", "project_name": "p1", "agent_name": "a1"}},
		{toolUnpublishAgent, map[string]any{"hub_handle": "partners", "project_name": "p1", "agent_name": "a1"}},
	} {
		_, err := f.call(t, call.tool, call.args)
		// A permission refusal, so the core records it as an authorization denial, as REST's AlsoRequires does.
		var denied *modkit.PermissionDenied
		if assert.ErrorAs(t, err, &denied, call.tool) {
			assert.Equal(t, coreAgentRead, denied.Permission, call.tool)
			assert.Contains(t, denied.Message, "agent:read", call.tool)
		}
	}
	assert.Empty(t, f.agents.calls)
	// An MCP proxy's listings don't.
	_, err := f.call(t, toolGetPublication, map[string]any{"hub_handle": "partners", "proxy_id": "weather"})
	assert.NoError(t, err)
}

func TestGetPublicationTool(t *testing.T) {
	f := newToolFixture(t)
	out, err := f.call(t, toolGetPublication, map[string]any{"hub_handle": "partners", "proxy_id": "weather"})
	require.NoError(t, err)
	assert.Equal(t, []string{"GetPublication " + testPortalOU + " partners weather"}, f.mcp.calls)
	assert.Contains(t, out, `"proxy_id":"weather"`)
	assert.Contains(t, out, `"status":"PUBLISHED"`)
	assert.Contains(t, out, `"subscription_plans":[{"id":"gold","name":"Gold"}]`)
	assert.NotContains(t, out, testPortalKey)

	out, err = f.call(t, toolGetPublication, map[string]any{"hub_handle": "partners", "project_name": "p1", "agent_name": "a1"})
	require.NoError(t, err)
	assert.Contains(t, out, `"agent_name":"a1"`)

	_, err = f.call(t, toolGetPublication, map[string]any{"proxy_id": "weather"})
	assert.Contains(t, shownError(err), "hub_handle is required")
}

func TestMCPProxyStatusTools(t *testing.T) {
	for tool, method := range map[string]string{
		toolPublishMCPProxy: "Publish", toolDeprecateMCPProxy: "Deprecate", toolUnpublishMCPProxy: "Unpublish",
	} {
		t.Run(tool, func(t *testing.T) {
			f := newToolFixture(t)
			out, err := f.call(t, tool, map[string]any{"hub_handle": " partners ", "proxy_id": "weather"})
			require.NoError(t, err)
			assert.Equal(t, []string{method + " " + testPortalOU + " partners weather"}, f.mcp.calls)
			assert.Contains(t, out, `"proxy_id":"weather"`)
			assert.NotContains(t, out, testPortalKey)
			if method == "Unpublish" {
				assert.Contains(t, out, `"status":"UNPUBLISHED"`)
			}

			_, err = f.call(t, tool, map[string]any{"hub_handle": "partners"})
			assert.Contains(t, shownError(err), "proxy_id is required. Call list_mcp_proxies")
			_, err = f.call(t, tool, map[string]any{"hub_handle": "partners", "proxy_id": "weather", "agent_name": "a1"})
			assert.Contains(t, shownError(err), "takes proxy_id only")
			assert.Len(t, f.mcp.calls, 1)
		})
	}
}

func TestAgentStatusTools(t *testing.T) {
	for tool, method := range map[string]string{
		toolPublishAgent: "Publish", toolDeprecateAgent: "Deprecate", toolUnpublishAgent: "Unpublish",
	} {
		t.Run(tool, func(t *testing.T) {
			f := newToolFixture(t)
			out, err := f.call(t, tool, map[string]any{"hub_handle": "partners", "project_name": "p1", "agent_name": "a1"})
			require.NoError(t, err)
			assert.Equal(t, []string{method + " " + testPortalOU + " partners p1 a1"}, f.agents.calls)
			assert.Contains(t, out, `"agent_name":"a1"`)

			_, err = f.call(t, tool, map[string]any{"hub_handle": "partners", "agent_name": "a1"})
			assert.Contains(t, shownError(err), "project_name is required. Call list_projects")
			_, err = f.call(t, tool, map[string]any{"hub_handle": "partners", "project_name": "p1", "agent_name": "a1", "proxy_id": "w"})
			assert.Contains(t, shownError(err), "takes project_name and agent_name only")
			assert.Len(t, f.agents.calls, 1)
		})
	}
}

// The service's errors a model can act on say what to call next; any other is not shown.
func TestHubToolErrorMapping(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{ErrPortalNotFound, "Call list_ai_hubs"},
		{ErrMCPProxyNotFound, "Call list_mcp_proxies"},
		{ErrNotPublished, "Call list_publications"},
		{ErrDraftNotFound, "Prepare the listing in the Agent Manager console"},
		{ErrStateConflict, "Call get_publication"},
		{ErrPortalRejected, ErrPortalRejected.Error()},
		{ErrCatalogUnavailable, "AI Gateway module"},
		{errors.Join(httpx.ErrInvalidInput, errors.New("only organization-level MCP proxies")), "only organization-level"},
	} {
		f := newToolFixture(t)
		f.mcp.err = c.err
		_, err := f.call(t, toolPublishMCPProxy, map[string]any{"hub_handle": "partners", "proxy_id": "weather"})
		assert.Contains(t, shownError(err), c.want, c.err.Error())
	}
	f := newToolFixture(t)
	f.agents.err = ErrAgentNotFound
	_, err := f.call(t, toolUnpublishAgent, map[string]any{"hub_handle": "partners", "project_name": "p1", "agent_name": "nope"})
	assert.Contains(t, shownError(err), "Call list_agents")

	boom := errors.New("pq: connection reset")
	f.mcp.err = boom
	_, err = f.call(t, toolDeprecateMCPProxy, map[string]any{"hub_handle": "partners", "proxy_id": "weather"})
	require.ErrorIs(t, err, boom)
	assert.Empty(t, shownError(err), "an internal error is not shown to the model")
}
