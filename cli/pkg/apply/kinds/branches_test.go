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
	"errors"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
)

func mcpCfgDoc(spec map[string]any) apply.Doc {
	d := modelDoc(spec)
	d.Kind = apply.KindAgentMcpConfig
	d.Body["kind"] = apply.KindAgentMcpConfig // as Expand sets both
	return d
}

const (
	mcpCfgList = "GET /agents/triage-bot/mcp-configs"
	mcpCfgItem = "/agents/triage-bot/mcp-configs/" + cfgUID
)

func TestMcpConfigUpdateDeleteAndSettleWithGateways(t *testing.T) {
	var put map[string]any
	have := cfgItem("primary-llm", cfgUID, map[string]any{"proxyName": "docs-mcp", "description": "old"}, nil)
	// A real MCP config status names its proxy by uuid only; spec.proxyName is the handle.
	withProxy := cfgItem("primary-llm", cfgUID, map[string]any{"proxyName": "docs-mcp"}, map[string]any{"proxyUuid": "40864fad-0000-0000-0000-000000000000"})
	c, s := newServer(t, map[string]route{
		mcpCfgList:             {status: 200, body: cfgList(have)},
		"PUT " + mcpCfgItem:    {status: 200, capture: &put, body: have},
		"DELETE " + mcpCfgItem: {status: 204},
		"GET " + mcpCfgItem:    {status: 200, body: withProxy},
		"GET /mcp-proxies/docs-mcp": {noProject: true, seq: []route{
			{status: 404, body: nf()},
			{status: 200, body: proxyDoc(gw("a", "DEPLOYED"), gw("b", "DEPLOYING"))},
			{status: 200, body: proxyDoc(gw("a", "DEPLOYED"), gw("b", "FAILED"))},
			{status: 200, body: proxyDoc(gw("a", "DEPLOYED"))},
		}},
	})
	h := NewMcpConfig(c)
	d := mcpCfgDoc(map[string]any{"proxyName": "docs-mcp"})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	if put["kind"] != apply.KindAgentMcpConfig {
		t.Fatalf("put kind = %v", put["kind"])
	}
	if spec, _ := put["spec"].(map[string]any); spec["description"] != "" {
		t.Fatalf("put spec = %v", put["spec"])
	}
	for i, want := range []struct{ done, failed bool }{{false, false}, {false, false}, {true, true}, {true, false}} {
		st, err := h.Settle(context.Background(), d)
		if err != nil || st.Done != want.done || st.Failed != want.failed {
			t.Fatalf("settle %d = %+v, %v", i, st, err)
		}
	}
	act, err := h.Delete(context.Background(), d, false)
	if err != nil || act != apply.Deleted || s.count("DELETE "+mcpCfgItem) != 1 {
		t.Fatalf("delete = %v, %v", act, err)
	}
}

func TestConfigDeleteGoneBetweenListAndDelete(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		mcpCfgList:             {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{}, nil))},
		"DELETE " + mcpCfgItem: {status: 404, body: nf()},
	})
	act, err := NewMcpConfig(c).Delete(context.Background(), mcpCfgDoc(nil), false)
	if err != nil || act != apply.Absent {
		t.Fatalf("delete = %v, %v", act, err)
	}
}

func TestConfigApplyUpdateErrors(t *testing.T) {
	c, _ := newServer(t, map[string]route{mcpCfgList: {status: 200, body: cfgList()}})
	h := NewMcpConfig(c)
	_, err := h.Apply(context.Background(), mcpCfgDoc(nil), apply.Change{Action: apply.Updated})
	if err == nil || !strings.Contains(err.Error(), "disappeared") {
		t.Fatalf("err = %v", err)
	}
	_, err = h.Apply(context.Background(), mcpCfgDoc(nil), apply.Change{Action: apply.Updated, State: "not-a-uuid"})
	if err == nil || !strings.Contains(err.Error(), "not-a-uuid") {
		t.Fatalf("err = %v", err)
	}
	// A plan state of the wrong type falls back to finding the config.
	_, err = h.Apply(context.Background(), mcpCfgDoc(nil), apply.Change{Action: apply.Updated, State: 42})
	if err == nil || !strings.Contains(err.Error(), "disappeared") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigSettleWithoutConfigIsNotDone(t *testing.T) {
	c, _ := newServer(t, map[string]route{mcpCfgList: {status: 200, body: cfgList()}})
	st, err := NewMcpConfig(c).Settle(context.Background(), mcpCfgDoc(nil))
	if err != nil || st.Done {
		t.Fatalf("settle = %+v, %v", st, err)
	}
	c, _ = newServer(t, map[string]route{
		mcpCfgList:          {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{}, nil))},
		"GET " + mcpCfgItem: {status: 404, body: nf()},
	})
	st, err = NewMcpConfig(c).Settle(context.Background(), mcpCfgDoc(nil))
	if err != nil || st.Done {
		t.Fatalf("config vanished: settle = %+v, %v", st, err)
	}
}

