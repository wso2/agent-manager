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
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

const (
	gwDefault = "11111111-1111-1111-1111-111111111111"
	gwEdge    = "22222222-2222-2222-2222-222222222222"
	gwSpare   = "33333333-3333-3333-3333-333333333333"
)

func providerBody() map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "LlmProvider",
		"metadata": map[string]any{"name": "openai-main", "creationTimestamp": "2026-12-15T03:12:48Z"},
		"spec": map[string]any{"displayName": "OpenAI main", "template": "openai",
			"upstream": map[string]any{"main": map[string]any{"url": "https://api.openai.com/v1",
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "sk-SECRET"}}}},
	}
}

func gatewayDoc(name, uid string) map[string]any {
	return map[string]any{"apiVersion": v1, "kind": "Gateway", "metadata": map[string]any{"name": name, "uid": uid},
		"spec": map[string]any{"displayName": name}}
}

func gatewayList() stubResp {
	return stubResp{200, map[string]any{"list": []any{
		gatewayDoc("default", gwDefault), gatewayDoc("edge", gwEdge), gatewayDoc("spare", gwSpare)}}}
}

func showRoutes() map[string]stubResp {
	return map[string]stubResp{
		"GET /llm-providers/openai-main": {200, providerBody()},
		"GET /llm-providers/openai-main/gateway-config": {200, map[string]any{"context": "/openai", "inCatalog": false,
			"gateways": []string{"default", "edge", "spare", "gone"}}},
		"GET /llm-providers/openai-main/deployments": {200, []map[string]any{
			{"deploymentId": gwDefault, "artifactId": gwDefault, "gatewayId": gwDefault, "name": "a", "organizationId": gwDefault,
				"status": "DEPLOYED", "createdAt": "2026-12-15T03:00:00Z"},
			// An older FAILED on default is superseded by the newer DEPLOYED.
			{"deploymentId": gwDefault, "artifactId": gwDefault, "gatewayId": gwDefault, "name": "b", "organizationId": gwDefault,
				"status": "FAILED", "createdAt": "2026-12-14T03:00:00Z"},
			{"deploymentId": gwEdge, "artifactId": gwEdge, "gatewayId": gwEdge, "name": "c", "organizationId": gwEdge,
				"status": "FAILED", "statusReason": "GATEWAY_PROCESSING_ERROR", "createdAt": "2026-12-15T03:00:00Z"},
			// ARCHIVED never counts.
			{"deploymentId": gwSpare, "artifactId": gwSpare, "gatewayId": gwSpare, "name": "d", "organizationId": gwSpare,
				"status": "ARCHIVED", "createdAt": "2026-12-15T04:00:00Z"},
		}},
		"GET /gateways":      gatewayList(),
		"GET /gateways/gone": {404, map[string]any{"code": "NOT_FOUND", "message": "no gateway"}},
	}
}

func runShowWith(t *testing.T, routes map[string]stubResp, json bool) (string, string, error) {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	ios.JSON = json
	err := runShow(context.Background(), &ShowOptions{IO: ios, Client: serve(t, routes), Scope: baseScope(), Name: "openai-main"})
	return out.String(), errOut.String(), err
}

