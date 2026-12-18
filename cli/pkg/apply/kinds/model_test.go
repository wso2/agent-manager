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
	modelGet    = "GET /models/chat"
	modelPost   = "POST /models"
	modelPut    = "PUT /models/chat"
	modelDel    = "DELETE /models/chat"
	modelGwGet  = "GET /models/chat/gateway-config"
	modelGwPut  = "PUT /models/chat/gateway-config"
	epGet       = "GET /model-endpoints/partners"
	epPost      = "POST /model-endpoints"
	epPut       = "PUT /model-endpoints/partners"
	epDel       = "DELETE /model-endpoints/partners"
	epGwGet     = "GET /model-endpoints/partners/gateway-config"
	epGwPut     = "PUT /model-endpoints/partners/gateway-config"
	v1          = "ai-control-plane.choreolabs.com/v1"
	conflictMsg = "Models still name the endpoint"
)

func modelSpec() map[string]any {
	return map[string]any{
		"displayName": "Chat", "version": "v1.0", "modelName": "chat-standard",
		"targets": []any{map[string]any{"provider": "openai-main", "name": "gpt-4o-mini"}},
	}
}

func coreModelDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindModel, Name: "chat", Body: map[string]any{"apiVersion": v1, "kind": "Model",
		"metadata": map[string]any{"name": "chat"}, "spec": spec}}
}

func modelBody(spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": v1, "kind": "Model", "metadata": map[string]any{"name": "chat"}, "spec": spec,
		"status": map[string]any{"createdBy": "admin"}}
}

func endpointSpec() map[string]any {
	return map[string]any{"displayName": "Partners", "version": "v1.0", "context": "/partners/v1"}
}

func endpointDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindModelEndpoint, Name: "partners", Body: map[string]any{"apiVersion": v1,
		"kind": "ModelEndpoint", "metadata": map[string]any{"name": "partners"}, "spec": spec}}
}

func endpointBody(spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": v1, "kind": "ModelEndpoint", "metadata": map[string]any{"name": "partners"}, "spec": spec}
}

func noProject(routes map[string]route) map[string]route {
	for k, r := range routes {
		r.noProject = true
		routes[k] = r
	}
	return routes
}

func TestModelCreate(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, noProject(map[string]route{
		modelGet:  {status: 404, body: nf()},
		modelPost: {status: 201, body: modelBody(modelSpec()), capture: &posted},
	}))
	ch, _, err := planApply(t, NewModel(c), coreModelDoc(modelSpec()), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{modelPost}) {
		t.Errorf("writes = %v", got)
	}
	if posted["kind"] != "Model" || !reflect.DeepEqual(posted["spec"], modelSpec()) {
		t.Errorf("posted = %v", posted)
	}
}

func TestModelUnchangedAndUpdated(t *testing.T) {
	have := modelSpec()
	have["endpoints"] = []any{"openai"}
	var put map[string]any
	c, s := newServer(t, noProject(map[string]route{
		modelGet: {status: 200, body: modelBody(have)},
		modelPut: {status: 200, body: modelBody(have), capture: &put},
	}))
	// An empty endpoints list is stored as the built-in endpoint: no change.
	same := modelSpec()
	same["endpoints"] = []any{}
	ch, err := NewModel(c).Plan(context.Background(), coreModelDoc(same), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	ch, err = NewModel(c).Plan(context.Background(), coreModelDoc(same), true)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("resend change = %+v, err = %v", ch, err)
	}
	changed := modelSpec()
	changed["modelName"] = "chat-premium"
	ch, _, err = planApply(t, NewModel(c), coreModelDoc(changed), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.modelName"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{modelPut}) {
		t.Errorf("writes = %v", got)
	}
	if !reflect.DeepEqual(put["spec"], changed) {
		t.Errorf("put spec = %v", put["spec"])
	}
}

