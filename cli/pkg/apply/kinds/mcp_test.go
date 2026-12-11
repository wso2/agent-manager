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
	mcpSrvGet  = "GET /mcp-servers/github-server"
	mcpSrvPost = "POST /mcp-servers"
	mcpPxGet   = "GET /mcp-proxies/github-mcp"
	mcpPxPost  = "POST /mcp-proxies"
	mcpPxPut   = "PUT /mcp-proxies/github-mcp"
	mcpPxDel   = "DELETE /mcp-proxies/github-mcp"
	scopesList = "GET /mcp-proxies/github-mcp/scopes"
	scopesPost = "POST /mcp-proxies/github-mcp/scopes"
	scopePut   = "PUT /mcp-proxies/github-mcp/scopes/read issues"
)

const mcpAPI = "ai-control-plane.choreolabs.com/v1"

func mcpServerSpec(token string) map[string]any {
	return map[string]any{
		"displayName": "GitHub",
		"upstream": map[string]any{
			"url":  "https://mcp.example.com",
			"auth": map[string]any{"type": "bearer", "header": "Authorization", "value": token},
		},
	}
}

func mcpServerDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindMcpServer, Name: "github-server",
		Body: map[string]any{"apiVersion": mcpAPI, "kind": "McpServer",
			"metadata": map[string]any{"name": "github-server"}, "spec": spec}}
}

func mcpServerBody(spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": mcpAPI, "kind": "McpServer",
		"metadata": map[string]any{"name": "github-server"}, "spec": spec}
}

func mcpProxySpec() map[string]any {
	return map[string]any{
		"displayName": "GitHub MCP",
		"version":     "v1",
		"mcpServer":   "github-server",
		"endpoints":   []any{map[string]any{"id": "main", "gateways": []any{"blue"}}},
	}
}

func mcpProxyDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindMcpProxy, Name: "github-mcp",
		Body: map[string]any{"apiVersion": mcpAPI, "kind": "McpProxy",
			"metadata": map[string]any{"name": "github-mcp"}, "spec": spec}}
}

func mcpProxyBody(spec map[string]any, gateways ...map[string]any) map[string]any {
	b := map[string]any{"apiVersion": mcpAPI, "kind": "McpProxy",
		"metadata": map[string]any{"name": "github-mcp"}, "spec": spec}
	if gateways != nil {
		list := make([]any, len(gateways))
		for i, g := range gateways {
			list[i] = g
		}
		b["status"] = map[string]any{"gateways": list}
	}
	return b
}

func mcpScopeDoc(tools ...any) apply.Doc {
	return apply.Doc{Kind: apply.KindMcpProxyScope, Name: "read issues", Owner: "github-mcp",
		Body: map[string]any{"apiVersion": mcpAPI, "kind": "McpProxyScope",
			"metadata": map[string]any{"name": "read issues"},
			"spec":     map[string]any{"tools": tools}}}
}

func scopeBody(tools ...any) map[string]any {
	return map[string]any{"apiVersion": mcpAPI, "kind": "McpProxyScope",
		"metadata": map[string]any{"name": "read issues"},
		"spec":     map[string]any{"scope": "github-mcp:read issues", "tools": tools}}
}

func TestMcpServerCreateAndRedacted(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, map[string]route{
		mcpSrvGet:  {status: 404, body: nf(), noProject: true},
		mcpSrvPost: {status: 201, body: mcpServerBody(mcpServerSpec("***REDACTED***")), capture: &posted, noProject: true},
	})
	ch, _, err := planApply(t, NewMcpServer(c), mcpServerDoc(mcpServerSpec("tok")), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{mcpSrvPost}) {
		t.Errorf("writes = %v", got)
	}
	if posted["kind"] != "McpServer" || !reflect.DeepEqual(posted["spec"], mcpServerSpec("tok")) {
		t.Errorf("posted = %v", posted)
	}
	if q := s.rawQueries(mcpSrvPost); len(q) != 1 || q[0] != "" {
		t.Errorf("query = %v", q)
	}

	c, s = newServer(t, map[string]route{
		mcpSrvGet: {status: 200, body: mcpServerBody(mcpServerSpec("***REDACTED***")), noProject: true},
	})
	ch, err = NewMcpServer(c).Plan(context.Background(), mcpServerDoc(mcpServerSpec("tok")), false)
	if err != nil || ch.Action != apply.Unchanged || len(s.writes()) != 0 {
		t.Fatalf("change = %+v, err = %v, writes = %v", ch, err, s.writes())
	}
}

