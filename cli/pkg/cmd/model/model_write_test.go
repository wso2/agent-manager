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
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

func TestParseTargets(t *testing.T) {
	got, v := parseTargets([]string{"openai-main:gpt-4o-mini", " bedrock : anthropic.claude-v2:1 "})
	if len(v) != 0 {
		t.Fatalf("violations = %v", v)
	}
	want := []amsvc.ModelTarget{
		{Provider: "openai-main", Name: "gpt-4o-mini"},
		{Provider: "bedrock", Name: "anthropic.claude-v2:1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %+v", got)
	}
	for _, in := range []string{"nocolon", ":m", "p:", "provider=p,model=m"} {
		if _, v := parseTargets([]string{in}); len(v) != 1 || !strings.Contains(v[0], "must be <provider>:<model>") {
			t.Errorf("%q: violations = %v", in, v)
		}
	}
}

// Routing is set in a document, so a create of two targets is refused before
// any call.
func TestModelCreateRefusesTwoTargets(t *testing.T) {
	ios, out, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "chat", DisplayName: "Chat",
		Targets: []string{"openai-main:gpt-4o", "azure:gpt-4o"}}
	if err := runModelCreate(context.Background(), o); err == nil || !strings.Contains(out.String(), "amctl model init") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
}

// An update keeps the Model's routing, so a routed Model can change its
// targets; one without routing cannot get a second target.
func TestModelUpdateKeepsRouting(t *testing.T) {
	client, rec := newServer(t, map[string]reply{"GET /models/chat": {200, modelDoc()}, "PUT /models/chat": {200, modelDoc()}})
	ios, out, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat",
		Targets: []string{"openai-main:gpt-4o", "azure:gpt-4o"}, TargetsSet: true}
	if err := runModelUpdate(context.Background(), o); err != nil {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	routing := rec.body("PUT /models/chat")["spec"].(map[string]any)["routing"]
	if !reflect.DeepEqual(routing, viaJSON(t, modelDoc()["spec"].(map[string]any)["routing"])) {
		t.Errorf("routing = %v", routing)
	}

	doc := modelDoc()
	delete(doc["spec"].(map[string]any), "routing")
	client, rec = newServer(t, map[string]reply{"GET /models/chat": {200, doc}})
	ios, out, _ = testIO(true, false)
	o = &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat",
		Targets: []string{"openai-main:gpt-4o", "azure:gpt-4o"}, TargetsSet: true}
	if err := runModelUpdate(context.Background(), o); err == nil || !strings.Contains(out.String(), "needs routing") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	if len(rec.list()) != 1 {
		t.Errorf("calls = %v", rec.list())
	}
}

func TestListPaging(t *testing.T) {
	total := 120
	list := map[string]any{"count": 1, "list": []any{modelDoc()}, "pagination": map[string]any{"limit": 1, "offset": 60, "total": total}}
	eps := map[string]any{"count": 1, "list": []any{endpointDoc("partners", false)}, "pagination": map[string]any{"total": 2}}
	client, rec := newServer(t, map[string]reply{"GET /models": {200, list}, "GET /model-endpoints": {200, eps}})
	ios, _, errOut := testIO(false, false)
	page := cmdutil.Page{Limit: 1, Offset: 60}
	if err := runModelList(context.Background(), &ModelListOptions{IO: ios, Client: client, Scope: scope(), Page: page}); err != nil {
		t.Fatal(err)
	}
	if q := rec.query["GET /models"]; !strings.Contains(q, "limit=1") || !strings.Contains(q, "offset=60") {
		t.Errorf("query = %q", q)
	}
	if want := "Showing 61-61 of 120; use --offset 61 for more."; !strings.Contains(errOut.String(), want) {
		t.Errorf("stderr = %q", errOut)
	}
	ios, _, errOut = testIO(false, false)
	if err := runEndpointList(context.Background(), &EndpointListOptions{IO: ios, Client: client, Scope: scope(), Page: cmdutil.Page{Limit: 1}}); err != nil {
		t.Fatal(err)
	}
	if q := rec.query["GET /model-endpoints"]; !strings.Contains(q, "limit=1") || !strings.Contains(q, "offset=0") {
		t.Errorf("query = %q", q)
	}
	if !strings.Contains(errOut.String(), "Showing 1-1 of 2; use --offset 1 for more.") {
		t.Errorf("stderr = %q", errOut)
	}
	for _, p := range []cmdutil.Page{{Limit: 0}, {Limit: 101}, {Limit: 1, Offset: -1}} {
		ios, out, _ := testIO(true, false)
		if err := runModelList(context.Background(), &ModelListOptions{IO: ios, Client: noClient, Scope: scope(), Page: p}); err == nil || errCode(t, out.String()) != "INVALID_FLAG" {
			t.Errorf("model %+v: err = %v", p, err)
		}
		ios, out, _ = testIO(true, false)
		if err := runEndpointList(context.Background(), &EndpointListOptions{IO: ios, Client: noClient, Scope: scope(), Page: p}); err == nil || errCode(t, out.String()) != "INVALID_FLAG" {
			t.Errorf("endpoint %+v: err = %v", p, err)
		}
	}
}

