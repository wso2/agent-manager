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

package kinds

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

const (
	provKey   = "GET /llm-providers/openai-main"
	provPost  = "POST /llm-providers"
	provPut   = "PUT /llm-providers/openai-main"
	provDel   = "DELETE /llm-providers/openai-main"
	gwcfgGet  = "GET /llm-providers/openai-main/gateway-config"
	gwcfgPut  = "PUT /llm-providers/openai-main/gateway-config"
	provDeps  = "GET /llm-providers/openai-main/deployments"
	gwBlue    = "GET /gateways/blue"
	gwGreen   = "GET /gateways/green"
	blueUID   = "11111111-1111-1111-1111-111111111111"
	greenUID  = "22222222-2222-2222-2222-222222222222"
	notFoundB = "none"
)

func nf() map[string]any { return map[string]any{"code": "X", "message": notFoundB} }

func providerSpec(key string) map[string]any {
	return map[string]any{
		"displayName": "OpenAI",
		"template":    "openai",
		"upstream": map[string]any{
			"main": map[string]any{
				"url":  "https://api.openai.com",
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": key},
			},
		},
	}
}

func providerDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindLlmProvider, Name: "openai-main",
		Body: map[string]any{"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "LlmProvider",
			"metadata": map[string]any{"name": "openai-main"}, "spec": spec}}
}

func providerBody(spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "LlmProvider",
		"metadata": map[string]any{"name": "openai-main"}, "spec": spec}
}

func TestLlmProviderCreate(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, map[string]route{
		provKey:  {status: 404, body: nf(), noProject: true},
		provPost: {status: 201, body: providerBody(providerSpec("***REDACTED***")), capture: &posted, noProject: true},
	})
	ch, _, err := planApply(t, NewLlmProvider(c), providerDoc(providerSpec("sk-secret")), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{provPost}) {
		t.Errorf("writes = %v", got)
	}
	if posted["kind"] != "LlmProvider" || !reflect.DeepEqual(posted["spec"], providerSpec("sk-secret")) {
		t.Errorf("posted = %v", posted)
	}
	if q := s.rawQueries(provPost); len(q) != 1 || q[0] != "" {
		t.Errorf("provider is org-level, query = %v", q)
	}
}

func TestLlmProviderRedactedKeyUnchanged(t *testing.T) {
	c, s := newServer(t, map[string]route{
		provKey: {status: 200, body: providerBody(providerSpec("***REDACTED***")), noProject: true},
	})
	ch, err := NewLlmProvider(c).Plan(context.Background(), providerDoc(providerSpec("sk-secret")), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if len(s.writes()) != 0 {
		t.Errorf("writes = %v", s.writes())
	}
}

func TestLlmProviderUpdateOnChange(t *testing.T) {
	var put map[string]any
	c, s := newServer(t, map[string]route{
		provKey: {status: 200, body: providerBody(providerSpec("***REDACTED***")), noProject: true},
		provPut: {status: 200, body: providerBody(providerSpec("x")), capture: &put, noProject: true},
	})
	want := providerSpec("sk-secret")
	want["displayName"] = "OpenAI Main"
	ch, _, err := planApply(t, NewLlmProvider(c), providerDoc(want), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.displayName"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{provPut}) {
		t.Errorf("writes = %v", got)
	}
	if !reflect.DeepEqual(put["spec"], want) {
		t.Errorf("put spec = %v", put["spec"])
	}
}

func TestLlmProviderDelete(t *testing.T) {
	c, _ := newServer(t, map[string]route{provDel: {status: 204, noProject: true}})
	act, err := NewLlmProvider(c).Delete(context.Background(), providerDoc(nil), false)
	if err != nil || act != apply.Deleted {
		t.Fatalf("act = %v, err = %v", act, err)
	}

	c, _ = newServer(t, map[string]route{provDel: {status: 404, body: nf(), noProject: true}})
	act, err = NewLlmProvider(c).Delete(context.Background(), providerDoc(nil), false)
	if err != nil || act != apply.Absent {
		t.Fatalf("404: act = %v, err = %v", act, err)
	}

	c, _ = newServer(t, map[string]route{provDel: {status: 409, noProject: true,
		body: map[string]any{"code": "CONFLICT", "message": "used by 2 proxies"}}})
	_, err = NewLlmProvider(c).Delete(context.Background(), providerDoc(nil), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || !strings.Contains(ce.Message, "used by 2 proxies") {
		t.Fatalf("409 err = %v", err)
	}
}

func TestLlmProviderDeleteDryRun(t *testing.T) {
	c, s := newServer(t, map[string]route{provKey: {status: 200, body: providerBody(providerSpec("x")), noProject: true}})
	act, err := NewLlmProvider(c).Delete(context.Background(), providerDoc(nil), true)
	if err != nil || act != apply.WouldDelete || len(s.writes()) != 0 {
		t.Fatalf("act = %v, err = %v, writes = %v", act, err, s.writes())
	}
	c, _ = newServer(t, map[string]route{provKey: {status: 404, body: nf(), noProject: true}})
	act, err = NewLlmProvider(c).Delete(context.Background(), providerDoc(nil), true)
	if err != nil || act != apply.Absent {
		t.Fatalf("act = %v, err = %v", act, err)
	}
}

func gwConfigDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindLlmProviderGatewayConfig, Name: "openai-main",
		Body: map[string]any{"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "LlmProviderGatewayConfig",
			"metadata": map[string]any{"name": "openai-main"}, "spec": spec}}
}

