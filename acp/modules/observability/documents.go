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

package observability

import (
	"fmt"
	"time"
)

// apiVersion is every document's apiVersion, as the core's.
const apiVersion = "ai-control-plane.choreolabs.com/v1"

// The kinds of the module's documents.
const (
	kindMonitor         = "Monitor"
	kindEvaluator       = "Evaluator"
	kindJudgeConnection = "JudgeConnection"
	kindPlane           = "ObservabilityPlane"
)

// singletonName is the metadata.name of a document an organization has only one of.
const singletonName = "default"

// DocumentMetadata is a document's metadata, as the core's.
type DocumentMetadata struct {
	Name              string            `json:"name"`
	UID               string            `json:"uid,omitempty"`
	CreationTimestamp *time.Time        `json:"creationTimestamp,omitempty"`
	Annotations       map[string]string `json:"annotations,omitempty"`
}

// Pagination is where a page sits in its list.
type Pagination struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
	Total  int `json:"total"`
}

// checkEnvelope refuses a document whose apiVersion or kind isn't the route's.
func checkEnvelope(version, kind, want string) error {
	if version != apiVersion {
		return badRequest(fmt.Sprintf("apiVersion must be %q, got %q", apiVersion, version))
	}
	if kind != want {
		return badRequest(fmt.Sprintf("kind must be %q on this route, got %q", want, kind))
	}
	return nil
}

// checkSingleton refuses metadata that names a document other than the organization's only one.
func checkSingleton(m *DocumentMetadata) error {
	if m != nil && m.Name != "" && m.Name != singletonName {
		return badRequest(fmt.Sprintf("metadata.name must be %q: the organization has only one", singletonName))
	}
	return nil
}

// annotationsOf is the annotations map a check takes, nil for none.
func annotationsOf(m map[string]string) *map[string]string {
	if m == nil {
		return nil
	}
	return &m
}

// deref is *p, or the zero value for nil.
func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
