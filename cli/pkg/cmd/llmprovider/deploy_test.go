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
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

type reply = struct {
	Status int
	Body   any
}

func gatewayConfigOf(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal gateway config: %v\nbody=%s", err, raw)
	}
	return m
}

func TestCreate_WithGatewaysMakesTwoCallsInOrder(t *testing.T) {
	io, out, _ := newTestIO(true)
	clientFn, calls, closeFn := newSequenceClient(t,
		reply{http.StatusCreated, sampleProviderResponse()},
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{Gateways: &[]string{"edge", "core"}}},
	)
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: io, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Template: "openai", AuthType: "api-key",
		Context: "/openai", AccessMode: "deny_all", Gateways: []string{"edge", " core ", "edge"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %d, want 2: %+v", len(*calls), *calls)
	}
	if c := (*calls)[0]; c.method != "POST" || c.path != "/llm-providers" {
		t.Errorf("first call = %s %s, want POST /llm-providers", c.method, c.path)
	}
	second := (*calls)[1]
	if second.method != "PUT" || second.path != "/llm-providers/openai/gateway-config" {
		t.Errorf("second call = %s %s, want PUT /llm-providers/openai/gateway-config", second.method, second.path)
	}
	cfg := gatewayConfigOf(t, second.body)
	if got, _ := json.Marshal(cfg["gateways"]); string(got) != `["edge","core"]` {
		t.Errorf("gateways = %s", got)
	}
	if cfg["context"] != "/openai" {
		t.Errorf("context = %v, want /openai", cfg["context"])
	}
	if mode := cfg["accessControl"].(map[string]any)["mode"]; mode != "deny_all" {
		t.Errorf("accessControl.mode = %v, want deny_all", mode)
	}
	data := decodeEnvelope(t, out.String())["data"].(map[string]any)
	if data["gatewayConfig"] == nil {
		t.Errorf("envelope has no gatewayConfig: %v", data)
	}
}

func TestCreate_WithoutGatewaysMakesOneCall(t *testing.T) {
	io, _, _ := newTestIO(true)
	clientFn, calls, closeFn := newSequenceClient(t, reply{http.StatusCreated, sampleProviderResponse()})
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: io, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Template: "openai", AuthType: "api-key",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*calls) != 1 {
		t.Errorf("calls = %d, want 1", len(*calls))
	}
}

func TestCreate_GatewayConfigFailureNamesRetry(t *testing.T) {
	io, out, _ := newTestIO(true)
	clientFn, calls, closeFn := newSequenceClient(t,
		reply{http.StatusCreated, sampleProviderResponse()},
		reply{http.StatusBadRequest, amsvc.ErrorResponse{Code: "GATEWAY_NOT_FOUND", Message: "gateway 'edge' not found"}},
	)
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: io, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Template: "openai", AuthType: "api-key",
		Gateways: []string{"edge", "core"},
	})
	if err == nil {
		t.Fatal("expected an error when the gateway config fails")
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(*calls))
	}
	errBody := decodeEnvelope(t, out.String())["error"].(map[string]any)
	msg, _ := errBody["message"].(string)
	for _, want := range []string{"openai", "exists", "not deployed", "amctl llm-provider deploy openai --gateways edge,core", "gateway 'edge' not found"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	if errBody["code"] != "GATEWAY_NOT_FOUND" {
		t.Errorf("code = %v, want the server's code", errBody["code"])
	}
}

func TestCreate_GatewayOffNamesRetry(t *testing.T) {
	io, out, _ := newTestIO(true)
	clientFn, _, closeFn := newSequenceClient(t,
		reply{http.StatusCreated, sampleProviderResponse()},
		reply{http.StatusNotImplemented, amsvc.ErrorResponse{Code: "module_disabled", Message: "off"}},
	)
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: io, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Template: "openai", AuthType: "api-key",
		Gateways: []string{"edge"},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	errBody := decodeEnvelope(t, out.String())["error"].(map[string]any)
	if errBody["code"] != clierr.FeatureUnavailable {
		t.Errorf("code = %v, want %s", errBody["code"], clierr.FeatureUnavailable)
	}
	if msg, _ := errBody["message"].(string); !strings.Contains(msg, "amctl llm-provider deploy openai --gateways edge") {
		t.Errorf("message %q lacks the retry command", msg)
	}
}

