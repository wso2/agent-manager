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

// Package export reads resources from the Agent Manager API and composes the
// documents `amctl apply -f` reads, so a resource can be written to a file and
// applied back (to the same server or another) with no edits. A document keeps
// only what apply sends: server-assigned identity, timestamps and observed
// status are dropped, and every secret becomes a ${env:CHOREO_AM_*}
// placeholder because the server never returns one. The package sits beside
// pkg/apply, imports nothing from the command layer, and returns plain maps so
// callers choose how to render them.
package export

import (
	"regexp"
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
)

// Doc is one apply document in the generic form apply.Read produces.
type Doc = map[string]any

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// Placeholder returns the ${env:} reference that stands for a secret of the
// resource with the given handle. The variable name is derived, not chosen:
// CHOREO_AM_<HANDLE>_<PART>, uppercased with every non-alphanumeric as "_", so
// a user can predict it and `init` and `export` agree on it.
func Placeholder(handle, part string) string {
	return "${env:CHOREO_AM_" + strings.ToUpper(nonAlnum.ReplaceAllString(handle, "_")) + "_" + part + "}"
}

// document converts a typed server response into a Doc and strips what apply
// never sends: the server-assigned uid and creationTimestamp, any generation,
// and status. The project annotation is kept only when project is set (the
// resource lives in a project); org-level resources never carry it. An
// annotations map left empty is removed.
func document(v any, project string) (Doc, error) {
	d, err := apiutil.ToMap(v)
	if err != nil {
		return nil, err
	}
	delete(d, "status")
	meta, _ := d["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	for _, k := range []string{"uid", "creationTimestamp", "generation"} {
		delete(meta, k)
	}
	ann, _ := meta["annotations"].(map[string]any)
	delete(ann, apply.AnnotationProject)
	if project != "" {
		if ann == nil {
			ann = map[string]any{}
		}
		ann[apply.AnnotationProject] = project
	}
	if len(ann) == 0 {
		delete(meta, "annotations")
	} else {
		meta["annotations"] = ann
	}
	d["metadata"] = meta
	return d, nil
}

// specOf returns d's spec, creating it when absent so callers can set keys.
func specOf(d Doc) map[string]any {
	s, ok := d["spec"].(map[string]any)
	if !ok {
		s = map[string]any{}
		d["spec"] = s
	}
	return s
}

// redactAuth replaces the secret value of the auth block inside endpoint with
// a placeholder. The server returns the value only as ***REDACTED***, so the
// value cannot be recovered whatever it was; a plain value (a server that
// leaked one) is replaced the same way so a secret is never printed. An auth
// block with no value (type none) is left alone.
func redactAuth(endpoint any, placeholder string) {
	ep, _ := endpoint.(map[string]any)
	auth, _ := ep["auth"].(map[string]any)
	if v, ok := auth["value"].(string); ok && v != "" {
		auth["value"] = placeholder
	}
}
