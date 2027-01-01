// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package events

import (
	"encoding/json"
	"slices"
	"strings"
)

// Data fields of the resources several event types report.
var (
	projectData   = []string{"uuid", "name", "displayName", "description", "deploymentPipeline", "createdAt"}
	mcpServerData = []string{
		"id", "name", "description", "version", "projectName", "inCatalog", "createdBy", "createdAt", "updatedAt",
	}
	llmProviderData = []string{
		"uuid", "id", "name", "description", "version", "template", "status", "inCatalog", "createdBy", "createdAt", "updatedAt",
	}
	environmentData = []string{
		"id", "name", "displayName", "description", "isolationTier", "isProduction", "createdAt", "updatedAt",
	}
	pipelineData         = []string{"name", "displayName", "description", "createdAt"}
	evaluatorData        = []string{"id", "identifier", "displayName", "description", "version", "provider", "level", "type", "tags"}
	agentKindVersionData = []string{
		"version", "buildName", "imageId", "sourceAgentName", "sourceProjectName", "agentSubType", "createdAt",
	}
	roleData  = []string{"id", "name", "description", "isReadOnly"}
	groupData = []string{"id", "name", "description"}
	agentData = []string{
		"uuid", "name", "displayName", "description", "projectName", "status", "agentType.type", "agentType.subType",
		"provisioning.type", "kindName", "kindVersion", "createdBy.id", "createdBy.display", "createdAt",
	}
	monitorData = []string{
		"id", "name", "displayName", "description", "type", "projectName", "agentName", "environmentName", "status",
		"evaluators.identifier", "evaluators.displayName", "intervalMinutes", "samplingRate", "nextRunTime",
		"traceStart", "traceEnd", "latestRun.id", "latestRun.status", "createdAt",
	}
	monitorRunData = []string{
		"monitor.id", "monitor.name", "monitor.displayName", "monitor.type",
		"run.id", "run.name", "run.status", "run.traceStart", "run.traceEnd", "run.startedAt", "run.completedAt",
	}
)