func TestMcpServerDeleteAndSettle(t *testing.T) {
	c, _ := newServer(t, map[string]route{"DELETE /mcp-servers/github-server": {status: 409, noProject: true,
		body: map[string]any{"code": "CONFLICT", "message": "fronted by proxy github-mcp"}}})
	_, err := NewMcpServer(c).Delete(context.Background(), mcpServerDoc(nil), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || !strings.Contains(ce.Message, "fronted by proxy") {
		t.Fatalf("err = %v", err)
	}
	st, err := NewMcpServer(c).Settle(context.Background(), mcpServerDoc(nil))
	if err != nil || !st.Done || st.Failed {
		t.Errorf("settle = %+v, err = %v", st, err)
	}
}

func TestMcpProxyCreate(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, map[string]route{
		mcpPxGet:  {status: 404, body: nf(), noProject: true},
		mcpPxPost: {status: 201, body: mcpProxyBody(mcpProxySpec()), capture: &posted, noProject: true},
	})
	ch, _, err := planApply(t, NewMcpProxy(c), mcpProxyDoc(mcpProxySpec()), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{mcpPxPost}) {
		t.Errorf("writes = %v", got)
	}
	if posted["kind"] != "McpProxy" || !reflect.DeepEqual(posted["spec"], mcpProxySpec()) {
		t.Errorf("posted = %v", posted)
	}
	if q := s.rawQueries(mcpPxPost); len(q) != 1 || q[0] != "" {
		t.Errorf("query = %v", q)
	}
}

func TestMcpProxyRequiresServer(t *testing.T) {
	c, s := newServer(t, map[string]route{})
	spec := mcpProxySpec()
	delete(spec, "mcpServer")
	_, err := NewMcpProxy(c).Plan(context.Background(), mcpProxyDoc(spec), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "github-mcp") {
		t.Fatalf("err = %v", err)
	}
	if s.count(mcpPxGet) != 0 {
		t.Errorf("a request was sent")
	}
}

func TestMcpProxyUpdateIgnoresEndpointOrderAndExtras(t *testing.T) {
	have := mcpProxySpec()
	have["endpoints"] = []any{map[string]any{"id": "main", "gateways": []any{"blue"}, "policies": []any{}}}
	c, _ := newServer(t, map[string]route{mcpPxGet: {status: 200, body: mcpProxyBody(have), noProject: true}})
	ch, err := NewMcpProxy(c).Plan(context.Background(), mcpProxyDoc(mcpProxySpec()), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}

	want := mcpProxySpec()
	want["endpoints"] = []any{map[string]any{"id": "main", "gateways": []any{"blue", "green"}}}
	var put map[string]any
	c, s := newServer(t, map[string]route{
		mcpPxGet: {status: 200, body: mcpProxyBody(mcpProxySpec()), noProject: true},
		mcpPxPut: {status: 200, body: mcpProxyBody(want), capture: &put, noProject: true},
	})
	ch, _, err = planApply(t, NewMcpProxy(c), mcpProxyDoc(want), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.endpoints.main.gateways"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{mcpPxPut}) {
		t.Errorf("writes = %v", got)
	}
}

func mkGw(name, status string) map[string]any {
	return map[string]any{"gatewayId": blueUID, "gatewayName": name, "status": status}
}

func TestMcpProxySettle(t *testing.T) {
	spec := mcpProxySpec()
	spec["endpoints"] = []any{
		map[string]any{"id": "main", "gateways": []any{"blue"}},
		map[string]any{"id": "alt", "gateways": []any{"green"}},
	}
	cases := []struct {
		name   string
		gws    []map[string]any
		done   bool
		failed bool
		detail string
	}{
		{"only one of two reported", []map[string]any{mkGw("blue", "DEPLOYED")}, false, false, ""},
		{"none reported", nil, false, false, ""},
		{"both deployed", []map[string]any{mkGw("blue", "DEPLOYED"), mkGw("green", "DEPLOYED")}, true, false, ""},
		{"green failed", []map[string]any{mkGw("blue", "DEPLOYED"), mkGw("green", "FAILED")}, true, true, "green"},
		{"still deploying", []map[string]any{mkGw("blue", "DEPLOYED"), mkGw("green", "DEPLOYING")}, false, false, ""},
		{"unnamed gateway ignored", []map[string]any{mkGw("blue", "DEPLOYED"), mkGw("green", "DEPLOYED"), mkGw("red", "FAILED")}, true, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newServer(t, map[string]route{mcpPxGet: {status: 200, body: mcpProxyBody(spec, tc.gws...), noProject: true}})
			st, err := NewMcpProxy(c).Settle(context.Background(), mcpProxyDoc(spec))
			if err != nil || st.Done != tc.done || st.Failed != tc.failed || !strings.Contains(st.Detail, tc.detail) {
				t.Fatalf("settle = %+v, err = %v", st, err)
			}
			if tc.failed && strings.Contains(st.Detail, "blue") {
				t.Errorf("detail names a healthy gateway: %q", st.Detail)
			}
		})
	}
	// A file naming no gateways has nothing to wait for.
	none := mcpProxySpec()
	none["endpoints"] = []any{map[string]any{"id": "main"}}
	c, _ := newServer(t, map[string]route{mcpPxGet: {status: 200, body: mcpProxyBody(none), noProject: true}})
	st, err := NewMcpProxy(c).Settle(context.Background(), mcpProxyDoc(none))
	if err != nil || !st.Done || st.Failed {
		t.Fatalf("no gateways: settle = %+v, err = %v", st, err)
	}
}

