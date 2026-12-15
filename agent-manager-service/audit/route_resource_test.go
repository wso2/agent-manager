// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package audit

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveRouteResource(t *testing.T) {
	cases := []struct {
		path string
		want routeResource
	}{
		{"/orgs/{orgName}/llm-providers/{providerId}", routeResource{Param: "providerId", Type: "llm-provider"}},
		{"/orgs/{orgName}/projects/{projName}", routeResource{Param: "projName", Type: "project"}},
		// A route under a resource acts on it.
		{"/orgs/{orgName}/projects/{projName}/agents/{agentName}/builds", routeResource{Param: "agentName", Type: ResourceAgent}},
		// Something inside an environment is the resource; the environment is where.
		{
			"/orgs/{orgName}/projects/{projName}/agents/{agentName}/environments/{envID}/api-keys/{keyName}",
			routeResource{Param: "keyName", Type: ResourceAPIKey, Environment: "envID"},
		},
		{
			"/orgs/{orgName}/projects/{projName}/mcp-proxies/{proxyId}/environments/{envName}",
			routeResource{Param: "proxyId", Type: "mcp-proxy", Environment: "envName"},
		},
		// An environment on its own is the resource.
		{"/orgs/{orgName}/environments/{envID}/thunder-url", routeResource{Param: "envID", Type: ResourceEnvironment}},
		// The org is never the resource.
		{"/orgs/{orgName}/llm-providers", routeResource{}},
		// A collection missing from the table names the parameter but no type, which
		// TestAuditedRoutesNameTheirResource turns into a build failure.
		{"/orgs/{orgName}/widgets/{widgetId}", routeResource{Param: "widgetId"}},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, resolveRouteResource(tc.path), tc.path)
	}
}

// metaFor builds a route's metadata the way NewRouteMeta does for its path, without
// the permission an action is derived from, which these tests do not need.
func metaFor(pattern string) RouteMeta {
	_, path := splitPattern(pattern)
	return RouteMeta{Params: ExtractPathParams(pattern), resource: resolveRouteResource(path)}
}

func pathValues(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestApplyPathNamesTheResourceProjectAndEnvironment(t *testing.T) {
	pattern := "PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}/environments/{envID}/api-keys/{keyName}"
	meta := metaFor(pattern)

	var e Event
	meta.ApplyPath(&e, pathValues(map[string]string{
		"orgName": "acme", "projName": "billing", "agentName": "support", "envID": "development", "keyName": "ci-key",
	}))

	require.Equal(t, ResourceAPIKey, e.ResourceType)
	require.Equal(t, "ci-key", e.ResourceName)
	require.Empty(t, e.ResourceID)
	require.Equal(t, "billing", e.ProjectName)
	require.Equal(t, "development", e.Environment)
	require.Equal(t, []string{
		"orgName=acme", "projName=billing", "agentName=support", "envID=development", "keyName=ci-key",
	}, e.Details["pathParams"])
}

func TestApplyPathTakesAUUIDAsTheResourceID(t *testing.T) {
	pattern := "PUT /orgs/{orgName}/llm-providers/{providerId}"
	meta := metaFor(pattern)
	id := "0f6f4b52-8a4c-4f1e-9d55-3c2b1a0e7d10"

	var e Event
	meta.ApplyPath(&e, pathValues(map[string]string{"orgName": "acme", "providerId": id}))

	require.Equal(t, "llm-provider", e.ResourceType)
	require.Equal(t, id, e.ResourceID)
	require.Empty(t, e.ResourceName)
	require.Empty(t, e.ProjectName)
}

// TestApplyPathKeepsWhatTheRecordAlreadyNames covers a handler that named the
// resource with Annotate: the path fills only what is missing.
func TestApplyPathKeepsWhatTheRecordAlreadyNames(t *testing.T) {
	pattern := "PUT /orgs/{orgName}/projects/{projName}/llm-proxies/{proxyId}"
	meta := metaFor(pattern)

	e := Event{ResourceType: "llm-proxy", ResourceID: "proxy-uuid", ResourceName: "openai-proxy", ProjectName: "billing"}
	meta.ApplyPath(&e, pathValues(map[string]string{"orgName": "acme", "projName": "other", "proxyId": "handle"}))

	require.Equal(t, "proxy-uuid", e.ResourceID)
	require.Equal(t, "openai-proxy", e.ResourceName)
	require.Equal(t, "billing", e.ProjectName)
	require.Equal(t, []string{"orgName=acme", "projName=other", "proxyId=handle"}, e.Details["pathParams"])
}

func TestApplyPathWithoutValuesLeavesTheRecordAlone(t *testing.T) {
	pattern := "DELETE /orgs/{orgName}/llm-providers/{providerId}"
	meta := metaFor(pattern)

	var e Event
	meta.ApplyPath(&e, pathValues(nil))
	meta.ApplyPath(&e, nil)

	require.Equal(t, Event{}, e)
}

// TestPathParamsSurviveRedaction pins that the values reach the sink: pathParams
// is a base field, so every action keeps it.
func TestPathParamsSurviveRedaction(t *testing.T) {
	e := Event{Action: ActionAgentConfigDelete, Details: map[string]any{"pathParams": []string{"agentName=support"}}}
	redact(&e)
	require.Equal(t, []string{"agentName=support"}, e.Details["pathParams"])
	require.NotContains(t, e.Details, "_droppedKeys")
}
