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
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func TestModelList(t *testing.T) {
	list := map[string]any{"count": 1, "list": []any{modelDoc()}, "pagination": map[string]any{"count": 1, "limit": 50, "offset": 0}}
	client, rec := newServer(t, map[string]reply{"GET /models": {200, list}})
	ios, out, _ := testIO(false, false)
	if err := runModelList(context.Background(), &ModelListOptions{Page: page50, IO: ios, Client: client, Scope: scope(), Provider: "azure", Endpoint: "partners"}); err != nil {
		t.Fatal(err)
	}
	if q := rec.query["GET /models"]; !strings.Contains(q, "provider=azure") || !strings.Contains(q, "endpoint=partners") || !strings.Contains(q, "limit=50") {
		t.Errorf("query = %q", q)
	}
	for _, want := range []string{"chat", "chat-standard", "openai-main:gpt-4o-mini,azure:gpt-4o-mini", "openai", "AI Gateway (blue)", "2026-01-02"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}

	ios, out, _ = testIO(true, false)
	if err := runModelList(context.Background(), &ModelListOptions{Page: page50, IO: ios, Client: client, Scope: scope()}); err != nil {
		t.Fatal(err)
	}
	if d := data(t, out.String()); d["count"] != float64(1) {
		t.Errorf("data = %v", d)
	}
}

func TestModelListEmptyAndErrors(t *testing.T) {
	client, _ := newServer(t, map[string]reply{"GET /models": {200, map[string]any{"count": 0, "list": []any{}, "pagination": map[string]any{}}}})
	ios, out, errOut := testIO(false, true)
	if err := runModelList(context.Background(), &ModelListOptions{Page: page50, IO: ios, Client: client, Scope: scope()}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String()+errOut.String(), "No Models found.") {
		t.Errorf("out = %q, err = %q", out, errOut)
	}
	client, _ = newServer(t, map[string]reply{"GET /models": {401, errBody("UNAUTHORIZED", "who")}})
	ios, out, _ = testIO(true, false)
	if err := runModelList(context.Background(), &ModelListOptions{Page: page50, IO: ios, Client: client, Scope: scope()}); err == nil || errCode(t, out.String()) != "UNAUTHORIZED" {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, out, _ = testIO(true, false)
	if err := runModelList(context.Background(), &ModelListOptions{Page: page50, IO: ios, Client: failingClient(t), Scope: scope()}); err == nil || errCode(t, out.String()) != clierr.Transport {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, _, _ = testIO(true, false)
	if err := runModelList(context.Background(), &ModelListOptions{Page: page50, IO: ios, Client: noClient, Scope: scope()}); err == nil {
		t.Fatal("want the client error")
	}
}

func TestModelShow(t *testing.T) {
	client, _ := newServer(t, map[string]reply{
		"GET /models/chat":                {200, modelDoc()},
		"GET /models/chat/gateway-config": {200, modelGateway()},
	})
	ios, out, _ := testIO(false, false)
	if err := runModelShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: "chat"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"model name:    chat-standard", "endpoints:     openai", "azure:gpt-4o-mini (alias az)",
		"routing:       model-weighted-round-robin v1", "managed by:    AI Gateway (blue) (editable: description)",
		"policies:      1 (+0 on fault)", "blue", "FAILED", "MODEL_VALIDATION_FAILED", "green", statusNotDeployed, "description:   d"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	ios, out, _ = testIO(true, false)
	if err := runModelShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: "chat"}); err != nil {
		t.Fatal(err)
	}
	gws := data(t, out.String())["gateways"].([]any)
	if len(gws) != 2 || gws[1].(map[string]any)["status"] != statusNotDeployed {
		t.Errorf("gateways = %v", gws)
	}
}

func TestModelShowGatewayOff(t *testing.T) {
	doc := modelDoc()
	delete(doc, "status")
	client, _ := newServer(t, map[string]reply{"GET /models/chat": {200, doc}, "GET /models/chat/gateway-config": moduleOff})
	ios, out, errOut := testIO(false, false)
	if err := runModelShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: "chat"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), gatewayOff) || strings.Contains(out.String(), "managed by") {
		t.Errorf("out = %s, err = %s", out, errOut)
	}
}

