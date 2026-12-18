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
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func TestDelete(t *testing.T) {
	for _, k := range []kind{kindModel, kindEndpoint} {
		path := "/models/chat"
		if k == kindEndpoint {
			path = "/model-endpoints/chat"
		}
		client, rec := newServer(t, map[string]reply{"DELETE " + path: {204, nil}})
		ios, _, errOut := testIO(false, true)
		p := &fakePrompter{}
		if err := runDelete(context.Background(), &RemoveOptions{IO: ios, Prompter: p, Client: client, Scope: scope(), Kind: k, Name: "chat"}); err != nil {
			t.Fatal(err)
		}
		if p.calls != 1 || !reflect.DeepEqual(rec.list(), []string{"DELETE " + path}) || !strings.Contains(errOut.String(), "Deleted "+k.noun()+" chat") {
			t.Errorf("%s: calls = %v, prompts = %d, stderr = %s", k.noun(), rec.list(), p.calls, errOut)
		}
		ios, out, _ := testIO(true, false)
		if err := runDelete(context.Background(), &RemoveOptions{IO: ios, Prompter: p, Client: client, Scope: scope(), Kind: k, Name: "chat", Yes: true}); err != nil {
			t.Fatal(err)
		}
		if d := data(t, out.String()); d["deleted"] != true || d["name"] != "chat" {
			t.Errorf("data = %v", d)
		}
	}
}

// A 409 is the server's, code and message unchanged; an endpoint's lists the
// Models that name it.
func TestDeleteConflicts(t *testing.T) {
	client, _ := newServer(t, map[string]reply{
		"DELETE /models/chat": {409, errBody("MANAGED_BY_MODULE", "AI Gateway manages the Model")},
		"DELETE /model-endpoints/partners": {409, map[string]any{"code": "MODEL_ENDPOINT_IN_USE", "message": "Models name it",
			"additionalData": map[string]any{"models": []any{map[string]any{"model": "chat"}}}}},
		"DELETE /model-endpoints/openai": {400, errBody("MODEL_ENDPOINT_BUILT_IN", "The built-in model endpoint is provisioned by each gateway")},
	})
	cases := []struct {
		k    kind
		name string
		code string
	}{
		{kindModel, "chat", "MANAGED_BY_MODULE"},
		{kindEndpoint, "partners", "MODEL_ENDPOINT_IN_USE"},
		{kindEndpoint, "openai", "MODEL_ENDPOINT_BUILT_IN"},
	}
	for _, tc := range cases {
		ios, out, _ := testIO(true, false)
		err := runDelete(context.Background(), &RemoveOptions{IO: ios, Client: client, Scope: scope(), Kind: tc.k, Name: tc.name, Yes: true})
		if err == nil || errCode(t, out.String()) != tc.code {
			t.Fatalf("%s: err = %v, out = %s", tc.name, err, out)
		}
		if tc.code == "MODEL_ENDPOINT_IN_USE" && !strings.Contains(out.String(), `"model": "chat"`) {
			t.Errorf("models missing: %s", out)
		}
	}
}

func TestDeleteConfirmation(t *testing.T) {
	ios, out, _ := testIO(true, false)
	if err := runDelete(context.Background(), &RemoveOptions{IO: ios, Client: noClient, Scope: scope(), Name: "chat"}); err == nil ||
		errCode(t, out.String()) != clierr.ConfirmationRequired {
		t.Fatalf("err = %v", err)
	}
	ios, out, _ = testIO(true, true)
	p := &fakePrompter{deletionErr: errors.New("mismatch")}
	if err := runDelete(context.Background(), &RemoveOptions{IO: ios, Prompter: p, Client: noClient, Scope: scope(), Name: "chat"}); err == nil ||
		errCode(t, out.String()) != clierr.ConfirmationRequired {
		t.Fatalf("err = %v", err)
	}
	ios, _, _ = testIO(true, true)
	if err := runDelete(context.Background(), &RemoveOptions{IO: ios, Client: noClient, Scope: scope(), Name: "a/b", Yes: true}); err == nil {
		t.Fatal("want the path error")
	}
	for _, k := range []kind{kindModel, kindEndpoint} {
		ios, _, _ = testIO(true, true)
		if err := runDelete(context.Background(), &RemoveOptions{IO: ios, Client: failingClient(t), Scope: scope(), Kind: k, Name: "x", Yes: true}); err == nil {
			t.Fatal("want transport error")
		}
	}
	ios, _, _ = testIO(true, true)
	if err := runDelete(context.Background(), &RemoveOptions{IO: ios, Client: noClient, Scope: scope(), Name: "x", Yes: true}); err == nil {
		t.Fatal("want client error")
	}
}