// The server's refusal (another Model has the name, a managed field) is
// passed through with its code and message.
func TestModelServerRefusalsPassThrough(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{
		modelGet:  {status: 404, body: nf()},
		modelPost: {status: 409, body: map[string]any{"code": "MODEL_NAME_IN_USE", "message": "Model x has the name"}},
	}))
	_, _, err := planApply(t, NewModel(c), coreModelDoc(modelSpec()), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != "MODEL_NAME_IN_USE" || ce.Message != "Model x has the name" {
		t.Fatalf("err = %v", err)
	}
	c, _ = newServer(t, noProject(map[string]route{
		modelGet: {status: 200, body: modelBody(modelSpec())},
		modelPut: {status: 409, body: map[string]any{"code": "MANAGED_FIELD_LOCKED", "message": "modelName is the gateway's"}},
	}))
	changed := modelSpec()
	changed["modelName"] = "other"
	_, _, err = planApply(t, NewModel(c), coreModelDoc(changed), false)
	if !asCLI(err, &ce) || ce.Code != "MANAGED_FIELD_LOCKED" {
		t.Fatalf("err = %v", err)
	}
	c, _ = newServer(t, noProject(map[string]route{modelGet: {status: 500, body: map[string]any{"code": "BOOM", "message": "x"}}}))
	if _, err := NewModel(c).Plan(context.Background(), coreModelDoc(modelSpec()), false); !asCLI(err, &ce) || ce.Code != "BOOM" {
		t.Fatalf("err = %v", err)
	}
}

func TestModelDelete(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{modelDel: {seq: []route{
		{status: 204},
		{status: 404, body: nf()},
		{status: 409, body: map[string]any{"code": "MODEL_IN_USE", "message": "agents use it"}},
	}}}))
	h := NewModel(c)
	if act, err := h.Delete(context.Background(), coreModelDoc(nil), false); err != nil || act != apply.Deleted {
		t.Fatalf("act = %v, err = %v", act, err)
	}
	if act, err := h.Delete(context.Background(), coreModelDoc(nil), false); err != nil || act != apply.Absent {
		t.Fatalf("act = %v, err = %v", act, err)
	}
	_, err := h.Delete(context.Background(), coreModelDoc(nil), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != "MODEL_IN_USE" {
		t.Fatalf("err = %v", err)
	}
}

func TestModelDeleteDryRun(t *testing.T) {
	c, s := newServer(t, noProject(map[string]route{modelGet: {seq: []route{
		{status: 200, body: modelBody(modelSpec())},
		{status: 404, body: nf()},
		{status: 401, body: map[string]any{"code": "UNAUTHORIZED", "message": "x"}},
	}}}))
	h := NewModel(c)
	if act, err := h.Delete(context.Background(), coreModelDoc(nil), true); err != nil || act != apply.Deleted {
		t.Fatalf("act = %v, err = %v", act, err)
	}
	if act, err := h.Delete(context.Background(), coreModelDoc(nil), true); err != nil || act != apply.Absent {
		t.Fatalf("act = %v, err = %v", act, err)
	}
	if _, err := h.Delete(context.Background(), coreModelDoc(nil), true); err == nil {
		t.Fatal("want the 401")
	}
	if len(s.writes()) != 0 {
		t.Errorf("dry run wrote %v", s.writes())
	}
}

// A write redeploys a Model or endpoint where it is placed, so Settle waits for
// those gateways even when the file has no gateway config; one placed nowhere
// is settled at once.
func TestCoreSettleWaitsForPlacedGateways(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{modelGwGet: {seq: []route{
		{status: 200, body: map[string]any{}},
		{status: 200, body: map[string]any{"deployments": []any{deployment("blue", "DEPLOYING", ""), deployment("red", "UNDEPLOYED", "")}}},
		{status: 200, body: map[string]any{"deployments": []any{deployment("blue", "DEPLOYED", ""), deployment("red", "UNDEPLOYED", "")}}},
	}}}))
	h := NewModel(c)
	for i, want := range []bool{true, false, true} {
		if st, err := h.Settle(context.Background(), coreModelDoc(nil)); err != nil || st.Done != want || st.Failed {
			t.Fatalf("call %d: settle = %+v, %v", i, st, err)
		}
	}
	c, _ = newServer(t, noProject(map[string]route{epGwGet: {status: 200, body: map[string]any{
		"deployments": []any{deployment("blue", "FAILED", "MODEL_VALIDATION_FAILED")}}}}))
	if st, err := NewModelEndpoint(c).Settle(context.Background(), endpointDoc(nil)); err != nil || !st.Failed ||
		!strings.Contains(st.Detail, "blue (MODEL_VALIDATION_FAILED)") {
		t.Fatalf("endpoint settle = %+v, %v", st, err)
	}
}

