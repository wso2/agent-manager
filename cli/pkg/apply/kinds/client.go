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

// Package kinds holds the apply handlers, one per document kind, that turn
// amp-2.x documents into Agent Manager API calls.
package kinds

import (
	"net/http"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// decodeInto, toMap, serverErr, firstErr, is2xx and isNotFound delegate to
// apiutil, which the exporter shares so both map the server the same way.
func decodeInto[T any](body map[string]any, out *T) error { return apiutil.DecodeInto(body, out) }

func toMap(v any) (map[string]any, error) { return apiutil.ToMap(v) }

func serverErr[E amsvc.ErrorResponse](resp *http.Response, errBody *E) clierr.CLIError {
	return apiutil.ServerErr(resp, errBody)
}

func firstErr(errs ...*amsvc.ErrorResponse) *amsvc.ErrorResponse { return apiutil.FirstErr(errs...) }

func is2xx(resp *http.Response) bool { return apiutil.Is2xx(resp) }

func isNotFound(resp *http.Response) bool { return apiutil.IsNotFound(resp) }

// documentBody returns a copy of the document body with its placement written
// into metadata.annotations: the project, and for agent-owned kinds the agent.
// The project can come from --project rather than the file, and POST routes
// carry no project query, so the body is the only place a create can learn it.
// d.Body is left untouched.
func documentBody(d apply.Doc) map[string]any {
	out := make(map[string]any, len(d.Body)+1)
	for k, v := range d.Body {
		out[k] = v
	}
	meta := map[string]any{}
	if m, ok := d.Body["metadata"].(map[string]any); ok {
		for k, v := range m {
			meta[k] = v
		}
	}
	ann := map[string]any{}
	if a, ok := meta["annotations"].(map[string]any); ok {
		for k, v := range a {
			ann[k] = v
		}
	}
	if d.Project != "" {
		ann[apply.AnnotationProject] = d.Project
	}
	if apply.AgentOwned(d.Kind) && d.Owner != "" {
		ann[apply.AnnotationAgent] = d.Owner
	}
	meta["annotations"] = ann
	out["metadata"] = meta
	return out
}