func TestConfigSetListedAndMissingAgent(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 404, body: nf()},
	})
	h := NewModelConfigSet(c)
	for name, names := range map[string]any{
		"strings": []string{"a"},
		"any":     []any{"a"},
	} {
		ch, err := h.Plan(context.Background(), setDoc(apply.KindAgentModelConfigSet, names), false)
		if err != nil || ch.Action != apply.Unchanged {
			t.Fatalf("%s: a missing agent has nothing to delete: %+v, %v", name, ch, err)
		}
	}
	if _, err := h.Apply(context.Background(), setDoc(apply.KindAgentModelConfigSet, []any{"a"}), apply.Change{}); err != nil {
		t.Fatalf("apply on a missing agent: %v", err)
	}
	for name, names := range map[string]any{
		"null":         nil,
		"typed null":   []string(nil),
		"any null":     []any(nil),
		"not a list":   "a",
		"non-string":   []any{1},
		"wrong string": map[string]any{},
	} {
		if _, err := h.Plan(context.Background(), setDoc(apply.KindAgentModelConfigSet, names), false); err == nil || !strings.Contains(err.Error(), "spec.names") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	act, err := h.Delete(context.Background(), setDoc(apply.KindAgentModelConfigSet, []any{}), false)
	if err != nil || act != apply.Kept {
		t.Fatalf("delete = %v, %v", act, err)
	}
	st, err := h.Settle(context.Background(), setDoc(apply.KindAgentModelConfigSet, []any{}))
	if err != nil || !st.Done {
		t.Fatalf("settle = %+v, %v", st, err)
	}
}

func TestListNotFoundKeepsServerError(t *testing.T) {
	inner := errors.New("agent gone")
	var err error = listNotFound{inner}
	if err.Error() != "agent gone" || !errors.Is(err, inner) {
		t.Fatalf("Error = %q, Is = %v", err.Error(), errors.Is(err, inner))
	}
}

func TestConfigSetPropagatesListFailure(t *testing.T) {
	c := newFailingClient(t, 500)
	if _, err := NewMcpConfigSet(c).Plan(context.Background(), setDoc(apply.KindAgentMcpConfigSet, []any{}), false); err == nil {
		t.Fatal("want the list failure")
	}
	if _, err := NewMcpConfigSet(c).Apply(context.Background(), setDoc(apply.KindAgentMcpConfigSet, []any{}), apply.Change{}); err == nil {
		t.Fatal("want the list failure")
	}
}

func TestConfigSetApplyDeleteFailure(t *testing.T) {
	other := "22222222-2222-2222-2222-222222222222"
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs":             {status: 200, body: cfgList(cfgItem("old", other, map[string]any{}, nil))},
		"DELETE /agents/triage-bot/model-configs/" + other: {status: 500, body: map[string]any{"code": "BOOM", "message": "no"}},
	})
	if _, err := NewModelConfigSet(c).Apply(context.Background(), setDoc(apply.KindAgentModelConfigSet, []any{}), apply.Change{}); err == nil {
		t.Fatal("want the delete failure")
	}
}

func TestMcpServerUpdateAndDelete(t *testing.T) {
	var put map[string]any
	c, s := newServer(t, map[string]route{
		mcpSrvGet:                           {status: 200, noProject: true, body: mcpServerBody(mcpServerSpec("***REDACTED***"))},
		"PUT /mcp-servers/github-server":    {status: 200, noProject: true, capture: &put, body: mcpServerBody(mcpServerSpec("***REDACTED***"))},
		"DELETE /mcp-servers/github-server": {status: 204, noProject: true},
	})
	h := NewMcpServer(c)
	spec := mcpServerSpec("tok")
	spec["displayName"] = "Renamed"
	d := mcpServerDoc(spec)
	ch, res, err := planApply(t, h, d, false)
	if err != nil || ch.Action != apply.Updated || res.Detail != "" {
		t.Fatalf("plan = %+v, %v, %v", ch, res, err)
	}
	if got := s.writes(); len(got) != 1 || got[0] != "PUT /mcp-servers/github-server" {
		t.Fatalf("writes = %v", got)
	}
	act, err := h.Delete(context.Background(), d, true)
	if err != nil || act != apply.WouldDelete || s.count("DELETE /mcp-servers/github-server") != 0 {
		t.Fatalf("dry = %v, %v", act, err)
	}
	act, err = h.Delete(context.Background(), d, false)
	if err != nil || act != apply.Deleted {
		t.Fatalf("delete = %v, %v", act, err)
	}
	st, err := h.Settle(context.Background(), d)
	if err != nil || !st.Done {
		t.Fatalf("settle = %+v, %v", st, err)
	}
	gone, _ := newServer(t, map[string]route{
		mcpSrvGet:                           {status: 404, noProject: true, body: nf()},
		"DELETE /mcp-servers/github-server": {status: 404, noProject: true, body: nf()},
	})
	for _, dry := range []bool{true, false} {
		act, err = NewMcpServer(gone).Delete(context.Background(), d, dry)
		if err != nil || act != apply.Absent {
			t.Fatalf("absent dry=%v: %v, %v", dry, act, err)
		}
	}
}