func TestModelShowErrors(t *testing.T) {
	cases := []struct {
		name   string
		routes map[string]reply
		code   string
	}{
		{"missing", map[string]reply{"GET /models/chat": {404, errBody("MODEL_NOT_FOUND", "no")}}, "MODEL_NOT_FOUND"},
		{"gateway config forbidden", map[string]reply{"GET /models/chat": {200, modelDoc()},
			"GET /models/chat/gateway-config": {403, errBody("FORBIDDEN", "no")}}, "FORBIDDEN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newServer(t, tc.routes)
			ios, out, _ := testIO(true, false)
			if err := runModelShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: "chat"}); err == nil || errCode(t, out.String()) != tc.code {
				t.Fatalf("err = %v, out = %s", err, out)
			}
		})
	}
	ios, out, _ := testIO(true, false)
	if err := runModelShow(context.Background(), &NameOptions{IO: ios, Client: noClient, Scope: scope(), Name: "a/b"}); err == nil || errCode(t, out.String()) == "" {
		t.Fatalf("err = %v", err)
	}
}

func TestModelCreate(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"POST /models":                    {201, modelDoc()},
		"PUT /models/chat/gateway-config": {200, map[string]any{"gateways": []any{"blue"}, "warnings": []any{"failed to deploy to gateway blue"}}},
	})
	ios, _, errOut := testIO(false, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", DisplayName: "Chat",
		Targets: []string{"openai-main:gpt-4o-mini", "bedrock:anthropic.claude:1"}, Routing: "model-round-robin", RoutingSet: true,
		Endpoints: []string{"partners", " partners"}, EndpointsSet: true, Gateways: []string{"blue", "blue"}}
	if err := runModelCreate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	spec := rec.body("POST /models")["spec"].(map[string]any)
	want := map[string]any{
		"displayName": "Chat", "version": "v1.0", "modelName": "chat", "endpoints": []any{"partners"},
		"targets": []any{map[string]any{"provider": "openai-main", "name": "gpt-4o-mini"},
			map[string]any{"provider": "bedrock", "name": "anthropic.claude:1"}},
		"routing": map[string]any{"policy": map[string]any{"name": "model-round-robin", "version": "v1"}},
	}
	if !reflect.DeepEqual(spec, want) {
		t.Errorf("spec = %v", spec)
	}
	if got := rec.body("PUT /models/chat/gateway-config"); !reflect.DeepEqual(got, map[string]any{"gateways": []any{"blue"}}) {
		t.Errorf("placement = %v", got)
	}
	for _, s := range []string{"Created Model chat", "Gateways: blue", "failed to deploy to gateway blue"} {
		if !strings.Contains(errOut.String(), s) {
			t.Errorf("stderr lacks %q: %s", s, errOut)
		}
	}
}

func TestModelCreateJSONAndNoPlacement(t *testing.T) {
	client, rec := newServer(t, map[string]reply{"POST /models": {201, modelDoc()}})
	ios, out, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", DisplayName: "Chat", Targets: []string{"p:m"},
		ModelName: "chat-x", ModelNameSet: true, Version: "v2.0", VersionSet: true, Description: "d", DescriptionSet: true}
	if err := runModelCreate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if d := data(t, out.String()); d["kind"] != "Model" || d["gatewayConfig"] != nil {
		t.Errorf("data = %v", d)
	}
	spec := rec.body("POST /models")["spec"].(map[string]any)
	if spec["modelName"] != "chat-x" || spec["version"] != "v2.0" || spec["description"] != "d" {
		t.Errorf("spec = %v", spec)
	}
	if len(rec.list()) != 1 {
		t.Errorf("calls = %v", rec.list())
	}
}

func TestModelCreateValidation(t *testing.T) {
	ios, out, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "chat", Targets: []string{"nocolon", ":m"},
		Gateways: []string{uid1}}
	if err := runModelCreate(context.Background(), o); err == nil {
		t.Fatal("want a flag error")
	}
	details := envelope(t, out.String())["error"].(map[string]any)["additionalData"].(map[string]any)["details"].([]any)
	joined := ""
	for _, d := range details {
		joined += d.(string) + "\n"
	}
	for _, want := range []string{`--target "nocolon"`, `--target ":m"`, "--display-name is required", "is a UUID"} {
		if !strings.Contains(joined, want) {
			t.Errorf("details lack %q: %s", want, joined)
		}
	}
	ios, out, _ = testIO(true, false)
	if err := runModelCreate(context.Background(), &ModelWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "chat", DisplayName: "C"}); err == nil ||
		!strings.Contains(out.String(), "at least one --target") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, _, _ = testIO(true, false)
	if err := runModelCreate(context.Background(), &ModelWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "a/b"}); err == nil {
		t.Fatal("want the path error")
	}
}