func TestGatewayConfigPutsSpec(t *testing.T) {
	var put map[string]any
	c, s := newServer(t, map[string]route{
		gwcfgGet: {status: 200, noProject: true, body: map[string]any{"context": "/old", "inCatalog": true, "warnings": []any{"x"}}},
		gwcfgPut: {status: 200, noProject: true, body: map[string]any{"context": "/openai"}, capture: &put},
	})
	spec := map[string]any{"context": "/openai", "inCatalog": true, "gateways": []any{"blue"}}
	ch, _, err := planApply(t, NewLlmProviderGatewayConfig(c), gwConfigDoc(spec), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.context", "spec.gateways"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{gwcfgPut}) {
		t.Errorf("writes = %v", got)
	}
	if !reflect.DeepEqual(put, spec) {
		t.Errorf("put body = %v", put)
	}
}

func TestGatewayConfigUnchangedIgnoresWarnings(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		gwcfgGet: {status: 200, noProject: true, body: map[string]any{"context": "/openai", "gateways": []any{"green", "blue"}, "warnings": []any{"x"}}},
	})
	spec := map[string]any{"context": "/openai", "gateways": []any{"blue", "green"}}
	ch, err := NewLlmProviderGatewayConfig(c).Plan(context.Background(), gwConfigDoc(spec), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
}

func TestGatewayConfigDryRunProviderMissing(t *testing.T) {
	c, _ := newServer(t, map[string]route{gwcfgGet: {status: 404, body: nf(), noProject: true}})
	spec := map[string]any{"context": "/openai", "inCatalog": true}
	ch, err := NewLlmProviderGatewayConfig(c).Plan(context.Background(), gwConfigDoc(spec), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.context", "spec.inCatalog"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
}

func TestGatewayConfigDeleteIsKept(t *testing.T) {
	c, s := newServer(t, map[string]route{})
	act, err := NewLlmProviderGatewayConfig(c).Delete(context.Background(), gwConfigDoc(nil), false)
	if err != nil || act != apply.Kept || len(s.order) != 0 {
		t.Fatalf("act = %v, err = %v", act, err)
	}
}

func gwBody(uid string) route {
	return route{status: 200, noProject: true, body: map[string]any{"metadata": map[string]any{"name": "x", "uid": uid}}}
}

func dep(gw, status string) map[string]any {
	return map[string]any{"gatewayId": gw, "status": status, "name": "d", "deploymentId": blueUID, "artifactId": blueUID, "createdAt": "2026-01-01T00:00:00Z"}
}

func settle(t *testing.T, deps []any, spec map[string]any) apply.Settled {
	t.Helper()
	c, _ := newServer(t, map[string]route{
		gwBlue: gwBody(blueUID), gwGreen: gwBody(greenUID),
		provDeps: {status: 200, noProject: true, body: deps},
	})
	st, err := NewLlmProviderGatewayConfig(c).Settle(context.Background(), gwConfigDoc(spec))
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	return st
}

func TestGatewayConfigSettle(t *testing.T) {
	both := map[string]any{"gateways": []any{"blue", "green"}}
	if st := settle(t, []any{dep(blueUID, "DEPLOYED"), dep(greenUID, "DEPLOYED")}, both); !st.Done || st.Failed {
		t.Errorf("deployed: %+v", st)
	}
	if st := settle(t, []any{dep(blueUID, "DEPLOYED"), dep(greenUID, "DEPLOYING")}, both); st.Done {
		t.Errorf("deploying: %+v", st)
	}
	if st := settle(t, []any{dep(blueUID, "DEPLOYED")}, both); st.Done {
		t.Errorf("green missing: %+v", st)
	}
	st := settle(t, []any{dep(blueUID, "DEPLOYED"), dep(greenUID, "FAILED")}, both)
	if !st.Done || !st.Failed || !strings.Contains(st.Detail, "green") || strings.Contains(st.Detail, "blue") {
		t.Errorf("failed: %+v", st)
	}
	if st := settle(t, []any{dep(blueUID, "ARCHIVED")}, map[string]any{"gateways": []any{"blue"}}); st.Done {
		t.Errorf("archived only: %+v", st)
	}
}

func TestGatewayConfigSettleNoGateways(t *testing.T) {
	c, s := newServer(t, map[string]route{})
	st, err := NewLlmProviderGatewayConfig(c).Settle(context.Background(), gwConfigDoc(map[string]any{"context": "/x"}))
	if err != nil || !st.Done || len(s.order) != 0 {
		t.Fatalf("st = %+v, err = %v", st, err)
	}
}

func TestGatewayConfigSettleUnknownGatewayFailsAtOnce(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		gwBlue:   {status: 404, noProject: true, body: nf()},
		provDeps: {status: 200, noProject: true, body: []any{}},
	})
	st, err := NewLlmProviderGatewayConfig(c).Settle(context.Background(), gwConfigDoc(map[string]any{"gateways": []any{"blue"}}))
	if err != nil || !st.Done || !st.Failed || !strings.Contains(st.Detail, `"blue"`) {
		t.Fatalf("st = %+v, err = %v", st, err)
	}
}