func TestMcpProxyEndpointNeedsID(t *testing.T) {
	c, s := newServer(t, map[string]route{})
	spec := mcpProxySpec()
	spec["endpoints"] = []any{map[string]any{"gateways": []any{"blue"}}}
	_, err := NewMcpProxy(c).Plan(context.Background(), mcpProxyDoc(spec), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "github-mcp") {
		t.Fatalf("err = %v", err)
	}
	if s.count(mcpPxGet) != 0 {
		t.Errorf("a request was sent")
	}
}

func TestMcpProxyDeleteConflict(t *testing.T) {
	c, _ := newServer(t, map[string]route{mcpPxDel: {status: 409, noProject: true,
		body: map[string]any{"code": "CONFLICT", "message": "mapped to 2 agents"}}})
	_, err := NewMcpProxy(c).Delete(context.Background(), mcpProxyDoc(nil), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Status != 409 || !strings.Contains(ce.Message, "mapped to 2 agents") {
		t.Fatalf("err = %v", err)
	}
	c, _ = newServer(t, map[string]route{mcpPxDel: {status: 404, body: nf(), noProject: true}})
	act, err := NewMcpProxy(c).Delete(context.Background(), mcpProxyDoc(nil), false)
	if err != nil || act != apply.Absent {
		t.Fatalf("404: act = %v, err = %v", act, err)
	}
	c, _ = newServer(t, map[string]route{mcpPxGet: {status: 200, body: mcpProxyBody(mcpProxySpec()), noProject: true}})
	act, err = NewMcpProxy(c).Delete(context.Background(), mcpProxyDoc(nil), true)
	if err != nil || act != apply.WouldDelete {
		t.Fatalf("dry run: act = %v, err = %v", act, err)
	}
}

func TestMcpScopeCreateUnderOwner(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, map[string]route{
		scopesList: {status: 200, body: map[string]any{"list": []any{}}, noProject: true},
		scopesPost: {status: 201, body: scopeBody("a"), capture: &posted, noProject: true},
	})
	ch, _, err := planApply(t, NewMcpProxyScope(c), mcpScopeDoc("a"), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{scopesPost}) {
		t.Errorf("writes = %v", got)
	}
	meta, _ := posted["metadata"].(map[string]any)
	if posted["kind"] != "McpProxyScope" || meta["name"] != "read issues" {
		t.Errorf("posted = %v", posted)
	}
	if q := s.rawQueries(scopesPost); len(q) != 1 || q[0] != "" {
		t.Errorf("query = %v", q)
	}
}