func TestShowListsEachGatewayStatus(t *testing.T) {
	out, _, err := runShowWith(t, showRoutes(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"name:          openai-main", "template:      openai",
		"upstream:      https://api.openai.com/v1  (auth: api-key in Authorization)",
		"context:       /openai", "in catalog:    no", "created:       2026-12-15",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	rows := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Split(l, "\t"); len(f) >= 2 {
			rows[f[0]] = strings.Join(f[1:], "|")
		}
	}
	want := map[string]string{
		"default": "DEPLOYED|", "edge": "FAILED|GATEWAY_PROCESSING_ERROR",
		"spare": "NOT DEPLOYED|", "gone": "GATEWAY NOT FOUND|",
	}
	for gw, w := range want {
		if rows[gw] != w {
			t.Errorf("gateway %s = %q, want %q\n%s", gw, rows[gw], w, out)
		}
	}
	if strings.Contains(out, "sk-SECRET") {
		t.Fatal("the auth value was printed")
	}
}

func TestShowJSON(t *testing.T) {
	out, _, err := runShowWith(t, showRoutes(), true)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			Provider struct {
				Metadata struct{ Name string } `json:"metadata"`
			} `json:"provider"`
			GatewayConfig *amsvc.LlmProviderGatewayConfig `json:"gatewayConfig"`
			Gateways      []GatewayState                  `json:"gateways"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if env.Data.Provider.Metadata.Name != "openai-main" || env.Data.GatewayConfig == nil || len(env.Data.Gateways) != 4 ||
		env.Data.Gateways[1] != (GatewayState{Gateway: "edge", Status: "FAILED", Reason: "GATEWAY_PROCESSING_ERROR"}) {
		t.Fatalf("data = %+v", env.Data)
	}
}

func TestShowModuleOffStillShowsProvider(t *testing.T) {
	routes := showRoutes()
	routes["GET /llm-providers/openai-main/gateway-config"] = stubResp{501, map[string]any{"code": "module_disabled", "message": "off"}}
	out, errOut, err := runShowWith(t, routes, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "name:          openai-main") || !strings.Contains(errOut, "AI Gateway is disabled") {
		t.Fatalf("out=%q err=%q", out, errOut)
	}
}

func TestShowNoGateways(t *testing.T) {
	routes := showRoutes()
	routes["GET /llm-providers/openai-main/gateway-config"] = stubResp{200, map[string]any{"context": "/openai"}}
	routes["GET /llm-providers/openai-main/deployments"] = stubResp{200, []map[string]any{}}
	out, _, err := runShowWith(t, routes, false)
	if err != nil || !strings.Contains(out, "gateways:      none") || !strings.Contains(out, "in catalog:    yes") {
		t.Fatalf("err=%v out=%q", err, out)
	}
}

func TestShowNotFound(t *testing.T) {
	routes := map[string]stubResp{"GET /llm-providers/openai-main": {404, map[string]any{"code": "NOT_FOUND", "message": "no provider"}}}
	if _, _, err := runShowWith(t, routes, false); err == nil {
		t.Fatal("want an error for a missing provider")
	}
}

// A gateway the provider was removed from stays listed while its deployment
// is undeploying, or failed to undeploy; a finished removal does not.
func TestShowListsGatewaysBeingRemoved(t *testing.T) {
	routes := showRoutes()
	routes["GET /llm-providers/openai-main/gateway-config"] = stubResp{200, map[string]any{"context": "/openai", "gateways": []string{}}}
	routes["GET /llm-providers/openai-main/deployments"] = stubResp{200, []map[string]any{
		{"deploymentId": gwEdge, "artifactId": gwEdge, "gatewayId": gwEdge, "name": "a", "organizationId": gwEdge,
			"status": "FAILED", "statusDesired": "UNDEPLOYED", "statusReason": "GATEWAY_PROCESSING_ERROR", "createdAt": "2026-12-15T03:00:00Z"},
		{"deploymentId": gwDefault, "artifactId": gwDefault, "gatewayId": gwDefault, "name": "b", "organizationId": gwDefault,
			"status": "UNDEPLOYING", "statusDesired": "UNDEPLOYED", "createdAt": "2026-12-15T03:00:00Z"},
		{"deploymentId": gwSpare, "artifactId": gwSpare, "gatewayId": gwSpare, "name": "c", "organizationId": gwSpare,
			"status": "UNDEPLOYED", "statusDesired": "UNDEPLOYED", "createdAt": "2026-12-15T03:00:00Z"},
	}}
	out, _, err := runShowWith(t, routes, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"default\tUNDEPLOYING\tremoving", "edge\tFAILED\tremoving: GATEWAY_PROCESSING_ERROR"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "spare") {
		t.Errorf("a finished removal is listed:\n%s", out)
	}
	if !strings.Contains(out, "default\tUNDEPLOYING") || strings.Index(out, "default") > strings.Index(out, "edge") {
		t.Errorf("rows not sorted by gateway:\n%s", out)
	}
}

// With no placement and no deployment, no gateway call is made.
func TestShowNoGatewaysSkipsGatewayList(t *testing.T) {
	routes := showRoutes()
	routes["GET /llm-providers/openai-main/gateway-config"] = stubResp{200, map[string]any{"context": "/openai"}}
	routes["GET /llm-providers/openai-main/deployments"] = stubResp{200, []map[string]any{}}
	delete(routes, "GET /gateways")
	out, _, err := runShowWith(t, routes, false)
	if err != nil || !strings.Contains(out, "gateways:      none") {
		t.Fatalf("err=%v out=%q", err, out)
	}
}

// show completes a provider for its one argument and nothing after it;
// without a configured org the completion is empty rather than an error.
func TestShowCompletesNames(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: filepath.Join(t.TempDir(), "config.yaml"), Instances: map[string]config.Instance{}}
	cmd := NewShowCmd(cmdutil.NewFactory(cfg, io))
	cmd.SetContext(context.Background())
	for _, args := range [][]string{nil, {"x"}} {
		got, dir := cmd.ValidArgsFunction(cmd, args, "")
		if got != nil || dir != cobra.ShellCompDirectiveNoFileComp {
			t.Errorf("args %v: got %v, %v", args, got, dir)
		}
	}
}

// A placed gateway the paged list missed is looked up by handle before it is
// reported missing, and keeps its deployment status.
func TestShowLooksUpGatewayMissingFromList(t *testing.T) {
	routes := showRoutes()
	routes["GET /gateways"] = stubResp{200, map[string]any{"list": []any{gatewayDoc("default", gwDefault), gatewayDoc("spare", gwSpare)}}}
	routes["GET /gateways/edge"] = stubResp{200, gatewayDoc("edge", gwEdge)}
	out, _, err := runShowWith(t, routes, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "edge\tFAILED\tGATEWAY_PROCESSING_ERROR") || strings.Contains(out, gwEdge) {
		t.Errorf("edge reported missing or by UUID:\n%s", out)
	}
	if !strings.Contains(out, "gone\tGATEWAY NOT FOUND") {
		t.Errorf("gone not reported missing:\n%s", out)
	}
}

// A failed lookup is an error, not a missing gateway.
func TestShowGatewayLookupError(t *testing.T) {
	routes := showRoutes()
	routes["GET /gateways/gone"] = stubResp{500, map[string]any{"code": "INTERNAL", "message": "boom"}}
	if _, _, err := runShowWith(t, routes, false); err == nil {
		t.Fatal("want an error")
	}
}
