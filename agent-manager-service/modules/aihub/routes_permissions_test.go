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
	"net/http"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalperm"
)

// routePerms records the permission each route is registered with.
type routePerms map[string]string

func (r routePerms) HandleFuncWithValidationAndAuthz(pattern string, perm string, _ http.HandlerFunc) {
	r[pattern] = perm
}

// wantPublicationPerm is the permission a publishing route needs, split as the API
// Control Plane splits it: drafts read and update, live listings read, and publishing
// (publish, deprecate, unpublish) per kind of item, publish being that kind's.
func wantPublicationPerm(t *testing.T, pattern, publish string) string {
	t.Helper()
	method, path, _ := strings.Cut(pattern, " ")
	switch {
	case strings.Contains(path, "/draft"):
		if method == http.MethodGet {
			return portalperm.PublicationDraftRead
		}
		return portalperm.PublicationDraftUpdate
	case strings.HasSuffix(path, "/publish"), strings.HasSuffix(path, "/deprecate"), strings.HasSuffix(path, "/unpublish"):
		return publish
	case strings.Contains(path, "/publication"):
		assert.Equal(t, http.MethodGet, method, pattern)
		return portalperm.PublicationRead
	}
	t.Fatalf("unexpected publishing route %s", pattern)
	return ""
}

func TestMCPPublishingRoutesSplitDraftsFromPublishing(t *testing.T) {
	routes := routePerms{}
	RegisterMCPRoutes(routes, NewMCPController(nil))
	assert.NotEmpty(t, routes)
	for pattern, perm := range routes {
		assert.Equal(t, wantPublicationPerm(t, pattern, portalperm.PublicationMCPProxyPublish), perm, pattern)
	}
	assert.Equal(t, portalperm.PublicationMCPProxyPublish, routes["POST "+mcpPublicationBase+"/publish"])
	assert.Equal(t, portalperm.PublicationDraftUpdate, routes["PUT "+mcpPublicationBase+"/draft"])
}

// Agents are published under their own permission: an MCP publisher can't publish agents.
func TestAgentPublishingRoutesSplitDraftsFromPublishing(t *testing.T) {
	routes := routePerms{}
	RegisterAgentRoutes(routes, NewAgentController(nil))
	assert.Len(t, routes, 18)
	for pattern, perm := range routes {
		if pattern == "GET /agents/{agentName}/publications" {
			assert.Equal(t, portalperm.PublicationRead, perm, pattern)
			continue
		}
		assert.Equal(t, wantPublicationPerm(t, pattern, portalperm.PublicationAgentPublish), perm, pattern)
		assert.NotEqual(t, portalperm.PublicationMCPProxyPublish, perm, pattern)
	}
	for _, action := range []string{"/publish", "/deprecate", "/unpublish"} {
		assert.Equal(t, portalperm.PublicationAgentPublish, routes["POST "+agentPublicationBase+action], action)
	}
	assert.Equal(t, portalperm.PublicationDraftUpdate, routes["PUT "+agentPublicationBase+"/draft"])
	assert.Equal(t, portalperm.PublicationDraftUpdate, routes["PUT "+agentPublicationBase+"/draft/definition"])
	assert.Equal(t, portalperm.PublicationDraftRead, routes["GET "+agentPublicationBase+"/draft/definition"])
	assert.Equal(t, portalperm.PublicationRead, routes["GET "+agentPublicationBase+"/publication/definition"])
}

// resolvedOptions applies a route's options, as the module host does.
func resolvedOptions(pattern string) modkit.RouteOptions {
	var o modkit.RouteOptions
	for _, opt := range routeOptions[pattern] {
		opt(&o)
	}
	return o
}

// Every agent route that changes something is audited under the action its MCP twin uses; reads
// record nothing.
func TestAgentRoutesAreAudited(t *testing.T) {
	routes := routePerms{}
	RegisterAgentRoutes(routes, NewAgentController(nil))
	writes := 0
	for pattern := range routes {
		o := resolvedOptions(pattern)
		method, _, _ := strings.Cut(pattern, " ")
		if method == http.MethodGet {
			assert.False(t, o.AuditRead, "%s: reads record nothing", pattern)
			assert.Empty(t, o.AuditAction, "%s: reads record nothing", pattern)
			continue
		}
		writes++
		mcp := strings.Replace(pattern, agentPublicationBase, mcpPublicationBase, 1)
		want := resolvedOptions(mcp).AuditAction
		require.NotEmpty(t, want, "%s has no MCP twin with an action", pattern)
		assert.Equal(t, want, o.AuditAction, pattern)
	}
	assert.Equal(t, 9, writes)
	assert.Equal(t, ActionPublish, resolvedOptions("POST "+agentPublicationBase+"/publish").AuditAction)
	assert.Equal(t, ActionReplaceDefinition, resolvedOptions("PUT "+agentPublicationBase+"/draft/definition").AuditAction)
}

// The draft save, publish and deprecate answers carry the listing's Agent Card summary, so those
// writes also need the core's agent read; the other writes answer without one.
func TestAgentWritesThatAnswerWithTheCardAlsoNeedAgentRead(t *testing.T) {
	routes := routePerms{}
	RegisterAgentRoutes(routes, NewAgentController(nil))
	withCard := map[string]bool{
		"PUT " + agentPublicationBase + "/draft":      true,
		"POST " + agentPublicationBase + "/publish":   true,
		"POST " + agentPublicationBase + "/deprecate": true,
	}
	for pattern := range routes {
		if method, _, _ := strings.Cut(pattern, " "); method == http.MethodGet {
			continue
		}
		o := resolvedOptions(pattern)
		if withCard[pattern] {
			assert.Equal(t, []string{"agent:read"}, o.AlsoRequires, pattern)
		} else {
			assert.Empty(t, o.AlsoRequires, pattern)
		}
	}
}

// An agent's publications carry its Agent Card, so listing them also needs the core's agent read.
func TestAgentPublicationsListAlsoNeedsAgentRead(t *testing.T) {
	for _, pattern := range []string{
		"GET /agents/{agentName}/publications",
		"GET " + agentPublicationBase + "/draft",
		"GET " + agentPublicationBase + "/draft/definition",
		"GET " + agentPublicationBase + "/publication",
		"GET " + agentPublicationBase + "/publication/definition",
	} {
		var o modkit.RouteOptions
		for _, opt := range routeOptions[pattern] {
			opt(&o)
		}
		assert.Equal(t, []string{"agent:read"}, o.AlsoRequires, pattern)
	}
}