func TestDetach(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"POST /models/chat/detach":              {200, modelDoc()},
		"POST /model-endpoints/partners/detach": {200, endpointDoc("partners", false)},
		"POST /model-endpoints/openai/detach":   {400, errBody("MODEL_ENDPOINT_BUILT_IN", "built in")},
		"POST /models/other/detach":             {404, errBody("MODEL_NOT_FOUND", "no module manages it")},
	})
	ios, _, errOut := testIO(false, true)
	p := &fakePrompter{confirmOK: true}
	if err := runDetach(context.Background(), &RemoveOptions{IO: ios, Prompter: p, Client: client, Scope: scope(), Kind: kindModel, Name: "chat"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "Detached Model chat") || p.calls != 1 {
		t.Errorf("stderr = %s", errOut)
	}
	ios, out, _ := testIO(true, false)
	if err := runDetach(context.Background(), &RemoveOptions{IO: ios, Client: client, Scope: scope(), Kind: kindEndpoint, Name: "partners", Yes: true}); err != nil {
		t.Fatal(err)
	}
	if data(t, out.String())["kind"] != "ModelEndpoint" {
		t.Errorf("out = %s", out)
	}
	for _, tc := range []struct {
		k          kind
		name, code string
	}{{kindEndpoint, "openai", "MODEL_ENDPOINT_BUILT_IN"}, {kindModel, "other", "MODEL_NOT_FOUND"}} {
		ios, out, _ = testIO(true, false)
		if err := runDetach(context.Background(), &RemoveOptions{IO: ios, Client: client, Scope: scope(), Kind: tc.k, Name: tc.name, Yes: true}); err == nil ||
			errCode(t, out.String()) != tc.code {
			t.Fatalf("err = %v, out = %s", err, out)
		}
	}
	if len(rec.list()) != 4 {
		t.Errorf("calls = %v", rec.list())
	}
}

func TestDetachConfirmation(t *testing.T) {
	cases := []struct {
		tty bool
		p   *fakePrompter
	}{{false, &fakePrompter{}}, {true, &fakePrompter{}}, {true, &fakePrompter{confirmErr: errors.New("eof")}}}
	for _, tc := range cases {
		ios, out, _ := testIO(true, tc.tty)
		if err := runDetach(context.Background(), &RemoveOptions{IO: ios, Prompter: tc.p, Client: noClient, Scope: scope(), Name: "chat"}); err == nil ||
			errCode(t, out.String()) != clierr.ConfirmationRequired {
			t.Fatalf("err = %v, out = %s", err, out)
		}
	}
	ios, _, _ := testIO(true, false)
	if err := runDetach(context.Background(), &RemoveOptions{IO: ios, Client: noClient, Scope: scope(), Name: "a/b", Yes: true}); err == nil {
		t.Fatal("want path error")
	}
	for _, k := range []kind{kindModel, kindEndpoint} {
		ios, _, _ = testIO(true, false)
		if err := runDetach(context.Background(), &RemoveOptions{IO: ios, Client: failingClient(t), Scope: scope(), Kind: k, Name: "x", Yes: true}); err == nil {
			t.Fatal("want transport error")
		}
	}
	ios, _, _ = testIO(true, false)
	if err := runDetach(context.Background(), &RemoveOptions{IO: ios, Client: noClient, Scope: scope(), Name: "x", Yes: true}); err == nil {
		t.Fatal("want client error")
	}
}

