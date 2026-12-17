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

const keysPath = "/model-endpoints/partners/api-keys"

func keyResponse(connected bool) map[string]any {
	return map[string]any{"apiKey": "amp-secret-value", "keyId": "k1", "status": "success", "message": "ok", "gatewayConnected": connected}
}

func TestAPIKeyCreate(t *testing.T) {
	client, rec := newServer(t, map[string]reply{"POST " + keysPath: {201, keyResponse(false)}})
	ios, out, errOut := testIO(false, false)
	o := &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "partners", Key: "ci-bot", ExpiresAt: "2027-01-01T00:00:00Z"}
	if err := runAPIKeyCreate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if got := rec.body("POST " + keysPath); !reflect.DeepEqual(got, map[string]any{"name": "ci-bot", "expiresAt": "2027-01-01T00:00:00Z"}) {
		t.Errorf("body = %v", got)
	}
	// The value alone goes to stdout, once; what it is goes to stderr.
	if out.String() != "amp-secret-value\n" {
		t.Errorf("stdout = %q", out)
	}
	if !strings.Contains(errOut.String(), "Created API key ci-bot of model endpoint partners") ||
		!strings.Contains(errOut.String(), "shown only once") || !strings.Contains(errOut.String(), "not connected") ||
		strings.Contains(errOut.String(), "amp-secret-value") {
		t.Errorf("stderr = %s", errOut)
	}
	ios, out, _ = testIO(true, false)
	o = &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "partners", DisplayName: "CI Bot"}
	if err := runAPIKeyCreate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if d := data(t, out.String()); d["apiKey"] != "amp-secret-value" || d["endpoint"] != "partners" {
		t.Errorf("data = %v", d)
	}
}

func TestAPIKeyCreateErrors(t *testing.T) {
	bad := []*APIKeyOptions{
		{Endpoint: "partners"},
		{Endpoint: "partners", Key: "k", ExpiresAt: "tomorrow"},
		{Endpoint: "a/b", Key: "k"},
	}
	for _, o := range bad {
		ios, out, _ := testIO(true, false)
		o.IO, o.Client, o.Scope = ios, noClient, scope()
		if err := runAPIKeyCreate(context.Background(), o); err == nil || errCode(t, out.String()) == "" {
			t.Fatalf("%+v: err = %v", o, err)
		}
	}
	client, _ := newServer(t, map[string]reply{
		"POST " + keysPath:                         {409, errBody("ENDPOINT_KEY_UNCHECKABLE", "its security is off")},
		"POST /model-endpoints/empty/api-keys":     {201, map[string]any{"status": "success", "message": "ok"}},
		"POST /model-endpoints/off/api-keys":       moduleOff,
		"POST /model-endpoints/connected/api-keys": {201, keyResponse(true)},
	})
	for ep, code := range map[string]string{"partners": "ENDPOINT_KEY_UNCHECKABLE", "empty": clierr.ServerInvalid, "off": clierr.FeatureUnavailable} {
		ios, out, _ := testIO(true, false)
		if err := runAPIKeyCreate(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: ep, Key: "k"}); err == nil ||
			errCode(t, out.String()) != code {
			t.Fatalf("%s: err = %v, out = %s", ep, err, out)
		}
	}
	ios, _, errOut := testIO(false, false)
	if err := runAPIKeyCreate(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "connected", DisplayName: "x"}); err != nil ||
		strings.Contains(errOut.String(), "not connected") || !strings.Contains(errOut.String(), "Created API key of") {
		t.Fatalf("err = %v, stderr = %s", err, errOut)
	}
	for _, c := range []clientFn{noClient, failingClient(t)} {
		ios, _, _ := testIO(true, false)
		if err := runAPIKeyCreate(context.Background(), &APIKeyOptions{IO: ios, Client: c, Scope: scope(), Endpoint: "p", Key: "k"}); err == nil {
			t.Fatal("want an error")
		}
	}
}

func TestAPIKeyList(t *testing.T) {
	keys := map[string]any{"keys": []any{
		map[string]any{"name": "ci-bot", "displayName": "CI", "maskedApiKey": "amp-****1234", "status": "active", "createdAt": ts, "expiresAt": "2027-01-01T00:00:00Z"},
		map[string]any{"name": "agent-bot", "displayName": "Agent", "maskedApiKey": "amp-****9999", "status": "active", "createdAt": ts},
	}}
	client, _ := newServer(t, map[string]reply{"GET " + keysPath: {200, keys}, "GET /model-endpoints/none/api-keys": {200, map[string]any{"keys": []any{}}},
		"GET /model-endpoints/gone/api-keys": {404, errBody("MODEL_ENDPOINT_NOT_FOUND", "no")}})
	ios, out, _ := testIO(false, false)
	if err := runAPIKeyList(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "partners"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ci-bot", "amp-****1234", "2027-01-01", "agent-bot"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q: %s", want, out)
		}
	}
	ios, out, _ = testIO(true, false)
	if err := runAPIKeyList(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "partners"}); err != nil ||
		len(data(t, out.String())["keys"].([]any)) != 2 {
		t.Fatalf("err = %v", err)
	}
	ios, _, errOut := testIO(false, true)
	if err := runAPIKeyList(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "none"}); err != nil || !strings.Contains(errOut.String(), "No API keys found.") {
		t.Fatalf("err = %v, stderr = %s", err, errOut)
	}
	ios, out, _ = testIO(true, false)
	if err := runAPIKeyList(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "gone"}); err == nil || errCode(t, out.String()) != "MODEL_ENDPOINT_NOT_FOUND" {
		t.Fatalf("err = %v", err)
	}
	for _, o := range []*APIKeyOptions{{Endpoint: "a/b", Client: noClient}, {Endpoint: "p", Client: noClient}, {Endpoint: "p", Client: failingClient(t)}} {
		ios, _, _ = testIO(true, false)
		o.IO, o.Scope = ios, scope()
		if err := runAPIKeyList(context.Background(), o); err == nil {
			t.Fatal("want an error")
		}
	}
}