func TestModelCreateServerErrors(t *testing.T) {
	client, _ := newServer(t, map[string]reply{"POST /models": {409, errBody("MODEL_NAME_IN_USE", "Model x has modelName chat")}})
	ios, out, _ := testIO(true, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", DisplayName: "Chat", Targets: []string{"p:m"}}
	if err := runModelCreate(context.Background(), o); err == nil || errCode(t, out.String()) != "MODEL_NAME_IN_USE" ||
		!strings.Contains(out.String(), "Model x has modelName chat") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	client, _ = newServer(t, map[string]reply{
		"POST /models":                    {201, modelDoc()},
		"PUT /models/chat/gateway-config": {409, errBody("GATEWAY_PLACEMENT", "two gateways of one environment")},
	})
	ios, out, _ = testIO(true, false)
	o = &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", DisplayName: "Chat", Targets: []string{"p:m"}, Gateways: []string{"a", "b"}}
	if err := runModelCreate(context.Background(), o); err == nil || errCode(t, out.String()) != "GATEWAY_PLACEMENT" ||
		!strings.Contains(out.String(), "Model chat exists and is not deployed") || !strings.Contains(out.String(), "amctl model deploy chat --gateways a,b") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, out, _ = testIO(true, false)
	o = &ModelWriteOptions{IO: ios, Client: failingClient(t), Scope: scope(), Name: "chat", DisplayName: "Chat", Targets: []string{"p:m"}}
	if err := runModelCreate(context.Background(), o); err == nil || errCode(t, out.String()) != clierr.Transport {
		t.Fatalf("err = %v", err)
	}
}

func TestModelUpdate(t *testing.T) {
	updated := modelDoc()
	client, rec := newServer(t, map[string]reply{"GET /models/chat": {200, modelDoc()}, "PUT /models/chat": {200, updated}})
	ios, _, errOut := testIO(false, false)
	o := &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", DisplayName: "Chat 2", DisplayNameSet: true,
		Routing: "model-weighted-round-robin", RoutingSet: true}
	if err := runModelUpdate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	put := rec.body("PUT /models/chat")
	spec := put["spec"].(map[string]any)
	if spec["displayName"] != "Chat 2" || spec["modelName"] != "chat-standard" || put["status"] != nil {
		t.Errorf("put = %v", put)
	}
	// The same routing policy keeps its params.
	if r := spec["routing"].(map[string]any); r["params"] == nil {
		t.Errorf("routing = %v", r)
	}
	if !strings.Contains(errOut.String(), "Updated Model chat") {
		t.Errorf("stderr = %s", errOut)
	}

	ios, out, _ := testIO(true, false)
	o = &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", Routing: "none", RoutingSet: true,
		Targets: []string{"p:m"}, TargetsSet: true}
	if err := runModelUpdate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	spec = rec.body("PUT /models/chat")["spec"].(map[string]any)
	if spec["routing"] != nil || len(spec["targets"].([]any)) != 1 {
		t.Errorf("spec = %v", spec)
	}
	if data(t, out.String())["kind"] != "Model" {
		t.Errorf("out = %s", out)
	}
}

func TestModelUpdateErrors(t *testing.T) {
	ios, out, _ := testIO(true, false)
	if err := runModelUpdate(context.Background(), &ModelWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "chat"}); err == nil ||
		!strings.Contains(out.String(), "nothing to change") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, out, _ = testIO(true, false)
	if err := runModelUpdate(context.Background(), &ModelWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "chat", TargetsSet: true}); err == nil ||
		!strings.Contains(out.String(), "--target needs at least one value") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	client, _ := newServer(t, map[string]reply{"GET /models/chat": {404, errBody("MODEL_NOT_FOUND", "no")}})
	ios, out, _ = testIO(true, false)
	if err := runModelUpdate(context.Background(), &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", VersionSet: true, Version: "v2.0"}); err == nil ||
		errCode(t, out.String()) != "MODEL_NOT_FOUND" {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	client, _ = newServer(t, map[string]reply{"GET /models/chat": {200, modelDoc()},
		"PUT /models/chat": {409, errBody("MANAGED_FIELD_LOCKED", "modelName is managed by AI Gateway")}})
	ios, out, _ = testIO(true, false)
	if err := runModelUpdate(context.Background(), &ModelWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "chat", ModelNameSet: true, ModelName: "x"}); err == nil ||
		errCode(t, out.String()) != "MANAGED_FIELD_LOCKED" {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, _, _ = testIO(true, false)
	if err := runModelUpdate(context.Background(), &ModelWriteOptions{IO: ios, Client: failingClient(t), Scope: scope(), Name: "chat", VersionSet: true}); err == nil {
		t.Fatal("want transport error")
	}
}
