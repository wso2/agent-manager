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
	"errors"
	"net/http"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func TestFlagErrors(t *testing.T) {
	violations := []string{
		"--name is required",
		"--build-type=buildpack requires --language",
	}
	err := FlagErrors(violations)
	if err == nil {
		t.Fatal("expected non-nil error")
	}

	// Must be a FlagError (exit code 2).
	var fe *FlagError
	if !errors.As(err, &fe) {
		t.Fatalf("expected *FlagError, got %T", err)
	}

	// Must unwrap to CLIError with InvalidFlag code.
	var ce clierr.CLIError
	if !errors.As(err, &ce) {
		t.Fatalf("expected clierr.CLIError, got %T", err)
	}
	if ce.Code != clierr.InvalidFlag {
		t.Errorf("code = %q, want %q", ce.Code, clierr.InvalidFlag)
	}

	// Message must contain each violation on its own line.
	wantMsg := "invalid flags\n    --name is required\n    --build-type=buildpack requires --language"
	if ce.Message != wantMsg {
		t.Errorf("message =\n%q\nwant\n%q", ce.Message, wantMsg)
	}

	// AdditionalData["details"] carries the structured list.
	details, ok := ce.AdditionalData["details"].([]string)
	if !ok {
		t.Fatalf("details type = %T, want []string", ce.AdditionalData["details"])
	}
	if len(details) != 2 {
		t.Fatalf("details len = %d, want 2", len(details))
	}
	if details[0] != violations[0] || details[1] != violations[1] {
		t.Errorf("details = %v, want %v", details, violations)
	}
}

// An operation of a module that is off answers 501 module_disabled: a feature
// this deployment doesn't have, not a server fault.
func TestErrorFromServerExplainsAModuleThatIsOff(t *testing.T) {
	err := ErrorFromServer[amsvc.ErrorResponse](&http.Response{StatusCode: http.StatusNotImplemented}, nil)
	if err.Code != clierr.FeatureUnavailable || !strings.Contains(err.Message, "not on in this deployment") {
		t.Errorf("err = %s %q, want %s about a module that is not on", err.Code, err.Message, clierr.FeatureUnavailable)
	}
}

// A 409 naming Models keeps its code, message and reason, and its Models as
// additionalData; one without them has no additionalData.
func TestConflictError(t *testing.T) {
	if ConflictError(nil) != nil {
		t.Fatal("nil conflict must give nil")
	}
	reason := "used by 1 Model"
	why := "no route"
	models := []struct {
		Model  string  `json:"model"`
		Reason *string `json:"reason,omitempty"`
	}{{Model: "chat", Reason: &why}}
	got := ConflictError(&amsvc.ModelEndpointConflictResponse{
		Code: "LLM_PROVIDER_USED_BY_MODELS", Message: "in use", Reason: &reason,
		AdditionalData: &amsvc.EndpointModels{Models: &models},
	})
	if got.Code != "LLM_PROVIDER_USED_BY_MODELS" || got.Message != "in use" || got.Reason == nil || *got.Reason != reason {
		t.Fatalf("got = %+v", got)
	}
	if got.AdditionalData == nil {
		t.Fatal("additionalData dropped")
	}
	list, _ := (*got.AdditionalData)["models"].([]interface{})
	if len(list) != 1 || list[0].(map[string]interface{})["model"] != "chat" || list[0].(map[string]interface{})["reason"] != why {
		t.Errorf("additionalData = %v", *got.AdditionalData)
	}
	if bare := ConflictError(&amsvc.ModelEndpointConflictResponse{Code: "C", Message: "m"}); bare.AdditionalData != nil || bare.Reason != nil {
		t.Errorf("bare = %+v", bare)
	}
}