func TestCreate_FailedFirstCallSkipsTheSecond(t *testing.T) {
	io, _, _ := newTestIO(true)
	clientFn, calls, closeFn := newSequenceClient(t,
		reply{http.StatusConflict, amsvc.ErrorResponse{Code: "LLM_PROVIDER_ALREADY_EXISTS", Message: "exists"}},
	)
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: io, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Template: "openai", AuthType: "api-key",
		Gateways: []string{"edge"},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(*calls) != 1 {
		t.Errorf("calls = %d, want 1", len(*calls))
	}
}

// deploy reads the current config and writes it back with the placement changed, so a PUT that replaces the whole
// config does not reset what the provider already had.
func TestDeploy_KeepsTheCurrentSettings(t *testing.T) {
	io, out, _ := newTestIO(true)
	ctxPath := "/openai"
	clientFn, calls, closeFn := newSequenceClient(t,
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{
			Context: &ctxPath, Gateways: &[]string{"old"}, Warnings: &[]string{"stale warning"},
			AccessControl: &amsvc.LLMAccessControl{Mode: "deny_all"},
		}},
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{Context: &ctxPath, Gateways: &[]string{"edge"}}},
	)
	defer closeFn()

	err := runDeploy(context.Background(), &DeployOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Provider: "openai", Gateways: []string{"edge"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(*calls))
	}
	if c := (*calls)[0]; c.method != "GET" || c.path != "/llm-providers/openai/gateway-config" {
		t.Errorf("first call = %s %s", c.method, c.path)
	}
	if c := (*calls)[1]; c.method != "PUT" || c.path != "/llm-providers/openai/gateway-config" {
		t.Errorf("second call = %s %s", c.method, c.path)
	}
	cfg := gatewayConfigOf(t, (*calls)[1].body)
	if got, _ := json.Marshal(cfg["gateways"]); string(got) != `["edge"]` {
		t.Errorf("gateways = %s, want [\"edge\"]", got)
	}
	if cfg["context"] != "/openai" {
		t.Errorf("context = %v, want the current /openai kept", cfg["context"])
	}
	if mode := cfg["accessControl"].(map[string]any)["mode"]; mode != "deny_all" {
		t.Errorf("accessControl.mode = %v, want the current deny_all kept", mode)
	}
	if _, ok := cfg["warnings"]; ok {
		t.Errorf("warnings are read-only and must not be sent back: %v", cfg["warnings"])
	}
	if decodeEnvelope(t, out.String())["data"] == nil {
		t.Error("expected the saved config in the envelope")
	}
}

func TestDeploy_FlagsOverrideTheCurrentSettings(t *testing.T) {
	io, _, _ := newTestIO(true)
	ctxPath := "/openai"
	clientFn, calls, closeFn := newSequenceClient(t,
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{Context: &ctxPath}},
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{}},
	)
	defer closeFn()

	err := runDeploy(context.Background(), &DeployOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Provider: "openai", Gateways: []string{"edge"},
		Context: "/v2", AccessMode: "allow_all",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cfg := gatewayConfigOf(t, (*calls)[1].body)
	if cfg["context"] != "/v2" {
		t.Errorf("context = %v, want /v2", cfg["context"])
	}
	if mode := cfg["accessControl"].(map[string]any)["mode"]; mode != "allow_all" {
		t.Errorf("accessControl.mode = %v, want allow_all", mode)
	}
}

func TestDeploy_ReportsWarnings(t *testing.T) {
	io, _, errOut := newTestIO(true)
	io.JSON = false
	clientFn, _, closeFn := newSequenceClient(t,
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{}},
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{Warnings: &[]string{"edge: unreachable"}}},
	)
	defer closeFn()

	if err := runDeploy(context.Background(), &DeployOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Provider: "openai", Gateways: []string{"edge"},
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "edge: unreachable") {
		t.Errorf("stderr lacks the warning: %q", errOut.String())
	}
}