func TestDeployModelKeepsPolicies(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"GET /models/chat/gateway-config": {200, modelGateway()},
		"PUT /models/chat/gateway-config": {200, map[string]any{"gateways": []any{"blue"}, "warnings": []any{"failed to deploy to gateway blue: down"}}},
	})
	ios, _, errOut := testIO(false, false)
	if err := runDeploy(context.Background(), &DeployOptions{IO: ios, Client: client, Scope: scope(), Kind: kindModel, Name: "chat", Gateways: []string{"blue", " blue"}}); err != nil {
		t.Fatal(err)
	}
	put := rec.body("PUT /models/chat/gateway-config")
	want := map[string]any{"gateways": []any{"blue"}, "policies": []any{map[string]any{"name": "guard", "version": "v1"}}}
	if !reflect.DeepEqual(put, want) {
		t.Errorf("put = %v", put)
	}
	for _, s := range []string{"Saved the gateway placement of Model chat", "Gateways: blue", "failed to deploy to gateway blue"} {
		if !strings.Contains(errOut.String(), s) {
			t.Errorf("stderr lacks %q: %s", s, errOut)
		}
	}
}

func TestDeployEndpointKeepsSettings(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"GET /model-endpoints/partners/gateway-config": {200, endpointGateway()},
		"PUT /model-endpoints/partners/gateway-config": {200, map[string]any{"gateways": []any{}}},
	})
	ios, out, _ := testIO(true, false)
	if err := runDeploy(context.Background(), &DeployOptions{IO: ios, Client: client, Scope: scope(), Kind: kindEndpoint, Name: "partners", None: true}); err != nil {
		t.Fatal(err)
	}
	put := rec.body("PUT /model-endpoints/partners/gateway-config")
	if !reflect.DeepEqual(put["gateways"], []any{}) || put["security"] == nil || put["transformers"] == nil || put["baseUrls"] != nil || put["deployments"] != nil {
		t.Errorf("put = %v", put)
	}
	if d := data(t, out.String()); !reflect.DeepEqual(d["gateways"], []any{}) {
		t.Errorf("data = %v", d)
	}
	ios, _, errOut := testIO(false, false)
	if err := runDeploy(context.Background(), &DeployOptions{IO: ios, Client: client, Scope: scope(), Kind: kindEndpoint, Name: "partners", None: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "Gateways: none") {
		t.Errorf("stderr = %s", errOut)
	}
}

