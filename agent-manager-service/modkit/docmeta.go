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

package modkit

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// AnnotationProjectID is the document annotation that names the project a document lives in. Its value is the
// project's handle. The key sits under the same domain as the documents' apiVersion, because the project is a
// control-plane concept, not a gateway one. The core and the modules share the document shape, so the key lives here
// with the rest of the contract.
const AnnotationProjectID = "ai-control-plane.choreolabs.com/project-id"

// AnnotationAgent is the document annotation that names the agent a document belongs to. Its value is the agent's
// name. Only kinds that live under an agent carry it; the others refuse it.
const AnnotationAgent = "ai-control-plane.choreolabs.com/agent"

// ProjectOf returns the project handle a document's annotations name, or "" when they name none.
func ProjectOf(annotations *map[string]string) string {
	return annotationOf(annotations, AnnotationProjectID)
}

// AgentOf returns the agent name a document's annotations name, or "" when they name none.
func AgentOf(annotations *map[string]string) string {
	return annotationOf(annotations, AnnotationAgent)
}

func annotationOf(annotations *map[string]string, key string) string {
	if annotations == nil {
		return ""
	}
	return strings.TrimSpace((*annotations)[key])
}

// ProjectAnnotations returns annotations that name the project, or nil for an empty handle.
func ProjectAnnotations(project string) *map[string]string {
	if project == "" {
		return nil
	}
	annotations := map[string]string{AnnotationProjectID: project}
	return &annotations
}

// AgentAnnotations returns annotations that name the project and the agent, leaving out an empty value, or nil when
// both are empty.
func AgentAnnotations(project, agent string) *map[string]string {
	annotations := map[string]string{}
	if project != "" {
		annotations[AnnotationProjectID] = project
	}
	if agent != "" {
		annotations[AnnotationAgent] = agent
	}
	if len(annotations) == 0 {
		return nil
	}
	return &annotations
}

// CheckAnnotations refuses annotations other than the project one and the extra keys a kind allows. Nothing stores
// the others, so accepting them would drop them silently and a document read back would differ from the one applied.
func CheckAnnotations(annotations *map[string]string, extra ...string) error {
	if annotations == nil {
		return nil
	}
	allowed := append([]string{AnnotationProjectID}, extra...)
	var unknown []string
	for k := range *annotations {
		if !slices.Contains(allowed, k) {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	if len(allowed) == 1 {
		return fmt.Errorf("metadata.annotations: %s not supported - the only annotation is %q",
			strings.Join(unknown, ", "), AnnotationProjectID)
	}
	quoted := make([]string, 0, len(allowed))
	for _, k := range allowed {
		quoted = append(quoted, fmt.Sprintf("%q", k))
	}
	return fmt.Errorf("metadata.annotations: %s not supported - the supported annotations are %s",
		strings.Join(unknown, ", "), strings.Join(quoted, ", "))
}