func TestMcpScopeProxyMissingIsCreated(t *testing.T) {
	c, _ := newServer(t, map[string]route{scopesList: {status: 404, body: nf(), noProject: true}})
	ch, err := NewMcpProxyScope(c).Plan(context.Background(), mcpScopeDoc("a"), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
}

func TestMcpScopeUpdateByAction(t *testing.T) {
	var put map[string]any
	c, s := newServer(t, map[string]route{
		scopesList: {status: 200, noProject: true, body: map[string]any{"list": []any{
			map[string]any{"apiVersion": mcpAPI, "kind": "McpProxyScope", "metadata": map[string]any{"name": "other"}, "spec": map[string]any{"tools": []any{"z"}}},
			scopeBody("b", "a"),
		}}},
		scopePut: {status: 200, body: scopeBody("a"), capture: &put, noProject: true},
	})
	ch, _, err := planApply(t, NewMcpProxyScope(c), mcpScopeDoc("a"), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.tools"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if got := s.writes(); !reflect.DeepEqual(got, []string{scopePut}) {
		t.Errorf("writes = %v", got)
	}
	if !reflect.DeepEqual(put["spec"], map[string]any{"tools": []any{"a"}}) {
		t.Errorf("put = %v", put)
	}

	// Same tools in another order is unchanged.
	c, _ = newServer(t, map[string]route{scopesList: {status: 200, noProject: true,
		body: map[string]any{"list": []any{scopeBody("b", "a")}}}})
	ch, err = NewMcpProxyScope(c).Plan(context.Background(), mcpScopeDoc("a", "b"), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
}

func TestMcpScopeDelete(t *testing.T) {
	del := "DELETE /mcp-proxies/github-mcp/scopes/read issues"
	c, s := newServer(t, map[string]route{del: {status: 204, noProject: true}})
	act, err := NewMcpProxyScope(c).Delete(context.Background(), mcpScopeDoc(), false)
	if err != nil || act != apply.Deleted || !reflect.DeepEqual(s.writes(), []string{del}) {
		t.Fatalf("act = %v, err = %v, writes = %v", act, err, s.writes())
	}
	c, _ = newServer(t, map[string]route{del: {status: 404, body: nf(), noProject: true}})
	act, err = NewMcpProxyScope(c).Delete(context.Background(), mcpScopeDoc(), false)
	if err != nil || act != apply.Absent {
		t.Fatalf("404: act = %v, err = %v", act, err)
	}
	c, _ = newServer(t, map[string]route{scopesList: {status: 404, body: nf(), noProject: true}})
	act, err = NewMcpProxyScope(c).Delete(context.Background(), mcpScopeDoc(), true)
	if err != nil || act != apply.Absent {
		t.Fatalf("dry run, no proxy: act = %v, err = %v", act, err)
	}
	st, err := NewMcpProxyScope(c).Settle(context.Background(), mcpScopeDoc())
	if err != nil || !st.Done {
		t.Errorf("settle = %+v, err = %v", st, err)
	}
}

func TestMcpProxyEmptyEndpointsRemovesThem(t *testing.T) {
	have := mcpProxySpec()
	have["endpoints"] = []any{map[string]any{"id": "main", "gateways": []any{"blue"}}}
	c, _ := newServer(t, map[string]route{mcpPxGet: {status: 200, body: mcpProxyBody(have), noProject: true}})
	want := mcpProxySpec()
	want["endpoints"] = []any{}
	ch, err := NewMcpProxy(c).Plan(context.Background(), mcpProxyDoc(want), false)
	if err != nil || ch.Action != apply.Updated || !contains(ch.Fields, "spec.endpoints") {
		t.Fatalf("explicit empty endpoints must remove the server's: %+v, %v", ch, err)
	}

	// Already empty (stored as empty or not at all) is unchanged.
	for name, stored := range map[string]any{"empty list": []any{}, "absent": nil} {
		haveEmpty := mcpProxySpec()
		if stored != nil {
			haveEmpty["endpoints"] = stored
		} else {
			delete(haveEmpty, "endpoints")
		}
		c, _ := newServer(t, map[string]route{mcpPxGet: {status: 200, body: mcpProxyBody(haveEmpty), noProject: true}})
		ch, err = NewMcpProxy(c).Plan(context.Background(), mcpProxyDoc(want), false)
		if err != nil || ch.Action != apply.Unchanged {
			t.Fatalf("%s: %+v, %v", name, ch, err)
		}
	}
}

func TestMcpProxyServerEndpointWithoutIDFallsBackToWholeCompare(t *testing.T) {
	have := mcpProxySpec()
	have["endpoints"] = []any{map[string]any{"gateways": []any{"blue"}}}
	c, _ := newServer(t, map[string]route{mcpPxGet: {status: 200, body: mcpProxyBody(have), noProject: true}})
	want := mcpProxySpec()
	want["endpoints"] = []any{map[string]any{"id": "main", "gateways": []any{"blue"}}}
	ch, err := NewMcpProxy(c).Plan(context.Background(), mcpProxyDoc(want), false)
	if err != nil || ch.Action != apply.Updated || !contains(ch.Fields, "spec.endpoints") {
		t.Fatalf("a keyless server endpoint must show as a change: %+v, %v", ch, err)
	}
}
