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

// Package docmeta holds what the documents' metadata carries beyond the Kubernetes standard fields. A document names
// the project it lives in with an annotation, not a field of its own.
package docmeta

import "strings"

// AnnotationProjectID is the annotation that names a document's project. Its value is the project's handle. It is
// the key platform-api and the gateway controller already use for the same purpose.
const AnnotationProjectID = "gateway.api-platform.wso2.com/project-id"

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