func TestMcpProxyDeleteDryRunAndAbsent(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		mcpPxGet: {status: 200, noProject: true, body: mcpProxyBody(mcpProxySpec())},
		mcpPxDel: {status: 404, noProject: true, body: nf()},
	})
	h := NewMcpProxy(c)
	d := mcpProxyDoc(mcpProxySpec())
	if act, err := h.Delete(context.Background(), d, true); err != nil || act != apply.WouldDelete {
		t.Fatalf("dry = %v, %v", act, err)
	}
	if act, err := h.Delete(context.Background(), d, false); err != nil || act != apply.Absent {
		t.Fatalf("absent = %v, %v", act, err)
	}
	noProxy, _ := newServer(t, map[string]route{mcpPxGet: {status: 404, noProject: true, body: nf()}})
	if act, err := NewMcpProxy(noProxy).Delete(context.Background(), d, true); err != nil || act != apply.Absent {
		t.Fatalf("absent dry = %v, %v", act, err)
	}
}

func TestSettledImmediatelyHandlers(t *testing.T) {
	c, s := newServer(t, nil)
	for name, h := range map[string]struct {
		h apply.Handler
		d apply.Doc
	}{
		"Agent":                {NewAgent(c), agentDocFor(agentSpec(nil))},
		"AgentGatewaySettings": {NewGatewaySettings(c), settingsDoc(nil)},
		"LlmProvider":          {NewLlmProvider(c), providerDoc(providerSpec("k"))},
	} {
		st, err := h.h.Settle(context.Background(), h.d)
		if err != nil || !st.Done || st.Failed {
			t.Errorf("%s: settle = %+v, %v", name, st, err)
		}
	}
	if len(s.order) != 0 {
		t.Fatalf("settle made requests: %v", s.order)
	}
	// Kept kinds never touch the server on delete.
	for _, h := range []apply.Handler{NewGatewaySettings(c), NewLlmProviderGatewayConfig(c)} {
		act, err := h.Delete(context.Background(), settingsDoc(nil), false)
		if err != nil || act != apply.Kept {
			t.Errorf("%s: delete = %v, %v", h.Kind(), act, err)
		}
	}
}

func TestSettingsPlanBranches(t *testing.T) {
	missing, _ := newServer(t, map[string]route{"GET /agents/triage-bot/configurations": {status: 404, body: nf()}})
	ch, err := NewGatewaySettings(missing).Plan(context.Background(), settingsDoc(map[string]any{"enableApiKeySecurity": true}), false)
	if err != nil || ch.Action != apply.Updated || len(ch.Fields) != 1 || ch.Fields[0] != "spec.enableApiKeySecurity" {
		t.Fatalf("missing agent plans every field: %+v, %v", ch, err)
	}
	same, _ := newServer(t, map[string]route{"GET /agents/triage-bot/configurations": {status: 200, body: map[string]any{
		"agentName": "triage-bot", "projectName": "triage", "environment": "dev", "enableApiKeySecurity": true}}})
	h := NewGatewaySettings(same)
	d := settingsDoc(map[string]any{"enableApiKeySecurity": true})
	if ch, err := h.Plan(context.Background(), d, false); err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if ch, err := h.Plan(context.Background(), d, true); err != nil || ch.Action != apply.Updated {
		t.Fatalf("resend plan = %+v, %v", ch, err)
	}
}

func TestAgentPlanResendAndBadBody(t *testing.T) {
	c, _ := newServer(t, map[string]route{"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(map[string]any{"team": "a"}))}})
	ch, err := NewAgent(c).Plan(context.Background(), agentDocFor(agentSpec(map[string]any{"team": "a"})), true)
	if err != nil || ch.Action != apply.Updated || len(ch.Fields) != 0 {
		t.Fatalf("resend = %+v, %v", ch, err)
	}
	d := agentDocFor(map[string]any{"displayName": 5})
	if _, err := NewAgent(c).Apply(context.Background(), d, apply.Change{Action: apply.Created}); err == nil || !strings.Contains(err.Error(), "API schema") {
		t.Fatalf("err = %v", err)
	}
}
