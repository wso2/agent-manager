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

package export

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

const (
	modelKey      = "GET /models/chat"
	modelGwKey    = "GET /models/chat/gateway-config"
	endpointKey   = "GET /model-endpoints/partners"
	endpointGwKey = "GET /model-endpoints/partners/gateway-config"
)

func modelServerDoc(status map[string]any) map[string]any {
	d := map[string]any{
		"apiVersion": v1, "kind": "Model",
		"metadata": map[string]any{"name": "chat", "uid": uid1, "creationTimestamp": ts},
		"spec": map[string]any{
			"displayName": "Chat", "version": "v1.0", "modelName": "chat-standard",
			"endpoints": []any{"partners"},
			"targets":   []any{map[string]any{"provider": "openai-main", "name": "gpt-4o-mini"}},
		},
	}
	if status != nil {
		d["status"] = status
	}
	return d
}

func modelGatewayServer() map[string]any {
	return map[string]any{
		"gateways":    []any{"blue"},
		"deployments": []any{map[string]any{"gatewayId": uid1, "gatewayName": "blue", "status": "DEPLOYED"}},
		"policies": []any{map[string]any{"name": "guard", "version": "v1",
			"params": map[string]any{"apiKey": "sk-guard"}}},
		"faultPolicies": []any{map[string]any{"name": "fallback", "version": "v1",
			"params": map[string]any{"token": "tok-1"}}},
		"warnings": []any{"old"},
	}
}

func endpointServerDoc(status map[string]any) map[string]any {
	d := map[string]any{
		"apiVersion": v1, "kind": "ModelEndpoint",
		"metadata": map[string]any{"name": "partners", "uid": uid2, "creationTimestamp": ts},
		"spec": map[string]any{
			"displayName": "Partners", "version": "v1.0", "context": "/partners/v1", "inboundFormat": "openai",
		},
	}
	if status != nil {
		d["status"] = status
	}
	return d
}

func endpointGatewayServer() map[string]any {
	return map[string]any{
		"gateways":    []any{"blue"},
		"deployments": []any{map[string]any{"gatewayId": uid1, "gatewayName": "blue", "status": "DEPLOYED"}},
		"baseUrls":    []any{map[string]any{"gatewayId": uid1, "url": "https://blue/partners/v1"}},
		"security":    map[string]any{"enabled": true},
		"transformers": []any{map[string]any{"template": "anthropic", "type": "openai-to-anthropic", "version": "v0",
			"params": map[string]any{"secretKey": "s3cret"}}},
	}
}

func TestModelExport(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		modelKey:   {status: 200, body: modelServerDoc(map[string]any{"createdBy": "admin"})},
		modelGwKey: {status: 200, body: modelGatewayServer()},
	})
	res, err := Model(context.Background(), c, "chat")
	if err != nil {
		t.Fatal(err)
	}
	want := []Doc{{
		"apiVersion": v1, "kind": "Model",
		"metadata": map[string]any{"name": "chat"},
		"spec": map[string]any{
			"displayName": "Chat", "version": "v1.0", "modelName": "chat-standard",
			"endpoints": []any{"partners"},
			"targets":   []any{map[string]any{"provider": "openai-main", "name": "gpt-4o-mini"}},
			"gatewayConfig": map[string]any{
				"gateways": []any{"blue"},
				"policies": []any{map[string]any{"name": "guard", "version": "v1",
					"params": map[string]any{"apiKey": "${env:CHOREO_AM_CHAT_GUARD_APIKEY}"}}},
				"faultPolicies": []any{map[string]any{"name": "fallback", "version": "v1",
					"params": map[string]any{"token": "${env:CHOREO_AM_CHAT_FALLBACK_TOKEN}"}}},
			},
		},
	}}
	if !reflect.DeepEqual(res.Docs, want) {
		t.Fatalf("docs =\n%s\nwant\n%s", asJSON(t, res.Docs), asJSON(t, want))
	}
	if !reflect.DeepEqual(res.Placeholders, []string{"CHOREO_AM_CHAT_FALLBACK_TOKEN", "CHOREO_AM_CHAT_GUARD_APIKEY"}) {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings = %v", res.Warnings)
	}
}

func TestModelExportManagedWarns(t *testing.T) {
	managed := map[string]any{"managed": map[string]any{"manager": "ai-gateway", "managerDisplayName": "AI Gateway",
		"managerActive": true, "sourceLabel": "blue", "editableFields": []any{"description"}}}
	c, _ := newFake(t, map[string]route{
		modelKey:   {status: 200, body: modelServerDoc(managed)},
		modelGwKey: {status: 501, body: map[string]any{"code": "MODULE_DISABLED", "message": "off", "module": "ai-gateway"}},
	})
	res, err := Model(context.Background(), c, "chat")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 2 || !strings.Contains(res.Warnings[0], "managed by AI Gateway (blue)") ||
		!strings.Contains(res.Warnings[0], "description") || !strings.Contains(res.Warnings[1], "AI Gateway is disabled") {
		t.Errorf("warnings = %v", res.Warnings)
	}
	if _, has := sub(t, res.Docs[0], "spec")["gatewayConfig"]; has {
		t.Error("gatewayConfig present while the module is off")
	}
}