// dataFields defines the data each event type carries: identifiers, names,
// versions, status and a short summary, never a resource's full settings.
// Every catalog type has an entry; nil means the type carries no data.
//
// A response field not listed here never reaches an event, so extending an
// API response does not change what subscribers are sent. Fields may be
// added; removing or renaming one breaks subscribers. docs/events.md lists
// them for subscribers: keep it in step.
//
// A dot steps into an object, or into each object of a list. A listed field
// must hold a plain value or a list of them; an object there is dropped, so a
// field that grows into one does not bring its contents along. ".*" takes
// every plain value of an object whose keys are not fixed.
var dataFields = map[string][]string{
	// Org
	"project.created":             projectData,
	"project.deleted":             nil,
	"mcp_server.created":          mcpServerData,
	"mcp_server.updated":          mcpServerData,
	"mcp_server.deleted":          nil,
	"llm_provider.created":        llmProviderData,
	"llm_provider.updated":        llmProviderData,
	"llm_provider.deleted":        nil,
	"llm_provider.deployed":       {"deploymentId", "name", "artifactId", "gatewayId", "status", "statusReason", "createdAt", "updatedAt"},
	"llm_provider.undeployed":     {"message"},
	"environment.created":         environmentData,
	"environment.updated":         environmentData,
	"environment.deleted":         nil,
	"gateway.created":             nil,
	"gateway.updated":             {"uuid", "name", "displayName", "gatewayType", "hosting", "region", "isCritical", "status", "createdAt", "updatedAt"},
	"gateway.deleted":             nil,
	"deployment_pipeline.created": pipelineData,
	"deployment_pipeline.updated": pipelineData,
	"deployment_pipeline.deleted": nil,
	"evaluator.created":           evaluatorData,
	"evaluator.updated":           evaluatorData,
	"evaluator.deleted":           nil,
	"agent_kind.version_added":    agentKindVersionData,
	"agent_kind.updated":          {"uuid", "name", "displayName", "description", "kind", "latestVersion", "createdAt", "updatedAt"},
	"agent_kind.deleted":          nil,
	"git_secret.created":          nil,
	"git_secret.deleted":          nil,
	"user.invited":                nil,
	"user.created":                nil,
	"user.deleted":                nil,
	"role.created":                roleData,
	"role.updated":                roleData,
	"role.deleted":                nil,
	"group.created":               groupData,
	"group.updated":               groupData,
	"group.deleted":               nil,

	// Project
	"project.updated": projectData,
	"agent.created":   agentData,
	"agent.deleted":   {"warnings.code", "warnings.message"},

	// Agent
	"agent.updated":                  agentData,
	"agent.build_parameters_updated": agentData,
	"agent.kind_published":           agentKindVersionData,
	"agent.build_triggered":          {"buildId", "buildName", "projectName", "agentName", "status", "imageId", "startedAt", "endedAt"},
	"agent.configuration_updated":    {"replicas"},
	"agent.deployed":                 {"agentName", "projectName", "environment", "imageId"},
	"agent.promoted":                 {"agentName", "projectName", "sourceEnvironment", "targetEnvironment"},
	"agent.deployment_state_changed": {"message", "environment", "state"},
	"agent.api_key_created":          {"name"},
	"agent.api_key_rotated":          {"name"},
	"agent.api_key_revoked":          nil,
	"monitor.created":                monitorData,
	"monitor.updated":                monitorData,
	"monitor.deleted":                nil,
	"monitor.started":                monitorData,
	"monitor.stopped":                monitorData,
	"monitor.rerun_requested": {
		"id", "monitorName", "status", "evaluators.identifier", "evaluators.displayName",
		"traceStart", "traceEnd", "startedAt", "completedAt",
	},
	TypeMonitorRunSucceeded: slices.Concat(monitorRunData, []string{
		"scores.evaluator", "scores.identifier", "scores.level", "scores.count", "scores.skippedCount", "scores.aggregations.*",
	}),
	TypeMonitorRunFailed: slices.Concat(monitorRunData, []string{"run.error"}),
}

// anyField stands for every key of an object whose value is a number, or null
// for a number there is none of. The keys are not known here, so text under
// them is not either.
const anyField = "*"

// fieldTree is a type's fields as nested sets; a leaf has no children.
type fieldTree map[string]fieldTree

var dataFieldTrees = func() map[string]fieldTree {
	trees := make(map[string]fieldTree, len(dataFields))
	for name, paths := range dataFields {
		root := fieldTree{}
		for _, path := range paths {
			node := root
			for key := range strings.SplitSeq(path, ".") {
				if node[key] == nil {
					node[key] = fieldTree{}
				}
				node = node[key]
			}
		}
		trees[name] = root
	}
	return trees
}()

// SelectData returns the part of data that the event type eventType is
// defined to carry, or nil when nothing of it is.
func SelectData(eventType string, data map[string]any) map[string]any {
	fields := dataFieldTrees[eventType]
	if len(fields) == 0 || len(data) == 0 {
		return nil
	}
	// Reduce Go values to their JSON form, which is what the fields name.
	raw, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil
	}
	return fields.object(decoded)
}

func (t fieldTree) object(in map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range in {
		sub, ok := t[key]
		if !ok {
			if sub, ok = t[anyField]; !ok || !isNumberOrNull(value) {
				continue
			}
		}
		if selected, ok := sub.value(value); ok {
			out[key] = selected
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isNumberOrNull(v any) bool {
	_, number := v.(float64)
	return number || v == nil
}

// value selects from one value, reporting false when it is not of the kind
// the definition expects or nothing of it is kept.
func (t fieldTree) value(v any) (any, bool) {
	switch v := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			return nil, false
		}
		out := t.object(v)
		return out, out != nil
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			if selected, ok := t.value(item); ok {
				out = append(out, selected)
			}
		}
		return out, len(out) > 0 || len(v) == 0
	default:
		return v, len(t) == 0
	}
}