// A file that leaves spec.endpoints or spec.inboundFormat out gets the
// server's default on a PUT, so the plan reports that change.
func TestOmittedDefaultsArePlanned(t *testing.T) {
	have := modelSpec()
	have["endpoints"] = []any{"partners"}
	c, _ := newServer(t, noProject(map[string]route{modelGet: {status: 200, body: modelBody(have)}}))
	ch, err := NewModel(c).Plan(context.Background(), coreModelDoc(modelSpec()), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.endpoints"}) {
		t.Fatalf("model change = %+v, err = %v", ch, err)
	}
	stored := endpointSpec()
	stored["inboundFormat"] = "anthropic"
	c, _ = newServer(t, noProject(map[string]route{epGet: {status: 200, body: endpointBody(stored)}}))
	ch, err = NewModelEndpoint(c).Plan(context.Background(), endpointDoc(endpointSpec()), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.inboundFormat"}) {
		t.Fatalf("endpoint change = %+v, err = %v", ch, err)
	}
	stored["inboundFormat"] = "openai"
	c, _ = newServer(t, noProject(map[string]route{epGet: {status: 200, body: endpointBody(stored)}}))
	if ch, err = NewModelEndpoint(c).Plan(context.Background(), endpointDoc(endpointSpec()), false); err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("openai endpoint change = %+v, err = %v", ch, err)
	}
}

func TestModelEndpointCreateUpdateDelete(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, noProject(map[string]route{
		epGet:  {seq: []route{{status: 404, body: nf()}, {status: 200, body: endpointBody(endpointSpec())}}},
		epPost: {status: 201, body: endpointBody(endpointSpec()), capture: &posted},
		epPut: {status: 409, body: map[string]any{"code": "MODEL_ENDPOINT_UNSERVABLE", "message": "would stop serving",
			"additionalData": map[string]any{"models": []any{map[string]any{"model": "chat", "reason": "no transformer"}}}}},
		epDel: {status: 409, body: map[string]any{"code": "MODEL_ENDPOINT_IN_USE", "message": conflictMsg,
			"additionalData": map[string]any{"models": []any{map[string]any{"model": "chat"}}}}},
	}))
	h := NewModelEndpoint(c)
	if h.Kind() != apply.KindModelEndpoint {
		t.Errorf("kind = %s", h.Kind())
	}
	ch, _, err := planApply(t, h, endpointDoc(endpointSpec()), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if posted["kind"] != "ModelEndpoint" {
		t.Errorf("posted = %v", posted)
	}
	changed := endpointSpec()
	changed["context"] = "/partners/v2"
	_, _, err = planApply(t, h, endpointDoc(changed), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != "MODEL_ENDPOINT_UNSERVABLE" || ce.AdditionalData["models"] == nil {
		t.Fatalf("err = %+v", err)
	}
	_, err = h.Delete(context.Background(), endpointDoc(nil), false)
	if !asCLI(err, &ce) || ce.Code != "MODEL_ENDPOINT_IN_USE" || ce.Message != conflictMsg {
		t.Fatalf("err = %+v", err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{epPost, epPut, epDel}) {
		t.Errorf("writes = %v", got)
	}
}

func modelGwDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindModelGatewayConfig, Name: "chat", Body: map[string]any{"spec": spec}}
}

func endpointGwDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindModelEndpointGatewayConfig, Name: "partners", Body: map[string]any{"spec": spec}}
}

func deployment(gw, status, reason string) map[string]any {
	d := map[string]any{"gatewayId": blueUID, "gatewayName": gw, "status": status}
	if reason != "" {
		d["reason"] = reason
	}
	return d
}

