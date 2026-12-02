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
	"sort"
	"strings"
)

// AnnotationProjectID is the document annotation that names the project a document lives in. Its value is the
// project's handle. The key sits under the same domain as the documents' apiVersion, because the project is a
// control-plane concept, not a gateway one. The core and the modules share the document shape, so the key lives here
// with the rest of the contract.
const AnnotationProjectID = "ai-control-plane.choreolabs.com/project-id"

// ProjectOf returns the project handle a document's annotations name, or "" when they name none.
func ProjectOf(annotations *map[string]string) string {
	if annotations == nil {
		return ""
	}
	return strings.TrimSpace((*annotations)[AnnotationProjectID])
}

// ProjectAnnotations returns annotations that name the project, or nil for an empty handle.
func ProjectAnnotations(project string) *map[string]string {
	if project == "" {
		return nil
	}
	annotations := map[string]string{AnnotationProjectID: project}
	return &annotations
}

// CheckAnnotations refuses annotations other than the project one. Nothing stores the others, so accepting them
// would drop them silently and a document read back would differ from the one applied.
func CheckAnnotations(annotations *map[string]string) error {
	if annotations == nil {
		return nil
	}
	var unknown []string
	for k := range *annotations {
		if k != AnnotationProjectID {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("metadata.annotations: %s not supported - the only annotation is %q",
		strings.Join(unknown, ", "), AnnotationProjectID)
}
