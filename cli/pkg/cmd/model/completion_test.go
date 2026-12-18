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

package model

import (
	"bytes"
	"strings"
	"testing"
)

// complete runs cobra's hidden completion command and returns the candidates
// it prints, without the trailing directive line.
func complete(t *testing.T, client clientFn, args ...string) []string {
	t.Helper()
	root := testRoot(t, client)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs(append([]string{"__complete"}, args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line != "" && !strings.HasPrefix(line, ":") {
			got = append(got, strings.SplitN(line, "\t", 2)[0])
		}
	}
	return got
}

func TestNamesComplete(t *testing.T) {
	models := map[string]any{"count": 2, "list": []any{namedDoc("Model", "summarize"), namedDoc("Model", "chat")}}
	eps := map[string]any{"count": 2, "list": []any{endpointDoc("partners", false), endpointDoc("openai", true)}}
	providers := map[string]any{"count": 1, "list": []any{namedDoc("LlmProvider", "openai-main")}}
	client, rec := newServer(t, map[string]reply{
		"GET /models": {200, models}, "GET /model-endpoints": {200, eps}, "GET /llm-providers": {200, providers},
	})
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"model", "show", ""}, "chat summarize"},
		{[]string{"model", "deploy", ""}, "chat summarize"},
		{[]string{"model", "update", "chat", "--endpoints", ""}, "openai partners"},
		{[]string{"model", "create", "chat", "--target", ""}, "openai-main:"},
		{[]string{"model", "init", "chat", "--target", ""}, "openai-main:"},
		{[]string{"model", "list", "--provider", ""}, "openai-main"},
		{[]string{"model-endpoint", "delete", ""}, "openai partners"},
		{[]string{"model-endpoint", "export", ""}, "openai partners"},
		// Only the first argument is a name; a model name after ':' is not completed.
		{[]string{"model", "show", "chat", ""}, ""},
		{[]string{"model", "create", "chat", "--target", "openai-main:"}, ""},
	}
	for _, tc := range cases {
		if got := strings.Join(complete(t, client, tc.args...), " "); got != tc.want {
			t.Errorf("%v = %q, want %q", tc.args, got, tc.want)
		}
	}
	if q := rec.query["GET /models"]; q != "limit=100" {
		t.Errorf("models query = %q", q)
	}
}

// A failed list completes nothing instead of erroring.
func TestNamesCompleteNothingOnError(t *testing.T) {
	client, _ := newServer(t, map[string]reply{})
	if got := complete(t, client, "model", "show", ""); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

// namedDoc is a minimal document of kind with name.
func namedDoc(kind, name string) map[string]any {
	return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name}}
}