func TestModelGatewayConfigPlanAndPut(t *testing.T) {
	var put map[string]any
	have := map[string]any{"gateways": []any{"green", "blue"}, "deployments": []any{deployment("blue", "DEPLOYED", "")},
		"policies": []any{map[string]any{"name": "guard", "version": "v1"}}}
	c, s := newServer(t, noProject(map[string]route{
		modelGwGet: {status: 200, body: have},
		modelGwPut: {status: 200, body: map[string]any{"gateways": []any{"blue"}}, capture: &put},
	}))
	h := NewModelGatewayConfig(c)
	// The gateway order is not compared, and the observed deployments are not settings.
	same := map[string]any{"gateways": []any{"blue", "green"}, "policies": []any{map[string]any{"name": "guard", "version": "v1"}},
		"deployments": []any{}}
	ch, err := h.Plan(context.Background(), modelGwDoc(same), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	// Leaving the policies out clears them, so it is a change.
	ch, _, err = planApply(t, h, modelGwDoc(map[string]any{"gateways": []any{"blue"}}), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.gateways", "spec.policies"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if !reflect.DeepEqual(put, map[string]any{"gateways": []any{"blue"}}) {
		t.Errorf("put = %v", put)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{modelGwPut}) {
		t.Errorf("writes = %v", got)
	}
	if act, err := h.Delete(context.Background(), modelGwDoc(nil), false); err != nil || act != apply.Kept {
		t.Errorf("delete = %v, %v", act, err)
	}
}

func TestModelGatewayConfigDryRunModelMissing(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{modelGwGet: {status: 404, body: nf()}}))
	ch, err := NewModelGatewayConfig(c).Plan(context.Background(), modelGwDoc(map[string]any{"gateways": []any{"blue"}, "policies": []any{}}), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.gateways", "spec.policies"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
}

// A refusal of the placement (GATEWAY_PLACEMENT, PREREQUISITE_NOT_DEPLOYED) is
// the server's, passed through.
func TestModelGatewayConfigRefused(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{
		modelGwGet: {status: 200, body: map[string]any{}},
		modelGwPut: {status: 409, body: map[string]any{"code": "GATEWAY_PLACEMENT", "message": "two gateways of one environment"}},
	}))
	_, _, err := planApply(t, NewModelGatewayConfig(c), modelGwDoc(map[string]any{"gateways": []any{"blue", "green"}}), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != "GATEWAY_PLACEMENT" {
		t.Fatalf("err = %v", err)
	}
	c, _ = newServer(t, noProject(map[string]route{modelGwGet: {status: 501, body: map[string]any{"code": "MODULE_DISABLED", "message": "off", "module": "ai-gateway"}}}))
	if _, err := NewModelGatewayConfig(c).Plan(context.Background(), modelGwDoc(nil), false); !asCLI(err, &ce) || ce.Code != clierr.FeatureUnavailable {
		t.Fatalf("err = %v", err)
	}
}

func TestModelGatewayConfigSettle(t *testing.T) {
	cases := []struct {
		name   string
		deps   []any
		done   bool
		failed bool
		detail string
	}{
		{"pending without a record", nil, false, false, ""},
		{"pending while deploying", []any{deployment("blue", "DEPLOYING", "")}, false, false, ""},
		{"deployed", []any{deployment("blue", "DEPLOYED", "")}, true, false, ""},
		{"failed", []any{deployment("blue", "FAILED", "MODEL_VALIDATION_FAILED")}, true, true, "blue (MODEL_VALIDATION_FAILED)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newServer(t, noProject(map[string]route{modelGwGet: {status: 200, body: map[string]any{"deployments": tc.deps}}}))
			st, err := NewModelGatewayConfig(c).Settle(context.Background(), modelGwDoc(map[string]any{"gateways": []any{"blue"}}))
			if err != nil || st.Done != tc.done || st.Failed != tc.failed || !strings.Contains(st.Detail, tc.detail) {
				t.Fatalf("settled = %+v, err = %v", st, err)
			}
		})
	}
	// With no gateways named, the PUT still redeploys the Model where it is
	// placed: every placed gateway is waited for.
	c, _ := newServer(t, noProject(map[string]route{modelGwGet: {seq: []route{
		{status: 200, body: map[string]any{}},
		{status: 200, body: map[string]any{"deployments": []any{deployment("blue", "DEPLOYING", "")}}},
		{status: 200, body: map[string]any{"deployments": []any{deployment("blue", "FAILED", "")}}},
	}}}))
	h := NewModelGatewayConfig(c)
	noGateways := modelGwDoc(map[string]any{"policies": []any{}})
	for i, want := range []apply.Settled{{Done: true}, {}, {Done: true, Failed: true, Detail: "deployment failed on gateway blue"}} {
		if st, err := h.Settle(context.Background(), noGateways); err != nil || st != want {
			t.Fatalf("no gateways, call %d: settled = %+v, err = %v", i, st, err)
		}
	}
	c, _ = newServer(t, noProject(map[string]route{modelGwGet: {status: 500, body: map[string]any{"code": "BOOM", "message": "x"}}}))
	if _, err := NewModelGatewayConfig(c).Settle(context.Background(), modelGwDoc(map[string]any{"gateways": []any{"blue"}})); err == nil {
		t.Fatal("want the 500")
	}
}

