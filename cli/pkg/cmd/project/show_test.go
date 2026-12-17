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

package project

import (
	"context"
	"net/http"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func TestGet_Success(t *testing.T) {
	io, out, _ := newTestIO(true)
	clientFn, captured, closeFn := newTestClient(t, http.StatusOK, projectDoc("alpha", "Alpha"))
	defer closeFn()

	err := runShow(context.Background(), &ShowOptions{
		IO: io, Client: clientFn, Org: "acme", Scope: baseScope(), ProjectName: "alpha",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !captured.called {
		t.Fatal("server should have been called")
	}
	if captured.path != "/projects/alpha" {
		t.Errorf("path = %q, want /projects/alpha", captured.path)
	}
	env := decodeEnvelope(t, out.String())
	if got := dataName(env); got != "alpha" {
		t.Errorf("metadata.name = %v, want alpha", got)
	}
}

func TestGet_NotFound(t *testing.T) {
	io, out, _ := newTestIO(true)
	reason := "not found"
	clientFn, _, closeFn := newTestClient(t, http.StatusNotFound, amsvc.ErrorResponse{
		Code:    "PROJECT_NOT_FOUND",
		Message: "Project 'nope' not found",
		Reason:  &reason,
	})
	defer closeFn()

	err := runShow(context.Background(), &ShowOptions{
		IO: io, Client: clientFn, Org: "acme", Scope: baseScope(), ProjectName: "nope",
	})
	if err == nil {
		t.Fatal("expected error for 404")
	}
	env := decodeEnvelope(t, out.String())
	errBody := env["error"].(map[string]any)
	if errBody["code"] != "PROJECT_NOT_FOUND" {
		t.Errorf("code = %v, want PROJECT_NOT_FOUND", errBody["code"])
	}
}

func TestGet_EmptyName(t *testing.T) {
	io, out, _ := newTestIO(true)

	err := runShow(context.Background(), &ShowOptions{
		IO: io, Client: unreachableClient, Org: "acme", Scope: baseScope(), ProjectName: "",
	})
	if err == nil {
		t.Fatal("expected error for empty name")
	}
	env := decodeEnvelope(t, out.String())
	errBody := env["error"].(map[string]any)
	if errBody["code"] != clierr.InvalidFlag {
		t.Errorf("code = %v, want %s", errBody["code"], clierr.InvalidFlag)
	}
}
