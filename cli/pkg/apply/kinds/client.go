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
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// decodeInto converts a decoded YAML document (or a part of one) into the
// generated request type by a JSON round trip, so the API's own field names
// and validation tags apply.
func decodeInto[T any](body map[string]any, out *T) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode document: %w", err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return clierr.Newf(clierr.Validation, "document does not match the API schema: %v", err)
	}
	return nil
}

// toMap converts an API response into the generic map form documents use, so
// apply.Diff can compare a file against what the server returned.
func toMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode response: %w", err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return out, nil
}

// serverErr maps an error response to a clierr.CLIError the same way
// cmdutil.ErrorFromServer does. It is copied here because pkg/apply must not
// import cmdutil. A 501 becomes FeatureUnavailable so the engine can stop.
func serverErr[E amsvc.ErrorResponse](resp *http.Response, errBody *E) clierr.CLIError {
	var body *amsvc.ErrorResponse
	if errBody != nil {
		b := amsvc.ErrorResponse(*errBody)
		body = &b
	}
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if status == http.StatusNotImplemented {
		return clierr.CLIError{
			Status:         status,
			Code:           clierr.FeatureUnavailable,
			Message:        "the module serving this operation is not on in this deployment",
			AdditionalData: map[string]any{},
		}
	}
	if body == nil {
		if status == http.StatusUnauthorized {
			return clierr.CLIError{
				Status:         status,
				Code:           clierr.Unauthorized,
				Message:        "authentication required, try: amctl login",
				AdditionalData: map[string]any{},
			}
		}
		return clierr.CLIError{
			Status:         status,
			Code:           clierr.ServerInvalid,
			Message:        fmt.Sprintf("server returned %d with no JSON body", status),
			AdditionalData: map[string]any{},
		}
	}
	additional := map[string]any{}
	if body.AdditionalData != nil {
		additional = *body.AdditionalData
	}
	return clierr.CLIError{
		Status:         status,
		Code:           body.Code,
		Message:        body.Message,
		Reason:         body.Reason,
		AdditionalData: additional,
	}
}

// firstErr returns the first non-nil error body, since oapi-codegen fills only
// the field matching the response status.
func firstErr(errs ...*amsvc.ErrorResponse) *amsvc.ErrorResponse {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// is2xx reports whether resp is a success status.
func is2xx(resp *http.Response) bool {
	return resp != nil && resp.StatusCode >= 200 && resp.StatusCode < 300
}

// isNotFound reports whether resp is a 404.
func isNotFound(resp *http.Response) bool {
	return resp != nil && resp.StatusCode == http.StatusNotFound
}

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