func TestModelGatewayConfigSettleFailsAfterDeployWarning(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{
		modelGwGet: {status: 200, body: map[string]any{}},
		modelGwPut: {status: 200, body: map[string]any{"gateways": []any{"blue"}, "warnings": []any{"failed to deploy to gateway blue: down"}}},
	}))
	h := NewModelGatewayConfig(c)
	d := modelGwDoc(map[string]any{"gateways": []any{"blue"}})
	_, res, err := planApply(t, h, d, false)
	if err != nil || !strings.Contains(res.Detail, "failed to deploy") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	st, err := h.Settle(context.Background(), d)
	if err != nil || !st.Done || !st.Failed {
		t.Fatalf("settled = %+v, err = %v", st, err)
	}
}

func TestModelEndpointGatewayConfigPlan(t *testing.T) {
	var put map[string]any
	have := map[string]any{"gateways": []any{"blue"}, "security": map[string]any{"enabled": true},
		"baseUrls":     []any{map[string]any{"gatewayId": blueUID, "url": "https://blue/partners/v1"}},
		"transformers": []any{map[string]any{"template": "anthropic", "type": "openai-to-anthropic", "version": "v0"}}}
	c, _ := newServer(t, noProject(map[string]route{
		epGwGet: {status: 200, body: have},
		epGwPut: {status: 409, body: map[string]any{"code": "MODEL_ENDPOINT_UNSERVABLE", "message": "stops serving chat",
			"additionalData": map[string]any{"models": []any{map[string]any{"model": "chat"}}}}, capture: &put},
	}))
	h := NewModelEndpointGatewayConfig(c)
	if h.Kind() != apply.KindModelEndpointGatewayConfig {
		t.Errorf("kind = %s", h.Kind())
	}
	// Security on is the default and transformers left out are the server's,
	// so only the placement is compared.
	ch, err := h.Plan(context.Background(), endpointGwDoc(map[string]any{"gateways": []any{"blue"}}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	off := map[string]any{"gateways": []any{"blue"}, "security": map[string]any{"enabled": false}, "transformers": []any{}}
	ch, _, err = planApply(t, h, endpointGwDoc(off), false)
	if !reflect.DeepEqual(ch.Fields, []string{"spec.security.enabled", "spec.transformers"}) {
		t.Errorf("fields = %v", ch.Fields)
	}
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != "MODEL_ENDPOINT_UNSERVABLE" || ce.AdditionalData["models"] == nil {
		t.Fatalf("err = %+v", err)
	}
	if _, ok := put["transformers"]; !ok {
		t.Errorf("an empty transformers list must be sent: %v", put)
	}
}

func TestModelEndpointGatewayConfigSecurityOffClearedIsAChange(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{
		epGwGet: {status: 200, body: map[string]any{"gateways": []any{}, "security": map[string]any{"enabled": false}}},
	}))
	ch, err := NewModelEndpointGatewayConfig(c).Plan(context.Background(), endpointGwDoc(map[string]any{"gateways": []any{}}), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.security"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
}

func TestModelEndpointGatewayConfigSettle(t *testing.T) {
	c, _ := newServer(t, noProject(map[string]route{epGwGet: {status: 200, body: map[string]any{
		"deployments": []any{deployment("blue", "DEPLOYED", ""), deployment("green", "FAILED", "")}}}}))
	st, err := NewModelEndpointGatewayConfig(c).Settle(context.Background(), endpointGwDoc(map[string]any{"gateways": []any{"blue", "green"}}))
	if err != nil || !st.Done || !st.Failed || st.Detail != "deployment failed on gateway green" {
		t.Fatalf("settled = %+v, err = %v", st, err)
	}
}
