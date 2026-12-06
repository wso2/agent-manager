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

package cmdutil

import "strings"

// AnnotationProjectID is the document annotation that names the project a project-scoped kind lives in.
// The value is the project's handle.
const AnnotationProjectID = "ai-control-plane.choreolabs.com/project-id"

// ProjectAnnotations returns the annotations that place a document in project, or nil for an empty name.
func ProjectAnnotations(project string) *map[string]string {
	if strings.TrimSpace(project) == "" {
		return nil
	}
	return &map[string]string{AnnotationProjectID: project}
}

// AnnotationAgent is the document annotation that names the agent an agent-scoped kind (AgentModelConfig,
// AgentMcpConfig) belongs to. The value is the agent's handle (agentName in the request path, not its display
// name) and must match it.
const AnnotationAgent = "ai-control-plane.choreolabs.com/agent"

// AgentAnnotations returns the annotations that place a document in project under agent. An empty value is left
// out, and the result is nil when both are empty.
func AgentAnnotations(project, agent string) *map[string]string {
	annotations := map[string]string{}
	if strings.TrimSpace(project) != "" {
		annotations[AnnotationProjectID] = project
	}
	if strings.TrimSpace(agent) != "" {
		annotations[AnnotationAgent] = agent
	}
	if len(annotations) == 0 {
		return nil
	}
	return &annotations
}

// ProjectOf returns the project named by a document's annotations, or "" when it names none.
func ProjectOf(annotations *map[string]string) string {
	if annotations == nil {
		return ""
	}
	return strings.TrimSpace((*annotations)[AnnotationProjectID])
}
