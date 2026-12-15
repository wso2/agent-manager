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
	"strings"

	"github.com/google/uuid"
)

// routeResourceTypes names the resource a route acts on by the collection its last
// path parameter belongs to: ".../llm-providers/{providerId}" acts on an
// "llm-provider". Types match the ones semantic records use, so a route's basic
// record and its semantic record name a resource the same way.
//
// Every audited route whose path names a resource must find its collection here;
// TestAuditedRoutesNameTheirResource fails the build otherwise, so a new route makes
// someone choose its type rather than shipping a record with none.
var routeResourceTypes = map[string]string{
	"agents":                 ResourceAgent,
	"agent-kinds":            "agent-kind",
	"versions":               "agent-kind-version",
	"api-keys":               ResourceAPIKey,
	"builds":                 "build",
	"connections":            ResourceShadowConnection,
	"custom":                 "evaluator",
	"deployment-pipelines":   "deployment-pipeline",
	"deployments":            "deployment",
	"destinations":           ResourceEventDestination,
	"environments":           ResourceEnvironment,
	"findings":               ResourceShadowFinding,
	"gateways":               ResourceGateway,
	"git-secrets":            ResourceGitSecret,
	"groups":                 ResourceGroup,
	"identity-providers":     "identity-provider",
	"llm-provider-templates": "llm-provider-template",
	"llm-providers":          "llm-provider",
	"llm-proxies":            "llm-proxy",
	"mcp-configs":            "agent-config",
	"mcp-proxies":            "mcp-proxy",
	"model-configs":          "agent-config",
	"monitors":               "monitor",
	"projects":               "project",
	"roles":                  ResourceRole,
	"runs":                   "monitor-run",
	"scans":                  "shadow-scan",
	"scopes":                 "mcp-scope",
	"self-hosted-gateways":   ResourceGateway,
	"subscriptions":          ResourceEventSubscription,
	"tokens":                 ResourceGatewayToken,
	"users":                  ResourceUser,
}

// orgParam is the organization every org route is under; the record carries the org
// already, so it is never the resource.
const orgParam = "orgName"

// projectParam names the project a route is under.
const projectParam = "projName"

// environmentParams name the environment a route is under. When the route acts on
// something inside an environment, the environment goes in the record's environment
// field instead of being taken as the resource.
var environmentParams = map[string]bool{"envName": true, "envID": true, "environmentId": true}

// routeResource is the part of a route's path that names what it acts on.
type routeResource struct {
	// Param is the path parameter naming the resource; empty when the path names
	// none, as for a create on an org-level collection.
	Param string
	// Type is the resource type, from routeResourceTypes; empty when the collection
	// is not listed there.
	Type string
	// Environment is the path parameter naming the environment the resource is in,
	// when that is not the resource itself.
	Environment string
}

// resolveRouteResource picks the resource a route path names: its last path
// parameter other than the org, passing over an environment when something inside
// it comes later. A route under a resource with no parameter of its own, such as
// POST .../agents/{agentName}/builds, names that resource: the build is of that agent.
func resolveRouteResource(path string) routeResource {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	var res routeResource
	resourceAt, envAt := -1, -1
	for i := len(segments) - 1; i >= 0; i-- {
		name, ok := paramName(segments[i])
		switch {
		case !ok || name == orgParam:
		case environmentParams[name]:
			if envAt < 0 {
				envAt = i
			}
		case resourceAt < 0:
			resourceAt = i
		}
	}
	switch {
	case resourceAt >= 0:
		res.Param, _ = paramName(segments[resourceAt])
		res.Type = collectionType(segments, resourceAt)
		if envAt >= 0 {
			res.Environment, _ = paramName(segments[envAt])
		}
	case envAt >= 0:
		res.Param, _ = paramName(segments[envAt])
		res.Type = collectionType(segments, envAt)
	}
	return res
}

func paramName(segment string) (string, bool) {
	if len(segment) < 3 || segment[0] != '{' || segment[len(segment)-1] != '}' {
		return "", false
	}
	return strings.TrimSpace(segment[1 : len(segment)-1]), true
}

func collectionType(segments []string, paramAt int) string {
	if paramAt == 0 {
		return ""
	}
	return routeResourceTypes[segments[paramAt-1]]
}

// ApplyPath fills in what the request's path says about the record: the values of
// the route's path parameters, the project, the environment, and the resource the
// route acts on. value returns a path parameter's value, as http.Request.PathValue.
//
// Path values are names and IDs the caller put in the URL, never a body, so they
// are safe to record. Each field is filled only when the record has none, so a
// resource a handler named with Annotate, or one the emit site set, is kept.
// A value that parses as a UUID is the resource's ID; any other is its name.
func (m RouteMeta) ApplyPath(e *Event, value func(name string) string) {
	if value == nil || len(m.Params) == 0 {
		return
	}
	pairs := make([]string, 0, len(m.Params))
	for _, name := range m.Params {
		if v := value(name); v != "" {
			pairs = append(pairs, name+"="+v)
		}
	}
	if len(pairs) > 0 {
		if e.Details == nil {
			e.Details = map[string]any{}
		}
		if _, set := e.Details["pathParams"]; !set {
			e.Details["pathParams"] = pairs
		}
	}
	if e.ProjectName == "" {
		e.ProjectName = value(projectParam)
	}
	if e.Environment == "" && m.resource.Environment != "" {
		e.Environment = value(m.resource.Environment)
	}
	if e.ResourceType != "" || e.ResourceID != "" || e.ResourceName != "" || m.resource.Param == "" {
		return
	}
	v := value(m.resource.Param)
	if v == "" {
		return
	}
	e.ResourceType = m.resource.Type
	if _, err := uuid.Parse(v); err == nil {
		e.ResourceID = v
	} else {
		e.ResourceName = v
	}
}

// ResourceParam and ResourceType report the path parameter and resource type a
// route's records are given, for tests that check every route names one.
func (m RouteMeta) ResourceParam() string { return m.resource.Param }

// ResourceType is the type a route's records give the resource its path names.
func (m RouteMeta) ResourceType() string { return m.resource.Type }