// viaJSON is v as it reads back from a JSON body, so numbers compare as float64.
func viaJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// --target replaces the targets but keeps the routing, so a target the Model
// already has keeps the alias the routing names it by, and a target whose model
// name is already routed by gets an alias, as `amctl model init` gives one.
func TestKeepAliases(t *testing.T) {
	alias := func(s string) *string { return &s }
	old := []amsvc.ModelTarget{
		{Provider: "openai-main", Name: "gpt-4o", Alias: alias("primary")},
		{Provider: "azure", Name: "gpt-4o", Alias: alias("backup")},
	}
	aliases := func(ts []amsvc.ModelTarget) []string {
		var out []string
		for _, tg := range ts {
			a := ""
			if tg.Alias != nil {
				a = *tg.Alias
			}
			out = append(out, tg.Provider+":"+tg.Name+"="+a)
		}
		return out
	}
	for _, tc := range []struct {
		name    string
		targets []amsvc.ModelTarget
		want    []string
	}{
		{"kept targets keep their aliases; a new name needs none",
			[]amsvc.ModelTarget{{Provider: "openai-main", Name: "gpt-4o"}, {Provider: "azure", Name: "gpt-4o"}, {Provider: "openai-main", Name: "gpt-4o-mini"}},
			[]string{"openai-main:gpt-4o=primary", "azure:gpt-4o=backup", "openai-main:gpt-4o-mini="}},
		{"a new target whose name is taken gets one",
			[]amsvc.ModelTarget{{Provider: "openai-main", Name: "gpt-4o"}, {Provider: "my.vertex", Name: "gpt-4o"}, {Provider: "q", Name: "gpt-4o"}},
			[]string{"openai-main:gpt-4o=primary", "my.vertex:gpt-4o=", "q:gpt-4o=q-gpt-4o"}},
		{"a new target named like a kept alias gets one",
			[]amsvc.ModelTarget{{Provider: "x", Name: "primary"}, {Provider: "openai-main", Name: "gpt-4o"}},
			[]string{"x:primary=x-primary", "openai-main:gpt-4o=primary"}},
		{"no aliases on the Model leaves distinct names alone",
			[]amsvc.ModelTarget{{Provider: "a", Name: "m"}, {Provider: "b", Name: "n"}},
			[]string{"a:m=", "b:n="}},
	} {
		if got := aliases(keepAliases(old, tc.targets, nil)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := aliases(keepAliases(nil, []amsvc.ModelTarget{{Provider: "a", Name: "m"}, {Provider: "b.c", Name: "m"}}, nil)); !reflect.DeepEqual(got, []string{"a:m=", "b.c:m=b-c-m"}) {
		t.Errorf("no old targets: %v", got)
	}
	// A kept target routed by its bare name keeps it, even when a new target
	// with the same model name comes first: the new one gets the alias.
	bareOld := []amsvc.ModelTarget{{Provider: "openai-main", Name: "gpt-4o"}, {Provider: "azure", Name: "gpt-4o", Alias: alias("backup")}}
	newFirst := []amsvc.ModelTarget{{Provider: "vertex", Name: "gpt-4o"}, {Provider: "openai-main", Name: "gpt-4o"}, {Provider: "azure", Name: "gpt-4o"}}
	if got := aliases(keepAliases(bareOld, newFirst, nil)); !reflect.DeepEqual(got,
		[]string{"vertex:gpt-4o=vertex-gpt-4o", "openai-main:gpt-4o=", "azure:gpt-4o=backup"}) {
		t.Errorf("kept bare target: %v", got)
	}
	// Routing that names a removed target's alias keeps naming nothing: a new
	// target's generated alias steps around it, so the server refuses the stale
	// reference instead of routing it to the new target.
	removedOld := []amsvc.ModelTarget{{Provider: "a", Name: "m", Alias: alias("x-m")}, {Provider: "b", Name: "n", Alias: alias("primary")}}
	params := map[string]any{"targets": []any{map[string]any{"model": "x-m"}, map[string]any{"model": "primary"}}}
	reserved := routingNames(&amsvc.ModelRouting{Params: &params})
	if !reflect.DeepEqual(reserved, map[string]bool{"x-m": true, "primary": true}) {
		t.Errorf("routingNames: %v", reserved)
	}
	readded := []amsvc.ModelTarget{{Provider: "q", Name: "m"}, {Provider: "x", Name: "m"}, {Provider: "b", Name: "n"}}
	if got := aliases(keepAliases(removedOld, readded, reserved)); !reflect.DeepEqual(got,
		[]string{"q:m=", "x:m=x-m-2", "b:n=primary"}) {
		t.Errorf("removed target's alias: %v", got)
	}
	if len(routingNames(nil)) != 0 {
		t.Error("routingNames(nil) is not empty")
	}
}
