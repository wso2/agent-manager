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

func TestEndpointList(t *testing.T) {
	plain := endpointDoc("partners", false)
	plain["spec"].(map[string]any)["inboundFormat"] = "anthropic"
	list := map[string]any{"count": 2, "list": []any{endpointDoc("openai", true), plain}, "pagination": map[string]any{}}
	client, _ := newServer(t, map[string]reply{"GET /model-endpoints": {200, list}})
	ios, out, _ := testIO(false, false)
	if err := runEndpointList(context.Background(), &EndpointListOptions{Page: page50, IO: ios, Client: client, Scope: scope()}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"openai (built-in)", "/partners/v1", "anthropic", "openai\t", "ai-gateway"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	ios, out, _ = testIO(true, false)
	if err := runEndpointList(context.Background(), &EndpointListOptions{Page: page50, IO: ios, Client: client, Scope: scope()}); err != nil || data(t, out.String())["count"] != float64(2) {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	client, _ = newServer(t, map[string]reply{"GET /model-endpoints": {200, map[string]any{"count": 0, "list": []any{}, "pagination": map[string]any{}}}})
	ios, _, errOut := testIO(false, true)
	if err := runEndpointList(context.Background(), &EndpointListOptions{Page: page50, IO: ios, Client: client, Scope: scope()}); err != nil || !strings.Contains(errOut.String(), "No model endpoints found.") {
		t.Fatalf("err = %v, stderr = %s", err, errOut)
	}
	client, _ = newServer(t, map[string]reply{"GET /model-endpoints": {400, errBody("VALIDATION", "bad")}})
	ios, out, _ = testIO(true, false)
	if err := runEndpointList(context.Background(), &EndpointListOptions{Page: page50, IO: ios, Client: client, Scope: scope()}); err == nil || errCode(t, out.String()) != "VALIDATION" {
		t.Fatalf("err = %v", err)
	}
	for _, c := range []clientFn{noClient, failingClient(t)} {
		ios, _, _ = testIO(true, false)
		if err := runEndpointList(context.Background(), &EndpointListOptions{Page: page50, IO: ios, Client: c, Scope: scope()}); err == nil {
			t.Fatal("want an error")
		}
	}
}

func TestEndpointShow(t *testing.T) {
	client, _ := newServer(t, map[string]reply{
		"GET /model-endpoints/openai":                {200, endpointDoc("openai", true)},
		"GET /model-endpoints/openai/gateway-config": {200, endpointGateway()},
		"GET /model-endpoints/off":                   {200, endpointDoc("off", false)},
		"GET /model-endpoints/off/gateway-config":    moduleOff,
		"GET /model-endpoints/gone":                  {404, errBody("MODEL_ENDPOINT_NOT_FOUND", "no")},
		"GET /model-endpoints/deny":                  {200, endpointDoc("deny", false)},
		"GET /model-endpoints/deny/gateway-config":   {403, errBody("FORBIDDEN", "no")},
	})
	ios, out, _ := testIO(false, false)
	if err := runEndpointShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: "openai"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"(built-in)", "context:       /partners/v1", "format:        openai", "models:        2",
		"api key check: yes", "transformers:  1", "https://blue/partners/v1  (blue)", "https://x  (" + uid1 + ")", "DEPLOYED", "description:   d", "managed by:    ai-gateway"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	ios, out, _ = testIO(true, false)
	if err := runEndpointShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: "openai"}); err != nil {
		t.Fatal(err)
	}
	if gws := data(t, out.String())["gateways"].([]any); len(gws) != 1 {
		t.Errorf("gateways = %v", gws)
	}
	ios, _, errOut := testIO(false, false)
	if err := runEndpointShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: "off"}); err != nil || !strings.Contains(errOut.String(), gatewayOff) {
		t.Fatalf("err = %v, stderr = %s", err, errOut)
	}
	for name, code := range map[string]string{"gone": "MODEL_ENDPOINT_NOT_FOUND", "deny": "FORBIDDEN"} {
		ios, out, _ = testIO(true, false)
		if err := runEndpointShow(context.Background(), &NameOptions{IO: ios, Client: client, Scope: scope(), Name: name}); err == nil || errCode(t, out.String()) != code {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	for _, o := range []*NameOptions{{Name: "a/b", Client: noClient}, {Name: "x", Client: noClient}, {Name: "x", Client: failingClient(t)}} {
		ios, _, _ = testIO(true, false)
		o.IO, o.Scope = ios, scope()
		if err := runEndpointShow(context.Background(), o); err == nil {
			t.Fatal("want an error")
		}
	}
}

func TestEndpointCreate(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"POST /model-endpoints":                        {201, endpointDoc("partners", false)},
		"PUT /model-endpoints/partners/gateway-config": {200, map[string]any{"gateways": []any{"blue"}}},
	})
	ios, _, errOut := testIO(false, false)
	o := &EndpointWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "partners", DisplayName: "Partners", Context: "/partners/v1",
		InboundFormat: "anthropic", InboundFormatSet: true, Description: "d", DescriptionSet: true, Gateways: []string{"blue"}}
	if err := runEndpointCreate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	spec := rec.body("POST /model-endpoints")["spec"].(map[string]any)
	want := map[string]any{"displayName": "Partners", "context": "/partners/v1", "version": "v1.0", "inboundFormat": "anthropic", "description": "d"}
	if !reflect.DeepEqual(spec, want) {
		t.Errorf("spec = %v", spec)
	}
	if got := rec.body("PUT /model-endpoints/partners/gateway-config"); !reflect.DeepEqual(got, map[string]any{"gateways": []any{"blue"}}) {
		t.Errorf("placement = %v", got)
	}
	if !strings.Contains(errOut.String(), "Created model endpoint partners at /partners/v1") || !strings.Contains(errOut.String(), "Gateways: blue") {
		t.Errorf("stderr = %s", errOut)
	}
	ios, out, _ := testIO(true, false)
	o = &EndpointWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "partners", DisplayName: "P", Context: "/p", Version: "v2.0", VersionSet: true}
	if err := runEndpointCreate(context.Background(), o); err != nil || data(t, out.String())["kind"] != "ModelEndpoint" {
		t.Fatalf("err = %v, out = %s", err, out)
	}
}