// The PUT replaces every setting, so one the server holds that the file
// leaves out is cleared: Plan must report it whatever else changes.
func TestGatewayConfigOmittedSettingIsAChange(t *testing.T) {
	stored := map[string]any{"context": "/old", "inCatalog": true, "gateways": []any{},
		"security": map[string]any{"enabled": true}, "policies": []any{map[string]any{"name": "p"}}}
	c, _ := newServer(t, map[string]route{gwcfgGet: {status: 200, noProject: true, body: stored}})
	h := NewLlmProviderGatewayConfig(c)
	ch, err := h.Plan(context.Background(), gwConfigDoc(map[string]any{"context": "/new"}), false)
	if err != nil || !reflect.DeepEqual(ch.Fields, []string{"spec.context", "spec.policies", "spec.security"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	ch, err = h.Plan(context.Background(), gwConfigDoc(map[string]any{"context": "/old"}), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.policies", "spec.security"}) {
		t.Fatalf("same context: change = %+v, err = %v", ch, err)
	}
}

// What the server reports for settings never set (root context, in the
// catalog, no gateways) matches a file that leaves them out.
func TestGatewayConfigServerDefaultsMatchOmitted(t *testing.T) {
	stored := map[string]any{"context": "/", "inCatalog": true, "gateways": []any{}}
	c, _ := newServer(t, map[string]route{gwcfgGet: {status: 200, noProject: true, body: stored}})
	ch, err := NewLlmProviderGatewayConfig(c).Plan(context.Background(), gwConfigDoc(map[string]any{}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	stored["inCatalog"] = false
	c, _ = newServer(t, map[string]route{gwcfgGet: {status: 200, noProject: true, body: stored}})
	ch, err = NewLlmProviderGatewayConfig(c).Plan(context.Background(), gwConfigDoc(map[string]any{}), false)
	if err != nil || !reflect.DeepEqual(ch.Fields, []string{"spec.inCatalog"}) {
		t.Fatalf("inCatalog absent is true: change = %+v, err = %v", ch, err)
	}
}

// A gateway the PUT could not redeploy keeps its previous DEPLOYED record, so
// Settle must not take that record as this write's deployment.
func TestGatewayConfigSettleFailsAfterDeployWarning(t *testing.T) {
	warn := "could not deploy to gateway " + greenUID + ": deploy failed"
	c, _ := newServer(t, map[string]route{
		gwcfgGet: {status: 200, noProject: true, body: map[string]any{"context": "/old", "gateways": []any{"blue", "green"}}},
		gwcfgPut: {status: 200, noProject: true, body: map[string]any{"context": "/new", "warnings": []any{warn}}},
		gwBlue:   gwBody(blueUID), gwGreen: gwBody(greenUID),
		provDeps: {status: 200, noProject: true, body: []any{dep(blueUID, "DEPLOYED"), dep(greenUID, "DEPLOYED")}},
	})
	h := NewLlmProviderGatewayConfig(c)
	d := gwConfigDoc(map[string]any{"context": "/new", "gateways": []any{"blue", "green"}})
	if _, _, err := planApply(t, h, d, false); err != nil {
		t.Fatal(err)
	}
	st, err := h.Settle(context.Background(), d)
	if err != nil || !st.Done || !st.Failed || !strings.Contains(st.Detail, warn) {
		t.Fatalf("settle = %+v, %v", st, err)
	}
}