func TestDeployErrors(t *testing.T) {
	bad := []*DeployOptions{
		{Name: "chat"},
		{Name: "chat", None: true, Gateways: []string{"a"}},
		{Name: "chat", Gateways: []string{"a b", "a/b", " ", strings.Repeat("g", 65)}},
		{Name: "a/b", None: true},
	}
	for _, o := range bad {
		ios, out, _ := testIO(true, false)
		o.IO, o.Client, o.Scope = ios, noClient, scope()
		if err := runDeploy(context.Background(), o); err == nil || errCode(t, out.String()) == "" {
			t.Fatalf("%+v: err = %v", o, err)
		}
	}
	client, _ := newServer(t, map[string]reply{
		"GET /models/chat/gateway-config":              moduleOff,
		"GET /models/m2/gateway-config":                {200, map[string]any{}},
		"PUT /models/m2/gateway-config":                {409, errBody("PREREQUISITE_NOT_DEPLOYED", "endpoint partners is not on blue")},
		"GET /model-endpoints/openai/gateway-config":   {200, map[string]any{}},
		"PUT /model-endpoints/openai/gateway-config":   {400, errBody("MODEL_ENDPOINT_BUILT_IN", "built in")},
		"GET /model-endpoints/missing/gateway-config":  {404, errBody("MODEL_ENDPOINT_NOT_FOUND", "no")},
		"GET /model-endpoints/partners/gateway-config": {200, map[string]any{}},
		"PUT /model-endpoints/partners/gateway-config": {409, map[string]any{"code": "MODEL_ENDPOINT_UNSERVABLE", "message": "no",
			"additionalData": map[string]any{"models": []any{map[string]any{"model": "chat", "reason": "r"}}}}},
	})
	cases := []struct {
		k          kind
		name, code string
	}{
		{kindModel, "chat", clierr.FeatureUnavailable},
		{kindModel, "m2", "PREREQUISITE_NOT_DEPLOYED"},
		{kindEndpoint, "openai", "MODEL_ENDPOINT_BUILT_IN"},
		{kindEndpoint, "missing", "MODEL_ENDPOINT_NOT_FOUND"},
		{kindEndpoint, "partners", "MODEL_ENDPOINT_UNSERVABLE"},
	}
	for _, tc := range cases {
		ios, out, _ := testIO(true, false)
		if err := runDeploy(context.Background(), &DeployOptions{IO: ios, Client: client, Scope: scope(), Kind: tc.k, Name: tc.name, Gateways: []string{"blue"}}); err == nil ||
			errCode(t, out.String()) != tc.code {
			t.Fatalf("%s: err = %v, out = %s", tc.name, err, out)
		}
	}
	for _, k := range []kind{kindModel, kindEndpoint} {
		ios, _, _ := testIO(true, false)
		if err := runDeploy(context.Background(), &DeployOptions{IO: ios, Client: failingClient(t), Scope: scope(), Kind: k, Name: "x", None: true}); err == nil {
			t.Fatal("want transport error")
		}
	}
	ios, _, _ := testIO(true, false)
	if err := runDeploy(context.Background(), &DeployOptions{IO: ios, Client: noClient, Scope: scope(), Name: "x", None: true}); err == nil {
		t.Fatal("want client error")
	}
}

func TestExport(t *testing.T) {
	doc := modelDoc()
	delete(doc, "status")
	client, _ := newServer(t, map[string]reply{
		"GET /models/chat":                             {200, doc},
		"GET /models/chat/gateway-config":              {200, map[string]any{"gateways": []any{"blue"}}},
		"GET /model-endpoints/partners":                {200, endpointDoc("partners", false)},
		"GET /model-endpoints/partners/gateway-config": {404, errBody("X", "none")},
		"GET /model-endpoints/openai":                  {200, endpointDoc("openai", true)},
	})
	ios, out, _ := testIO(false, false)
	if err := runExport(context.Background(), &ExportOptions{IO: ios, Client: client, Scope: scope(), Kind: kindModel, Name: "chat"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "kind: Model") || !strings.Contains(out.String(), "gatewayConfig:") {
		t.Errorf("out = %s", out)
	}
	ios, out, errOut := testIO(false, false)
	if err := runExport(context.Background(), &ExportOptions{IO: ios, Client: client, Scope: scope(), Kind: kindEndpoint, Name: "partners"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "kind: ModelEndpoint") || !strings.Contains(errOut.String(), "managed by ai-gateway") {
		t.Errorf("out = %s, err = %s", out, errOut)
	}
	ios, out, _ = testIO(true, false)
	if err := runExport(context.Background(), &ExportOptions{IO: ios, Client: client, Scope: scope(), Kind: kindEndpoint, Name: "openai"}); err == nil ||
		errCode(t, out.String()) != clierr.Validation {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, _, _ = testIO(true, false)
	if err := runExport(context.Background(), &ExportOptions{IO: ios, Client: noClient, Scope: scope(), Name: "a/b"}); err == nil {
		t.Fatal("want path error")
	}
}
