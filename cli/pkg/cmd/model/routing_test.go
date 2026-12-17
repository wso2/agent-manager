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
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

func strp(s string) *string { return &s }

func TestParseTargetsBothForms(t *testing.T) {
	got, v := parseTargets([]string{
		"openai-main:gpt-4o-mini",
		"bedrock:anthropic.claude-v2:1",
		"provider=azure,model=gpt-4o,alias=az",
		" provider = openai-main , model = gpt-4o ",
		"model=x=y,provider=p",
	})
	if len(v) != 0 {
		t.Fatalf("violations = %v", v)
	}
	want := []amsvc.ModelTarget{
		{Provider: "openai-main", Name: "gpt-4o-mini"},
		{Provider: "bedrock", Name: "anthropic.claude-v2:1"},
		{Provider: "azure", Name: "gpt-4o", Alias: strp("az")},
		{Provider: "openai-main", Name: "gpt-4o"},
		{Provider: "p", Name: "x=y"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %+v", got)
	}
}

func TestParseTargetsRefusals(t *testing.T) {
	cases := map[string]string{
		"nocolon":                         "must be <provider>:<model> or provider=",
		":m":                              "must be <provider>:<model>",
		"p:":                              "must be <provider>:<model>",
		"provider=p,model=m,weight=3":     `"weight=3" is not one of provider, model, alias`,
		"provider=p,model=m,alias":        `"alias" is not one of`,
		"provider=p,model=":               "model is empty",
		"provider=p,provider=q,model=m":   "gives provider twice",
		"provider=p,alias=a":              "needs provider= and model=",
		"alias=a,model=m":                 "needs provider= and model=",
		"provider=p,model=m,alias=a,b=c":  `"b=c" is not one of`,
		"provider=p, model=m, alias=a,,x": `"" is not one of`,
	}
	for in, want := range cases {
		_, v := parseTargets([]string{in})
		if len(v) != 1 || !strings.Contains(v[0], want) {
			t.Errorf("%q: violations = %v, want %q", in, v, want)
		}
	}
}

func TestParseRouting(t *testing.T) {
	for in, want := range map[string][2]string{
		"model-round-robin":     {"model-round-robin", "v1"},
		"my-router@v0":          {"my-router", "v0"},
		" custom @ v2 ":         {"custom", "v2"},
		"model-weighted-rr@v1 ": {"model-weighted-rr", "v1"},
	} {
		name, version, msg := parseRouting(in)
		if msg != "" || name != want[0] || version != want[1] {
			t.Errorf("%q: %q %q %q", in, name, version, msg)
		}
	}
	for in, want := range map[string]string{"": "needs a policy name", "@v1": "needs a policy name", "rr@": "empty version"} {
		if _, _, msg := parseRouting(in); !strings.Contains(msg, want) {
			t.Errorf("%q: msg = %q", in, msg)
		}
	}
}

func TestParseRoutingParams(t *testing.T) {
	dir := t.TempDir()
	jsonFile := filepath.Join(dir, "w.json")
	yamlFile := filepath.Join(dir, "w.yaml")
	if err := os.WriteFile(jsonFile, []byte(`{"models": [{"model": "a", "weight": 3}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yamlFile, []byte("models:\n  - model: a\n    weight: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"models": []interface{}{map[string]interface{}{"model": "a", "weight": 3}}}
	for _, in := range []string{`{"models": [{"model": "a", "weight": 3}]}`, "@" + jsonFile, "@" + yamlFile} {
		got, msg := parseRoutingParams(in)
		if msg != "" || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, msg %q", in, got, msg)
		}
	}
	for in, want := range map[string]string{
		"[1, 2]":                         "must be an object",
		"weights":                        "must be an object",
		`{"models": [`:                   "not valid JSON or YAML",
		"@" + filepath.Join(dir, "none"): "--routing-params: read",
	} {
		if _, msg := parseRoutingParams(in); !strings.Contains(msg, want) {
			t.Errorf("%q: msg = %q, want %q", in, msg, want)
		}
	}
}

func TestModelCreateWeightedRouting(t *testing.T) {
	client, rec := newServer(t, map[string]reply{"POST /models": {201, modelDoc()}})
	ios, _, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", DisplayName: "Chat",
		Targets: []string{"provider=openai-main,model=gpt-4o,alias=primary", "provider=azure,model=gpt-4o,alias=azure"},
		Routing: "model-weighted-round-robin@v1", RoutingSet: true,
		RoutingParams: `{"models": [{"model": "primary", "weight": 3}, {"model": "azure", "weight": 1}]}`, RoutingParamsSet: true}
	if err := runModelCreate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	spec := rec.body("POST /models")["spec"].(map[string]any)
	wantTargets := []any{
		map[string]any{"provider": "openai-main", "name": "gpt-4o", "alias": "primary"},
		map[string]any{"provider": "azure", "name": "gpt-4o", "alias": "azure"},
	}
	wantRouting := map[string]any{
		"policy": map[string]any{"name": "model-weighted-round-robin", "version": "v1"},
		"params": map[string]any{"models": []any{map[string]any{"model": "primary", "weight": float64(3)}, map[string]any{"model": "azure", "weight": float64(1)}}},
	}
	if !reflect.DeepEqual(spec["targets"], wantTargets) || !reflect.DeepEqual(spec["routing"], wantRouting) {
		t.Errorf("spec = %v", spec)
	}
}

// Any policy name goes to the server, which says which routers it serves.
func TestModelCreateRoutingNameIsTheServers(t *testing.T) {
	client, rec := newServer(t, map[string]reply{"POST /models": {400, errBody("VALIDATION",
		`spec.routing.policy.name "my-router" is not a supported router; use model-round-robin or model-weighted-round-robin`)}})
	ios, out, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", DisplayName: "Chat", Targets: []string{"p:m"},
		Routing: "my-router@v0", RoutingSet: true}
	if err := runModelCreate(context.Background(), o); err == nil || !strings.Contains(out.String(), "is not a supported router") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	if r := rec.body("POST /models")["spec"].(map[string]any)["routing"].(map[string]any)["policy"]; !reflect.DeepEqual(r, map[string]any{"name": "my-router", "version": "v0"}) {
		t.Errorf("policy = %v", r)
	}
}

func TestModelWriteRoutingValidation(t *testing.T) {
	cases := []struct {
		o      ModelWriteOptions
		create bool
		want   string
	}{
		{ModelWriteOptions{DisplayName: "C", Targets: []string{"p:m"}, RoutingParams: "{}", RoutingParamsSet: true}, true, "--routing-params needs --routing"},
		{ModelWriteOptions{Routing: "none", RoutingSet: true, RoutingParams: "{}", RoutingParamsSet: true}, false, "cannot be given with --routing none"},
		{ModelWriteOptions{DisplayName: "C", Targets: []string{"p:m"}, Routing: "rr@", RoutingSet: true}, true, "empty version"},
		{ModelWriteOptions{DisplayName: "C", Targets: []string{"p:m"}, Routing: "rr", RoutingSet: true, RoutingParams: "[]", RoutingParamsSet: true}, true, "must be an object"},
		{ModelWriteOptions{DisplayName: "C", Targets: []string{"p:m"}, Routing: "none", RoutingSet: true, RoutingParams: "{}", RoutingParamsSet: true}, true, "cannot be given with --routing none"},
		{ModelWriteOptions{DisplayName: "C", Targets: []string{"p:m"}, Routing: "@v1", RoutingSet: true}, true, "needs a policy name"},
	}
	for _, tc := range cases {
		ios, out, _ := testIO(true, false)
		o := tc.o
		o.IO, o.Client, o.Scope, o.Name = ios, noClient, scope(), "chat"
		var err error
		if tc.create {
			err = runModelCreate(context.Background(), &o)
		} else {
			err = runModelUpdate(context.Background(), &o)
		}
		if err == nil || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%+v: err = %v, out = %s", tc.o, err, out)
		}
	}
}

func TestModelUpdateRoutingParamsKeepOrReplace(t *testing.T) {
	client, rec := newServer(t, map[string]reply{"GET /models/chat": {200, modelDoc()}, "PUT /models/chat": {200, modelDoc()}})
	run := func(o ModelWriteOptions) map[string]any {
		t.Helper()
		ios, out, _ := testIO(true, false)
		o.IO, o.Client, o.Scope, o.Name = ios, client, scope(), "chat"
		if err := runModelUpdate(context.Background(), &o); err != nil {
			t.Fatalf("err = %v, out = %s", err, out)
		}
		return rec.body("PUT /models/chat")["spec"].(map[string]any)["routing"].(map[string]any)
	}
	current := map[string]any{"models": []any{map[string]any{"model": "az", "weight": float64(1)}}}
	// The same policy without --routing-params keeps the params.
	if r := run(ModelWriteOptions{Routing: "model-weighted-round-robin", RoutingSet: true}); !reflect.DeepEqual(r["params"], current) {
		t.Errorf("kept = %v", r)
	}
	// Another policy drops them.
	if r := run(ModelWriteOptions{Routing: "model-round-robin", RoutingSet: true}); r["params"] != nil {
		t.Errorf("switched = %v", r)
	}
	// --routing-params alone replaces the params of the current policy.
	r := run(ModelWriteOptions{RoutingParams: "suspendDuration: 30", RoutingParamsSet: true})
	if !reflect.DeepEqual(r["params"], map[string]any{"suspendDuration": float64(30)}) ||
		!reflect.DeepEqual(r["policy"], map[string]any{"name": "model-weighted-round-robin", "version": "v1"}) {
		t.Errorf("replaced = %v", r)
	}
	// With --routing, it replaces them too.
	r = run(ModelWriteOptions{Routing: "model-weighted-round-robin@v1", RoutingSet: true, RoutingParams: `{"models": []}`, RoutingParamsSet: true})
	if !reflect.DeepEqual(r["params"], map[string]any{"models": []any{}}) {
		t.Errorf("replaced with policy = %v", r)
	}
}

func TestModelUpdateRoutingParamsWithoutRouting(t *testing.T) {
	doc := modelDoc()
	delete(doc["spec"].(map[string]any), "routing")
	client, rec := newServer(t, map[string]reply{"GET /models/chat": {200, doc}})
	ios, out, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", RoutingParams: "{}", RoutingParamsSet: true}
	if err := runModelUpdate(context.Background(), o); err == nil || !strings.Contains(out.String(), "the Model has no routing policy") {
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