func TestModelRoundTrip(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		modelKey:   {status: 200, body: modelServerDoc(nil)},
		modelGwKey: {status: 200, body: modelGatewayServer()},
	})
	res, err := Model(context.Background(), c, "chat")
	if err != nil {
		t.Fatal(err)
	}
	// The placeholders resolve to what the server holds, so the plan is a no-op.
	env := func(name string) (string, bool) {
		return map[string]string{"CHOREO_AM_CHAT_GUARD_APIKEY": "sk-guard", "CHOREO_AM_CHAT_FALLBACK_TOKEN": "tok-1"}[name], true
	}
	if got := planAllEnv(t, c, res.Docs, env); len(got) != 2 {
		t.Fatalf("planned %d documents, want Model + gateway config", len(got))
	}
}

func TestModelExportErrors(t *testing.T) {
	cases := []struct {
		name   string
		routes map[string]route
		code   string
	}{
		{"missing", map[string]route{modelKey: {status: 404, body: nf()}}, "NOT_FOUND"},
		{"gateway config fails", map[string]route{modelKey: {status: 200, body: modelServerDoc(nil)},
			modelGwKey: {status: 500, body: map[string]any{"code": "BOOM", "message": "x"}}}, "BOOM"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newFake(t, tc.routes)
			_, err := Model(context.Background(), c, "chat")
			var ce clierr.CLIError
			if !errors.As(err, &ce) || ce.Code != tc.code {
				t.Fatalf("err = %v, want code %s", err, tc.code)
			}
		})
	}
}

func TestModelEndpointExport(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		endpointKey:   {status: 200, body: endpointServerDoc(map[string]any{"modelCount": 2})},
		endpointGwKey: {status: 200, body: endpointGatewayServer()},
	})
	res, err := ModelEndpoint(context.Background(), c, "partners")
	if err != nil {
		t.Fatal(err)
	}
	want := []Doc{{
		"apiVersion": v1, "kind": "ModelEndpoint",
		"metadata": map[string]any{"name": "partners"},
		"spec": map[string]any{
			"displayName": "Partners", "version": "v1.0", "context": "/partners/v1", "inboundFormat": "openai",
			"gatewayConfig": map[string]any{
				"gateways": []any{"blue"},
				"security": map[string]any{"enabled": true},
				"transformers": []any{map[string]any{"template": "anthropic", "type": "openai-to-anthropic", "version": "v0",
					"params": map[string]any{"secretKey": "${env:CHOREO_AM_PARTNERS_OPENAI_TO_ANTHROPIC_SECRETKEY}"}}},
			},
		},
	}}
	if !reflect.DeepEqual(res.Docs, want) {
		t.Fatalf("docs =\n%s\nwant\n%s", asJSON(t, res.Docs), asJSON(t, want))
	}
}

func TestModelEndpointRoundTrip(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		endpointKey:   {status: 200, body: endpointServerDoc(nil)},
		endpointGwKey: {status: 200, body: endpointGatewayServer()},
	})
	res, err := ModelEndpoint(context.Background(), c, "partners")
	if err != nil {
		t.Fatal(err)
	}
	env := func(string) (string, bool) { return "s3cret", true }
	if got := planAllEnv(t, c, res.Docs, env); len(got) != 2 {
		t.Fatalf("planned %d documents, want endpoint + gateway config", len(got))
	}
}

func TestModelEndpointExportWithoutGatewayConfig(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		endpointKey:   {status: 200, body: endpointServerDoc(nil)},
		endpointGwKey: {status: 404, body: nf()},
	})
	res, err := ModelEndpoint(context.Background(), c, "partners")
	if err != nil {
		t.Fatal(err)
	}
	if _, has := sub(t, res.Docs[0], "spec")["gatewayConfig"]; has {
		t.Errorf("gatewayConfig present for a 404: %v", res.Docs[0])
	}
}

func TestModelEndpointExportRefusesBuiltIn(t *testing.T) {
	builtIn := endpointServerDoc(map[string]any{"builtIn": true})
	builtIn["metadata"] = map[string]any{"name": "openai"}
	c, f := newFake(t, map[string]route{"GET /model-endpoints/openai": {status: 200, body: builtIn}})
	_, err := ModelEndpoint(context.Background(), c, "openai")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "built-in") {
		t.Fatalf("err = %v, want a validation error naming the built-in endpoint", err)
	}
	if f.count("GET /model-endpoints/openai/gateway-config") != 0 {
		t.Error("gateway config read for the built-in endpoint")
	}
}

func TestModelEndpointExportErrors(t *testing.T) {
	cases := []struct {
		name   string
		routes map[string]route
		code   string
	}{
		{"missing", map[string]route{endpointKey: {status: 404, body: nf()}}, "NOT_FOUND"},
		{"gateway config fails", map[string]route{endpointKey: {status: 200, body: endpointServerDoc(nil)},
			endpointGwKey: {status: 403, body: map[string]any{"code": "FORBIDDEN", "message": "x"}}}, "FORBIDDEN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newFake(t, tc.routes)
			_, err := ModelEndpoint(context.Background(), c, "partners")
			var ce clierr.CLIError
			if !errors.As(err, &ce) || ce.Code != tc.code {
				t.Fatalf("err = %v, want code %s", err, tc.code)
			}
		})
	}
}
