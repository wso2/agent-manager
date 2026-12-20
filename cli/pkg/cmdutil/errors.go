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

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clients/observersvc"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// FlagError marks an error as a user-facing flag/argument problem. Wrapped via
// errors.As, it lets amcmd.Main distinguish "user typed bad flags" (exit 2)
// from runtime/server failures (exit 1). The inner clierr.CLIError keeps the
// JSON envelope contract — code stays clierr.InvalidFlag.
type FlagError struct {
	inner clierr.CLIError
}

func (e *FlagError) Error() string { return e.inner.Error() }
func (e *FlagError) Unwrap() error { return e.inner }

// FlagErrorf builds a *FlagError with code = clierr.InvalidFlag.
func FlagErrorf(format string, args ...any) error {
	return &FlagError{inner: clierr.Newf(clierr.InvalidFlag, format, args...)}
}

// FlagErrorWrap promotes an arbitrary error (typically from cobra's
// SetFlagErrorFunc) into a *FlagError so amcmd.Main can detect it.
func FlagErrorWrap(err error) error {
	var cli clierr.CLIError
	if errors.As(err, &cli) {
		return &FlagError{inner: cli}
	}
	return &FlagError{inner: clierr.Newf(clierr.InvalidFlag, "%v", err)}
}

// FlagErrors builds a single *FlagError from multiple validation violations.
// The message is newline-delimited for text rendering; AdditionalData["details"]
// carries the structured list for JSON consumers.
func FlagErrors(violations []string) error {
	return FlagErrorsHeader("invalid flags", violations)
}

// FlagErrorsHeader is FlagErrors with a custom first-line header, for
// violation sets that aren't about flag usage (e.g. an invalid agent spec).
func FlagErrorsHeader(header string, violations []string) error {
	var buf strings.Builder
	buf.WriteString(header)
	for _, v := range violations {
		buf.WriteString("\n    ")
		buf.WriteString(v)
	}
	inner := clierr.New(clierr.InvalidFlag, buf.String())
	inner.AdditionalData["details"] = violations
	return &FlagError{inner: inner}
}

// ServerError is the error body of the API, the core's operations and every
// module's alike.
type ServerError interface {
	amsvc.ErrorResponse
}

// ErrorFromServer converts an oapi-codegen response and decoded ErrorResponse
// into a clierr.CLIError. body may be nil when the server returned a non-JSON
// error body.
func ErrorFromServer[E ServerError](httpResp *http.Response, errBody *E) clierr.CLIError {
	var body *amsvc.ErrorResponse
	if errBody != nil {
		b := amsvc.ErrorResponse(*errBody)
		body = &b
	}
	status := 0
	if httpResp != nil {
		status = httpResp.StatusCode
	}
	if status == http.StatusNotImplemented {
		// 501 module_disabled: the operation's module is off on this server.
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

// FirstNonNil returns the first non-nil ErrorResponse, used to pick whichever
// of the typed error variants oapi-codegen populated for a given response.
func FirstNonNil[E ServerError](errs ...*E) *E {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// TracesErrorFromResponse converts an error from observability-controller
// into a CLIError; a request that never reached it says it is not
// reachable.
func TracesErrorFromResponse(err error) clierr.CLIError {
	var herr *observersvc.HTTPError
	if !errors.As(err, &herr) {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			return clierr.CLIError{
				Code:           clierr.Transport,
				Message:        fmt.Sprintf("observability-controller is not reachable (is the observability data plane running?): %v", uerr.Err),
				AdditionalData: map[string]any{},
			}
		}
		return ObserverErrorFromResponse(err)
	}
	e := ObserverErrorFromResponse(err)
	if herr.Body == nil || herr.Body.Message == "" {
		e.Message = fmt.Sprintf("observability-controller returned %d", herr.StatusCode)
	}
	return e
}

// ObserverErrorFromResponse converts an observersvc error into a CLIError.
// Non-HTTP errors map to clierr.Transport.
func ObserverErrorFromResponse(err error) clierr.CLIError {
	var herr *observersvc.HTTPError
	if !errors.As(err, &herr) {
		return clierr.CLIError{
			Code:           clierr.Transport,
			Message:        err.Error(),
			AdditionalData: map[string]any{},
		}
	}
	code := clierr.ServerError
	switch herr.StatusCode {
	case http.StatusUnauthorized:
		code = clierr.Unauthorized
	case http.StatusForbidden:
		code = clierr.Forbidden
	case http.StatusNotFound:
		code = clierr.NotFound
	case http.StatusBadRequest:
		code = clierr.Validation
	}
	msg := fmt.Sprintf("the trace service returned %d", herr.StatusCode)
	if herr.Body != nil && herr.Body.Message != "" {
		msg = herr.Body.Message
	}
	return clierr.CLIError{
		Status:         herr.StatusCode,
		Code:           code,
		Message:        msg,
		AdditionalData: map[string]any{},
	}
}

// ConflictError narrows a 409 that may name Models (LLM_PROVIDER_USED_BY_MODELS and the model endpoint conflicts) to the
// generic error body, keeping its code, message and reason, and the Models as additionalData.
func ConflictError(c *amsvc.ModelEndpointConflictResponse) *amsvc.ErrorResponse {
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