func TestDeploy_NotFound(t *testing.T) {
	io, out, _ := newTestIO(true)
	clientFn, calls, closeFn := newSequenceClient(t,
		reply{http.StatusNotFound, amsvc.ErrorResponse{Code: "LLM_PROVIDER_NOT_FOUND", Message: "missing"}},
	)
	defer closeFn()

	err := runDeploy(context.Background(), &DeployOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Provider: "nope", Gateways: []string{"edge"},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(*calls) != 1 {
		t.Errorf("calls = %d, want 1", len(*calls))
	}
	if code := decodeEnvelope(t, out.String())["error"].(map[string]any)["code"]; code != "LLM_PROVIDER_NOT_FOUND" {
		t.Errorf("code = %v", code)
	}
}

func TestDeploy_MalformedGateway(t *testing.T) {
	runTreeExpectViolation(t, []string{"llm-provider", "deploy", "openai", "--gateways", "acme/edge"}, "must not contain '/'")
}

func TestCreate_GatewaySettingsNeedGateways(t *testing.T) {
	runTreeExpectViolation(t, []string{"llm-provider", "create", "p", "--display-name", "X", "--template", "openai", "--context", "/x", "--access-mode", "deny_all"},
		"--context applies to the gateway deployment", "--access-mode applies to the gateway deployment")
}

func retryMessage(t *testing.T, o *CreateOptions) string {
	t.Helper()
	io, out, _ := newTestIO(true)
	clientFn, _, closeFn := newSequenceClient(t,
		reply{http.StatusCreated, sampleProviderResponse()},
		reply{http.StatusBadRequest, amsvc.ErrorResponse{Code: "GATEWAY_NOT_FOUND", Message: "nope"}},
	)
	defer closeFn()
	o.IO, o.ProviderClient, o.Scope = io, clientFn, baseScope()
	o.ID, o.DisplayName, o.Template, o.AuthType = "openai", "OpenAI", "openai", "api-key"
	if err := runCreate(context.Background(), o); err == nil {
		t.Fatal("expected an error")
	}
	msg, _ := decodeEnvelope(t, out.String())["error"].(map[string]any)["message"].(string)
	return msg
}

// A failed second call leaves the provider with no gateway config, so a retry that left out a setting would deploy
// the server's default for it, not what the create meant.
func TestCreate_RetryCommandCarriesTheEffectiveSettings(t *testing.T) {
	msg := retryMessage(t, &CreateOptions{Gateways: []string{"edge"}})
	if !strings.Contains(msg, "--gateways edge --context / --access-mode allow_all") {
		t.Errorf("default retry command incomplete: %q", msg)
	}
	msg = retryMessage(t, &CreateOptions{Gateways: []string{"edge"}, Context: "/openai", AccessMode: "deny_all"})
	if !strings.Contains(msg, "--gateways edge --context /openai --access-mode deny_all") {
		t.Errorf("non-default retry command incomplete: %q", msg)
	}
}

func TestDeploy_NoneUndeploysEverywhere(t *testing.T) {
	io, _, _ := newTestIO(true)
	clientFn, calls, closeFn := newSequenceClient(t,
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{Gateways: &[]string{"old"}}},
		reply{http.StatusOK, amsvc.LlmProviderGatewayConfig{Gateways: &[]string{}}},
	)
	defer closeFn()
	if err := runDeploy(context.Background(), &DeployOptions{
		IO: io, Client: clientFn, Scope: baseScope(), Provider: "openai", None: true,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cfg := gatewayConfigOf(t, (*calls)[1].body)
	if got, _ := json.Marshal(cfg["gateways"]); string(got) != `[]` {
		t.Errorf("gateways = %s, want an explicit []", got)
	}
}

func TestDeploy_NoneExcludesGateways(t *testing.T) {
	runTreeExpectViolation(t, []string{"llm-provider", "deploy", "openai", "--none", "--gateways", "edge"},
		"--none and --gateways are mutually exclusive")
}

func TestDeploy_NeedsGatewaysOrNone(t *testing.T) {
	runTreeExpectViolation(t, []string{"llm-provider", "deploy", "openai"}, "one of --gateways or --none is required")
}

func TestCreate_RetryCommandQuotesShellSpecials(t *testing.T) {
	msg := retryMessage(t, &CreateOptions{Gateways: []string{"it's", "edge"}, Context: "/my api*"})
	want := `amctl llm-provider deploy openai --gateways 'it'\''s,edge' --context '/my api*' --access-mode allow_all`
	if !strings.Contains(msg, want) {
		t.Errorf("hint %q lacks %q", msg, want)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"plain-1_2.3/x:y,z=@": "plain-1_2.3/x:y,z=@",
		"a b":                 `'a b'`,
		"$HOME;rm":            `'$HOME;rm'`,
		"":                    `''`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