func TestEndpointCreateErrors(t *testing.T) {
	ios, out, _ := testIO(true, false)
	o := &EndpointWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "p", Context: "p", InboundFormat: "xml", InboundFormatSet: true}
	if err := runEndpointCreate(context.Background(), o); err == nil {
		t.Fatal("want flag errors")
	}
	for _, want := range []string{"--display-name is required", "--context must start with '/'", "--inbound-format must be one of"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("out lacks %q: %s", want, out)
		}
	}
	ios, out, _ = testIO(true, false)
	if err := runEndpointCreate(context.Background(), &EndpointWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "p", DisplayName: "P"}); err == nil ||
		!strings.Contains(out.String(), "--context is required") {
		t.Fatalf("err = %v", err)
	}
	client, _ := newServer(t, map[string]reply{
		"POST /model-endpoints": {409, errBody("MODEL_ENDPOINT_CONTEXT_TAKEN", "context taken")},
	})
	ios, out, _ = testIO(true, false)
	if err := runEndpointCreate(context.Background(), &EndpointWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "p", DisplayName: "P", Context: "/p"}); err == nil ||
		errCode(t, out.String()) != "MODEL_ENDPOINT_CONTEXT_TAKEN" {
		t.Fatalf("err = %v", err)
	}
	client, _ = newServer(t, map[string]reply{
		"POST /model-endpoints":                 {201, endpointDoc("p", false)},
		"PUT /model-endpoints/p/gateway-config": {400, errBody("VALIDATION", "unknown gateway blue")},
	})
	ios, out, _ = testIO(true, false)
	if err := runEndpointCreate(context.Background(), &EndpointWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "p", DisplayName: "P", Context: "/p", Gateways: []string{"blue"}}); err == nil ||
		!strings.Contains(out.String(), "amctl model-endpoint deploy p --gateways blue") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	for _, c := range []clientFn{noClient, failingClient(t)} {
		ios, _, _ = testIO(true, false)
		if err := runEndpointCreate(context.Background(), &EndpointWriteOptions{IO: ios, Client: c, Scope: scope(), Name: "p", DisplayName: "P", Context: "/p"}); err == nil {
			t.Fatal("want an error")
		}
	}
	ios, _, _ = testIO(true, false)
	if err := runEndpointCreate(context.Background(), &EndpointWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "a/b"}); err == nil {
		t.Fatal("want the path error")
	}
}