func TestAPIKeyRotate(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"PUT " + keysPath + "/ci-bot": {200, keyResponse(true)},
		// The spec lists no 409 here; the server's AGENT_MANAGED_KEY body
		// still comes through.
		"PUT " + keysPath + "/agent-bot": {409, errBody("AGENT_MANAGED_KEY", "the key is managed from agent bot's model configuration")},
	})
	ios, out, errOut := testIO(false, true)
	p := &fakePrompter{confirmOK: true}
	o := &APIKeyOptions{IO: ios, Prompter: p, Client: client, Scope: scope(), Endpoint: "partners", Key: "ci-bot", DisplayName: "CI 2"}
	if err := runAPIKeyRotate(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if out.String() != "amp-secret-value\n" || !strings.Contains(errOut.String(), "Rotated API key ci-bot") || p.calls != 1 {
		t.Errorf("stdout = %q, stderr = %s", out, errOut)
	}
	if got := rec.body("PUT " + keysPath + "/ci-bot"); !reflect.DeepEqual(got, map[string]any{"displayName": "CI 2"}) {
		t.Errorf("body = %v", got)
	}
	ios, out, _ = testIO(true, false)
	o = &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "partners", Key: "agent-bot", Yes: true}
	if err := runAPIKeyRotate(context.Background(), o); err == nil || errCode(t, out.String()) != "AGENT_MANAGED_KEY" ||
		!strings.Contains(out.String(), "model configuration") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	ios, out, _ = testIO(true, false)
	if err := runAPIKeyRotate(context.Background(), &APIKeyOptions{IO: ios, Client: noClient, Scope: scope(), Endpoint: "partners", Key: "k"}); err == nil ||
		errCode(t, out.String()) != clierr.ConfirmationRequired {
		t.Fatalf("err = %v", err)
	}
	ios, out, _ = testIO(true, true)
	if err := runAPIKeyRotate(context.Background(), &APIKeyOptions{IO: ios, Prompter: &fakePrompter{}, Client: noClient, Scope: scope(), Endpoint: "partners", Key: "k"}); err == nil ||
		!strings.Contains(out.String(), "rotation cancelled") {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	for _, o := range []*APIKeyOptions{{Endpoint: "p", Key: "a/b", Client: noClient}, {Endpoint: "p", Key: "k", Client: noClient}, {Endpoint: "p", Key: "k", Client: failingClient(t)}} {
		ios, _, _ = testIO(true, false)
		o.IO, o.Scope, o.Yes = ios, scope(), true
		if err := runAPIKeyRotate(context.Background(), o); err == nil {
			t.Fatal("want an error")
		}
	}
}

func TestAPIKeyRevoke(t *testing.T) {
	client, rec := newServer(t, map[string]reply{
		"DELETE " + keysPath + "/ci-bot":    {204, nil},
		"DELETE " + keysPath + "/agent-bot": {409, errBody("AGENT_MANAGED_KEY", "managed by the agent")},
		"DELETE " + keysPath + "/gone":      {404, errBody("NOT_FOUND", "no key")},
	})
	ios, _, errOut := testIO(false, true)
	p := &fakePrompter{}
	if err := runAPIKeyRevoke(context.Background(), &APIKeyOptions{IO: ios, Prompter: p, Client: client, Scope: scope(), Endpoint: "partners", Key: "ci-bot"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "Revoked API key ci-bot of model endpoint partners") || p.calls != 1 {
		t.Errorf("stderr = %s", errOut)
	}
	ios, out, _ := testIO(true, false)
	if err := runAPIKeyRevoke(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "partners", Key: "ci-bot", Yes: true}); err != nil ||
		data(t, out.String())["revoked"] != true {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	for key, code := range map[string]string{"agent-bot": "AGENT_MANAGED_KEY", "gone": "NOT_FOUND"} {
		ios, out, _ = testIO(true, false)
		if err := runAPIKeyRevoke(context.Background(), &APIKeyOptions{IO: ios, Client: client, Scope: scope(), Endpoint: "partners", Key: key, Yes: true}); err == nil ||
			errCode(t, out.String()) != code {
			t.Fatalf("%s: err = %v, out = %s", key, err, out)
		}
	}
	ios, out, _ = testIO(true, true)
	if err := runAPIKeyRevoke(context.Background(), &APIKeyOptions{IO: ios, Prompter: &fakePrompter{deletionErr: errors.New("mismatch")}, Client: noClient, Scope: scope(), Endpoint: "p", Key: "k"}); err == nil ||
		errCode(t, out.String()) != clierr.ConfirmationRequired {
		t.Fatalf("err = %v", err)
	}
	for _, o := range []*APIKeyOptions{{Endpoint: "p", Key: "a/b", Client: noClient}, {Endpoint: "p", Key: "k", Client: noClient}, {Endpoint: "p", Key: "k", Client: failingClient(t)}} {
		ios, _, _ = testIO(true, false)
		o.IO, o.Scope, o.Yes = ios, scope(), true
		if err := runAPIKeyRevoke(context.Background(), o); err == nil {
			t.Fatal("want an error")
		}
	}
	if len(rec.list()) != 4 {
		t.Errorf("calls = %v", rec.list())
	}
}
