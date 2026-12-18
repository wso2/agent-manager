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

package llmprovider

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

// defaultPage is what the --limit and --offset defaults parse to.
var defaultPage = cmdutil.Page{Limit: cmdutil.DefaultPageLimit}

func sampleListResponse() amsvc.LLMProviderListResponse {
	created := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	doc := amsvc.LlmProviderDocument{
		ApiVersion: amsvc.LlmProviderDocumentApiVersion("ai-control-plane.choreolabs.com/v1"),
		Kind:       amsvc.LlmProviderDocumentKindLlmProvider,
		Metadata:   amsvc.DocumentMetadata{Name: "openai", CreationTimestamp: &created},
		Spec:       amsvc.LlmProviderSpec{DisplayName: "OpenAI", Template: "openai"},
	}
	return amsvc.LLMProviderListResponse{List: []amsvc.LlmProviderDocument{doc}}
}

func TestList_SuccessJSON(t *testing.T) {
	io, out, _ := newTestIO(true)
	clientFn, captured, closeFn := newTestClient(t, http.StatusOK, sampleListResponse())
	defer closeFn()

	err := runList(context.Background(), &ListOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Page: defaultPage,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.method != "GET" {
		t.Errorf("method = %q, want GET", captured.method)
	}
	if captured.path != "/llm-providers" {
		t.Errorf("path = %q, want /llm-providers", captured.path)
	}
	env := decodeEnvelope(t, out.String())
	data := env["data"].(map[string]any)
	providers := data["list"].([]any)
	if len(providers) != 1 {
		t.Fatalf("list len = %d, want 1", len(providers))
	}
	first := providers[0].(map[string]any)
	if name := first["metadata"].(map[string]any)["name"]; name != "openai" {
		t.Errorf("metadata.name = %v, want openai", name)
	}
}

func TestList_RequestsPageSize50(t *testing.T) {
	io, _, _ := newTestIO(true)
	clientFn, captured, closeFn := newTestClient(t, http.StatusOK, sampleListResponse())
	defer closeFn()

	err := runList(context.Background(), &ListOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Page: defaultPage,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := captured.rawQuery; !strings.Contains(got, "limit=50") {
		t.Errorf("query = %q, want it to contain limit=50", got)
	}
}

func TestList_Table(t *testing.T) {
	io, out, _ := newTestIO(false)
	io.JSON = false
	clientFn, _, closeFn := newTestClient(t, http.StatusOK, sampleListResponse())
	defer closeFn()

	err := runList(context.Background(), &ListOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Page: defaultPage,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	for _, want := range []string{"openai", "OpenAI", "2026-11-01"} {
		if !strings.Contains(got, want) {
			t.Errorf("table output missing %q; got:\n%s", want, got)
		}
	}
}

func TestList_ServerError(t *testing.T) {
	io, out, _ := newTestIO(true)
	clientFn, _, closeFn := newTestClient(t, http.StatusInternalServerError, amsvc.ErrorResponse{
		Code:    "INTERNAL",
		Message: "boom",
	})
	defer closeFn()

	err := runList(context.Background(), &ListOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Page: defaultPage,
	})
	if err == nil {
		t.Fatal("expected error for 500")
	}
	env := decodeEnvelope(t, out.String())
	if _, ok := env["error"]; !ok {
		t.Fatalf("expected error envelope, got %v", env)
	}
}

func TestList_PagePassesThroughAndHintsMore(t *testing.T) {
	io, _, errOut := newTestIO(false)
	io.JSON = false
	resp := sampleListResponse()
	total := int32(30)
	resp.Pagination = &amsvc.Pagination{Total: &total}
	clientFn, captured, closeFn := newTestClient(t, http.StatusOK, resp)
	defer closeFn()

	err := runList(context.Background(), &ListOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Page: cmdutil.Page{Limit: 1, Offset: 10},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q := captured.rawQuery; !strings.Contains(q, "limit=1") || !strings.Contains(q, "offset=10") {
		t.Errorf("query = %q", q)
	}
	if want := "Showing 11-11 of 30; use --offset 11 for more."; !strings.Contains(errOut.String(), want) {
		t.Errorf("stderr = %q, want %q", errOut.String(), want)
	}
}

func TestList_RefusesBadPage(t *testing.T) {
	for _, p := range []cmdutil.Page{{Limit: 0}, {Limit: 101}, {Limit: 5, Offset: -1}} {
		io, out, _ := newTestIO(true)
		err := runList(context.Background(), &ListOptions{IO: io, Client: unreachableClient, Scope: baseScope(), Page: p})
		if err == nil {
			t.Fatalf("%+v: want a flag error", p)
		}
		if code := decodeEnvelope(t, out.String())["error"].(map[string]any)["code"]; code != clierr.InvalidFlag {
			t.Errorf("%+v: code = %v", p, code)
		}
	}
}
