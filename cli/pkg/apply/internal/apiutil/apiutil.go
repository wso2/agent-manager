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

// Package apiutil holds the response helpers shared by the apply handlers
// (pkg/apply/kinds) and the exporter (pkg/apply/export), so both map server
// errors and shape responses identically. It sits under pkg/apply because
// those leaf packages must not import cmdutil.
package apiutil

import (
	"encoding/json"
	"fmt"
	"net/http"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// DecodeInto converts a decoded YAML document (or a part of one) into the
// generated request type by a JSON round trip, so the API's own field names
// and validation tags apply.
func DecodeInto[T any](body map[string]any, out *T) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode document: %w", err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return clierr.Newf(clierr.Validation, "document does not match the API schema: %v", err)
	}
	return nil
}

// ToMap converts an API response into the generic map form documents use, so
// apply.Diff can compare a file against what the server returned.
func ToMap(v any) (map[string]any, error) {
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

// ServerErr maps an error response to a clierr.CLIError the same way
// cmdutil.ErrorFromServer does. It mirrors it here because pkg/apply must not
// import cmdutil. A 501 becomes FeatureUnavailable so the engine can stop.
func ServerErr[E amsvc.ErrorResponse](resp *http.Response, errBody *E) clierr.CLIError {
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

// FirstErr returns the first non-nil error body, since oapi-codegen fills only
// the field matching the response status.
func FirstErr(errs ...*amsvc.ErrorResponse) *amsvc.ErrorResponse {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// Is2xx reports whether resp is a success status.
func Is2xx(resp *http.Response) bool {
	return resp != nil && resp.StatusCode >= 200 && resp.StatusCode < 300
}

// IsNotFound reports whether resp is a 404.
func IsNotFound(resp *http.Response) bool {
	return resp != nil && resp.StatusCode == http.StatusNotFound
}

// IsNotImplemented reports whether resp is a 501, which the API answers for a
// route whose module is switched off in this deployment.
func IsNotImplemented(resp *http.Response) bool {
	return resp != nil && resp.StatusCode == http.StatusNotImplemented
}

// NextPage reports where the next list page starts and whether to read it.
// got is the number of rows the page returned and fresh how many of them the
// caller had not seen before. A short page does not end a list: the server
// drops a row that vanished while it filled the page in, so a page can come
// back short with more rows after it. pagination.count is no help either: the
// server's code fills it with the number of matching rows, but the API
// documents it as the size of the page (and a live server returned no total),
// so neither reading is relied on. The list ends at a page with nothing new,
// which is an empty page on a server that honours offset, and also stops the
// walk on one that ignores it. The next page starts after the rows returned.
func NextPage(offset, got, fresh int) (int, bool) {
	return offset + got, fresh > 0
}

// ConflictErr narrows a 409 that may name Models (LLM_PROVIDER_USED_BY_MODELS and the model endpoint conflicts) to the
// generic error body, keeping its code, message and reason, and the Models as additionalData.
func ConflictErr(c *amsvc.ModelEndpointConflictResponse) *amsvc.ErrorResponse {
	if c == nil {
		return nil
	}
	e := &amsvc.ErrorResponse{Code: c.Code, Message: c.Message, Reason: c.Reason}
	if c.AdditionalData != nil {
		if raw, err := json.Marshal(c.AdditionalData); err == nil {
			var data map[string]interface{}
			if json.Unmarshal(raw, &data) == nil {
				e.AdditionalData = &data
			}
		}
	}
	return e
}