func TestEndpointUpdate(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"GET /model-endpoints/partners": {200, endpointDoc("partners", false)},
		"PUT /model-endpoints/partners": {200, endpointDoc("partners", false)},
		"GET /model-endpoints/openai":   {200, endpointDoc("openai", true)},
		"PUT /model-endpoints/openai":   {400, errBody("MODEL_ENDPOINT_BUILT_IN", "built in")},
		"GET /model-endpoints/used":     {200, endpointDoc("used", false)},
		"PUT /model-endpoints/used": {409, map[string]any{"code": "MODEL_ENDPOINT_UNSERVABLE", "message": "would stop serving chat",
			"additionalData": map[string]any{"models": []any{map[string]any{"model": "chat"}}}}},
		"GET /model-endpoints/gone": {404, errBody("MODEL_ENDPOINT_NOT_FOUND", "no")},
	})
	ios, _, errOut := testIO(false, false)
	o := &EndpointWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "partners", Context: "/p2", ContextSet: true, DisplayName: "P2", DisplayNameSet: true}
	if err := runEndpointUpdate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	put := rec.body("PUT /model-endpoints/partners")
	if spec := put["spec"].(map[string]any); spec["context"] != "/p2" || spec["displayName"] != "P2" || spec["version"] != "v1.0" || put["status"] != nil {
		t.Errorf("put = %v", put)
	}
	if !strings.Contains(errOut.String(), "Updated model endpoint partners") {
		t.Errorf("stderr = %s", errOut)
	}
	ios, out, _ := testIO(true, false)
	if err := runEndpointUpdate(context.Background(), &EndpointWriteOptions{IO: ios, Client: client, Scope: scope(), Name: "partners", VersionSet: true, Version: "v2.0"}); err != nil ||
		data(t, out.String())["kind"] != "ModelEndpoint" {
		t.Fatalf("err = %v", err)
	}
	for name, code := range map[string]string{"openai": "MODEL_ENDPOINT_BUILT_IN", "used": "MODEL_ENDPOINT_UNSERVABLE", "gone": "MODEL_ENDPOINT_NOT_FOUND"} {
		ios, out, _ = testIO(true, false)
		if err := runEndpointUpdate(context.Background(), &EndpointWriteOptions{IO: ios, Client: client, Scope: scope(), Name: name, DescriptionSet: true}); err == nil ||
			errCode(t, out.String()) != code {
			t.Fatalf("%s: err = %v, out = %s", name, err, out)
		}
	}
	ios, out, _ = testIO(true, false)
	if err := runEndpointUpdate(context.Background(), &EndpointWriteOptions{IO: ios, Client: noClient, Scope: scope(), Name: "p"}); err == nil ||
		!strings.Contains(out.String(), "nothing to change") {
		t.Fatalf("err = %v", err)
	}
	for _, c := range []clientFn{noClient, failingClient(t)} {
		ios, out, _ = testIO(true, false)
		if err := runEndpointUpdate(context.Background(), &EndpointWriteOptions{IO: ios, Client: c, Scope: scope(), Name: "p", VersionSet: true}); err == nil {
			t.Fatal("want an error")
		}
	}
	if code := errCode(t, out.String()); code != clierr.Transport {
		t.Errorf("code = %s", code)
	}
}
