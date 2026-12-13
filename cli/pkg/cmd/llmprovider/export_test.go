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
	"strings"
	"testing"
)

func providerRoutes() map[string]stubResp {
	auth := map[string]any{"type": "api-key", "header": "Authorization", "value": "***REDACTED***"}
	return map[string]stubResp{
		"GET /llm-providers/openai-main": {200, map[string]any{
			"apiVersion": v1, "kind": "LlmProvider",
			"metadata": map[string]any{"name": "openai-main", "uid": "11111111-1111-1111-1111-111111111111", "creationTimestamp": "2026-01-02T03:04:05Z"},
			"spec": map[string]any{"displayName": "OpenAI", "template": "openai",
				"upstream": map[string]any{
					"main":    map[string]any{"url": "https://api.openai.com", "auth": auth},
					"sandbox": map[string]any{"url": "https://sandbox.openai.com", "auth": auth},
				}},
			"status": map[string]any{"createdBy": "admin"},
		}},
		"GET /llm-providers/openai-main/gateway-config": {200, map[string]any{"context": "/openai", "gateways": []any{"blue"}}},
	}
}

func TestExportCmd_PrintsDocumentAndListsPlaceholders(t *testing.T) {
	out, errOut, err := exportRun(t, serve(t, providerRoutes()), "openai-main")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "apiVersion: "+v1+"\nkind: LlmProvider\nmetadata:\n  name: openai-main\nspec:\n") {
		t.Errorf("stdout = %q", out)
	}
	if strings.Contains(out, "REDACTED") || !strings.Contains(out, "${env:CHOREO_AM_OPENAI_MAIN_API_KEY}") ||
		!strings.Contains(out, "${env:CHOREO_AM_OPENAI_MAIN_SANDBOX_API_KEY}") {
		t.Errorf("secrets not placeholders:\n%s", out)
	}
	want := "Set these before apply:\n  CHOREO_AM_OPENAI_MAIN_API_KEY\n  CHOREO_AM_OPENAI_MAIN_SANDBOX_API_KEY\n"
	if errOut != want {
		t.Errorf("stderr = %q, want %q", errOut, want)
	}
}

func TestExportCmd_RoundTripsThroughApply(t *testing.T) {
	client := serve(t, providerRoutes())
	out, _, err := exportRun(t, client, "openai-main")
	if err != nil {
		t.Fatal(err)
	}
	planUnchanged(t, client, out, map[string]string{
		"CHOREO_AM_OPENAI_MAIN_API_KEY": "k1", "CHOREO_AM_OPENAI_MAIN_SANDBOX_API_KEY": "k2",
	})
}

func TestExportCmd_WarnsWhenGatewayIsOff(t *testing.T) {
	routes := providerRoutes()
	routes["GET /llm-providers/openai-main/gateway-config"] = stubResp{501, map[string]any{"code": "MODULE_DISABLED", "message": "off"}}
	out, errOut, err := exportRun(t, serve(t, routes), "openai-main")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "gatewayConfig") || !strings.Contains(errOut, "Warning: AI Gateway is disabled") {
		t.Errorf("stdout = %q, stderr = %q", out, errOut)
	}
}

func TestExportCmd_NotFoundNamesProvider(t *testing.T) {
	routes := map[string]stubResp{"GET /llm-providers/ghost": {404, map[string]any{"code": "LLM_PROVIDER_NOT_FOUND", "message": "x"}}}
	_, errOut, err := exportRun(t, serve(t, routes), "ghost")
	if err == nil || !strings.Contains(errOut, `LLM provider "ghost" not found`) {
		t.Errorf("err = %v, stderr = %q", err, errOut)
	}
}

func TestExportCmd_RejectsBadName(t *testing.T) {
	_, _, err := exportRun(t, serve(t, nil), "../x")
	if err == nil {
		t.Fatal("want a validation error")
	}
}
