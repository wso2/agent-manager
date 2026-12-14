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
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
)

const cfgUID = "11111111-1111-1111-1111-111111111111"

func modelDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindAgentModelConfig, Name: "primary-llm", Owner: "triage-bot", Project: "triage",
		Body: map[string]any{
			"apiVersion": apply.APIVersion, "kind": "AgentModelConfig",
			"metadata": map[string]any{"name": "primary-llm"},
			"spec":     spec,
		}}
}

func cfgItem(name, uid string, spec, status map[string]any) map[string]any {
	m := map[string]any{
		"apiVersion": apply.APIVersion, "kind": "AgentModelConfig",
		"metadata": map[string]any{"name": name, "uid": uid},
		"spec":     spec,
	}
	if status != nil {
		m["status"] = status
	}
	return m
}

func cfgList(items ...map[string]any) map[string]any {
	l := make([]any, 0, len(items))
	for _, i := range items {
		l = append(l, i)
	}
	return map[string]any{"count": len(items), "list": l, "pagination": map[string]any{"count": len(items), "limit": 100, "offset": 0, "total": len(items)}}
}

func TestModelConfigCreate(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList()},
		"POST /agents/triage-bot/model-configs": {status: 201, capture: &posted, body: cfgItem("primary-llm", cfgUID,
			map[string]any{"providerName": "openai"},
			map[string]any{"authInfo": map[string]any{"type": "api-key", "in": "header", "name": "X-Key", "value": "s3cret-key"}})},
	})
	h := NewModelConfig(c)
	d := modelDoc(map[string]any{"providerName": "openai"})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	res, err := h.Apply(context.Background(), d, ch)
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := posted["metadata"].(map[string]any)
	ann, _ := meta["annotations"].(map[string]any)
	if meta["name"] != "primary-llm" || ann[apply.AnnotationProject] != "triage" || ann[apply.AnnotationAgent] != "triage-bot" {
		t.Fatalf("posted metadata = %v", meta)
	}
	if s.count("POST /agents/triage-bot/model-configs") != 1 {
		t.Fatal("expected one POST")
	}
	if res.Key == nil || res.Key.Value != "s3cret-key" || res.Key.Owner != "triage-bot" || res.Key.Name != "primary-llm" || res.Key.Kind != apply.KindAgentModelConfig {
		t.Fatalf("key = %+v", res.Key)
	}
	if strings.Contains(res.Detail, "s3cret-key") {
		t.Fatalf("detail leaks the key: %q", res.Detail)
	}
}

func TestModelConfigNoKeyWhenAbsent(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"POST /agents/triage-bot/model-configs": {status: 201, body: cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil)},
	})
	res, err := NewModelConfig(c).Apply(context.Background(), modelDoc(map[string]any{"providerName": "openai"}), apply.Change{Action: apply.Created})
	if err != nil || res.Key != nil {
		t.Fatalf("res = %+v, %v", res, err)
	}
}

func TestModelConfigFoundOnSecondPage(t *testing.T) {
	var others []map[string]any
	for i := 0; i < 100; i++ {
		others = append(others, cfgItem(fmt.Sprintf("other-%d", i), fmt.Sprintf("00000000-0000-0000-0000-%012d", i), map[string]any{"providerName": "x"}, nil))
	}
	var put map[string]any
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {seq: []route{
			{status: 200, body: cfgList(others...)},
			{status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "old"}, nil))},
		}},
		"PUT /agents/triage-bot/model-configs/" + cfgUID: {status: 200, capture: &put, body: cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil)},
	})
	h := NewModelConfig(c)
	d := modelDoc(map[string]any{"providerName": "openai"})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	if s.count("POST /agents/triage-bot/model-configs") != 0 || s.count("PUT /agents/triage-bot/model-configs/"+cfgUID) != 1 {
		t.Fatal("expected PUT and no POST")
	}
	q := s.rawQueries("GET /agents/triage-bot/model-configs")
	if len(q) != 2 || !strings.Contains(q[0], "limit=100") || !strings.Contains(q[1], "offset=100") {
		t.Fatalf("queries = %v", q)
	}
}

func TestModelConfigUpdateSendsEveryField(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs":           {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "old", "description": "stale"}, nil))},
		"PUT /agents/triage-bot/model-configs/" + cfgUID: {status: 200, capture: &put, body: cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil)},
	})
	h := NewModelConfig(c)
	d := modelDoc(map[string]any{"providerName": "openai"})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	spec, _ := put["spec"].(map[string]any)
	if spec["providerName"] != "openai" || spec["description"] != "" {
		t.Fatalf("spec = %v", spec)
	}
	// An omitted configuration is left alone: the server keeps the stored one.
	if _, ok := spec["configuration"]; ok {
		t.Fatalf("configuration = %#v", spec["configuration"])
	}
	if _, ok := spec["environmentVariables"]; ok {
		t.Fatalf("environmentVariables must be omitted when the file omits it: %#v", spec["environmentVariables"])
	}
}

func TestModelConfigUnchanged(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai", "description": "d"}, nil))},
	})
	ch, err := NewModelConfig(c).Plan(context.Background(), modelDoc(map[string]any{"providerName": "openai", "description": "d"}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if s.count("PUT /agents/triage-bot/model-configs/"+cfgUID) != 0 {
		t.Fatal("unexpected PUT")
	}
	ch, err = NewModelConfig(c).Plan(context.Background(), modelDoc(map[string]any{"providerName": "openai", "description": "d"}), true)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("resend plan = %+v, %v", ch, err)
	}
}

func TestModelConfigChangedFields(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil))},
	})
	ch, err := NewModelConfig(c).Plan(context.Background(), modelDoc(map[string]any{"providerName": "anthropic"}), false)
	if err != nil || !reflect.DeepEqual(ch.Fields, []string{"spec.providerName"}) {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

func TestModelConfigDeleteByName(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs":              {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil))},
		"DELETE /agents/triage-bot/model-configs/" + cfgUID: {status: 204},
	})
	h := NewModelConfig(c)
	d := modelDoc(nil)
	act, err := h.Delete(context.Background(), d, true)
	if err != nil || act != apply.Deleted || s.count("DELETE /agents/triage-bot/model-configs/"+cfgUID) != 0 {
		t.Fatalf("dry = %v, %v", act, err)
	}
	act, err = h.Delete(context.Background(), d, false)
	if err != nil || act != apply.Deleted || s.count("DELETE /agents/triage-bot/model-configs/"+cfgUID) != 1 {
		t.Fatalf("delete = %v, %v", act, err)
	}
	other := modelDoc(nil)
	other.Name = "nope"
	act, err = h.Delete(context.Background(), other, false)
	if err != nil || act != apply.Absent {
		t.Fatalf("absent = %v, %v", act, err)
	}
}

func gw(name, status string) map[string]any {
	return map[string]any{"gatewayId": cfgUID, "gatewayName": name, "status": status}
}

func proxyDoc(gws ...map[string]any) map[string]any {
	l := make([]any, 0, len(gws))
	for _, g := range gws {
		l = append(l, g)
	}
	return map[string]any{"metadata": map[string]any{"name": "p"}, "status": map[string]any{"gateways": l}}
}

func TestModelConfigSettle(t *testing.T) {
	const proxy = "22222222-2222-2222-2222-222222222222"
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil))},
		"GET /agents/triage-bot/model-configs/" + cfgUID: {status: 200, body: cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"},
			map[string]any{"proxyUuid": proxy, "proxyName": "openai-main-proxy", "providerPolicies": []any{}})},
		"GET /llm-proxies/openai-main-proxy": {seq: []route{
			{status: 404, body: map[string]any{"code": "NOT_FOUND", "message": "no"}},
			{status: 200, body: proxyDoc(gw("gw-a", "DEPLOYED"), gw("gw-b", "DEPLOYING"))},
			{status: 200, body: proxyDoc(gw("gw-a", "DEPLOYED"), gw("gw-b", "FAILED"))},
		}},
	})
	h := NewModelConfig(c)
	d := modelDoc(map[string]any{"providerName": "openai"})
	st, err := h.Settle(context.Background(), d)
	if err != nil || st.Done || !strings.Contains(st.Detail, "openai-main-proxy") {
		t.Fatalf("proxy missing: %+v, %v", st, err)
	}
	st, err = h.Settle(context.Background(), d)
	if err != nil || st.Done || st.Failed {
		t.Fatalf("deploying: %+v, %v", st, err)
	}
	st, err = h.Settle(context.Background(), d)
	if err != nil || !st.Done || !st.Failed || !strings.Contains(st.Detail, "gw-b") || strings.Contains(st.Detail, "gw-a") {
		t.Fatalf("failed: %+v, %v", st, err)
	}
}

func TestModelConfigSettleNoProxy(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs":           {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil))},
		"GET /agents/triage-bot/model-configs/" + cfgUID: {status: 200, body: cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, map[string]any{})},
	})
	st, err := NewModelConfig(c).Settle(context.Background(), modelDoc(nil))
	if err != nil || !st.Done || st.Failed {
		t.Fatalf("settle = %+v, %v", st, err)
	}
}

func TestMcpConfigUsesMcpRoutes(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/mcp-configs":  {status: 200, body: cfgList()},
		"POST /agents/triage-bot/mcp-configs": {status: 201, capture: &posted, body: cfgItem("tools", cfgUID, map[string]any{"proxyName": "docs-mcp"}, nil)},
		"GET /agents/triage-bot/mcp-configs/" + cfgUID: {status: 200, body: cfgItem("tools", cfgUID, map[string]any{"proxyName": "docs-mcp"},
			map[string]any{"proxyUuid": "40864fad-0000-0000-0000-000000000000", "providerPolicies": []any{}})},
		"GET /mcp-proxies/docs-mcp": {noProject: true, status: 200, body: proxyDoc(gw("gw-a", "DEPLOYED"))},
	})
	h := NewMcpConfig(c)
	d := apply.Doc{Kind: apply.KindAgentMcpConfig, Name: "tools", Owner: "triage-bot", Project: "triage",
		Body: map[string]any{"apiVersion": apply.APIVersion, "kind": "AgentMcpConfig", "metadata": map[string]any{"name": "tools"}, "spec": map[string]any{"proxyName": "docs-mcp"}}}
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	if posted["kind"] != "AgentMcpConfig" || s.count("POST /agents/triage-bot/mcp-configs") != 1 {
		t.Fatalf("posted = %v", posted)
	}
}

func TestMcpConfigSettleReadsProxyByName(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/mcp-configs": {status: 200, body: cfgList(cfgItem("tools", cfgUID, map[string]any{"proxyName": "docs-mcp"}, nil))},
		"GET /agents/triage-bot/mcp-configs/" + cfgUID: {status: 200, body: cfgItem("tools", cfgUID, map[string]any{"proxyName": "docs-mcp"},
			map[string]any{"proxyUuid": "40864fad-0000-0000-0000-000000000000", "providerPolicies": []any{}})},
		"GET /mcp-proxies/docs-mcp": {noProject: true, status: 200, body: proxyDoc(gw("gw-a", "DEPLOYED"))},
	})
	d := apply.Doc{Kind: apply.KindAgentMcpConfig, Name: "tools", Owner: "triage-bot", Project: "triage", Body: map[string]any{}}
	st, err := NewMcpConfig(c).Settle(context.Background(), d)
	if err != nil || !st.Done || st.Failed || s.count("GET /mcp-proxies/docs-mcp") != 1 {
		t.Fatalf("settle = %+v, %v", st, err)
	}
}

func TestModelConfigRemovedDescriptionIsCleared(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID,
			map[string]any{"providerName": "openai", "description": "old", "configuration": map[string]any{}}, nil))},
		"PUT /agents/triage-bot/model-configs/" + cfgUID: {status: 200, capture: &put, body: cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil)},
	})
	h := NewModelConfig(c)
	d := modelDoc(map[string]any{"providerName": "openai"})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.description"}) {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	spec, _ := put["spec"].(map[string]any)
	if spec["description"] != "" {
		t.Fatalf("spec = %v", spec)
	}
}

func setDoc(kind string, names any) apply.Doc {
	return apply.Doc{Kind: kind, Name: "triage-bot", Owner: "triage-bot", Project: "triage",
		Body: map[string]any{"spec": map[string]any{"names": names}}}
}

func TestModelConfigSetDeletesUnlisted(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(
			cfgItem("keep", cfgUID, map[string]any{}, nil),
			cfgItem("old-llm", "22222222-2222-2222-2222-222222222222", map[string]any{}, nil))},
		"DELETE /agents/triage-bot/model-configs/22222222-2222-2222-2222-222222222222": {status: 204},
	})
	h := NewModelConfigSet(c)
	d := setDoc(apply.KindAgentModelConfigSet, []string{"keep"})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"old-llm"}) {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if s.count("DELETE /agents/triage-bot/model-configs/22222222-2222-2222-2222-222222222222") != 0 {
		t.Fatal("plan deleted")
	}
	res, err := h.Apply(context.Background(), d, ch)
	if err != nil || !reflect.DeepEqual(res.Removed, []string{"old-llm"}) {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	if s.count("DELETE /agents/triage-bot/model-configs/22222222-2222-2222-2222-222222222222") != 1 ||
		s.count("DELETE /agents/triage-bot/model-configs/"+cfgUID) != 0 {
		t.Fatal("wrong deletes")
	}
	// []any names are accepted too.
	ch, err = h.Plan(context.Background(), setDoc(apply.KindAgentModelConfigSet, []any{"keep", "old-llm"}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	act, err := h.Delete(context.Background(), d, false)
	if err != nil || act != apply.Kept {
		t.Fatalf("delete = %v, %v", act, err)
	}
	st, err := h.Settle(context.Background(), d)
	if err != nil || !st.Done {
		t.Fatalf("settle = %+v, %v", st, err)
	}
}

func TestModelConfigSetUnchanged(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("a", cfgUID, map[string]any{}, nil))},
	})
	ch, err := NewModelConfigSet(c).Plan(context.Background(), setDoc(apply.KindAgentModelConfigSet, []string{"a", "b"}), true)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

func TestModelConfigSetAgentMissing(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 404, body: map[string]any{"message": "agent not found"}},
	})
	ch, err := NewModelConfigSet(c).Plan(context.Background(), setDoc(apply.KindAgentModelConfigSet, []string{}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

func TestMcpConfigSetUsesMcpRoutes(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/mcp-configs":              {status: 200, body: cfgList(cfgItem("gone", cfgUID, map[string]any{}, nil))},
		"DELETE /agents/triage-bot/mcp-configs/" + cfgUID: {status: 204},
	})
	h := NewMcpConfigSet(c)
	if h.Kind() != apply.KindAgentMcpConfigSet {
		t.Fatalf("kind = %s", h.Kind())
	}
	d := setDoc(apply.KindAgentMcpConfigSet, []string{})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	if s.count("DELETE /agents/triage-bot/mcp-configs/"+cfgUID) != 1 {
		t.Fatal("not deleted")
	}
}

func TestConfigSetWithoutNamesFailsClosed(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs":              {status: 200, body: cfgList(cfgItem("a", cfgUID, map[string]any{}, nil))},
		"DELETE /agents/triage-bot/model-configs/" + cfgUID: {status: 204},
	})
	h := NewModelConfigSet(c)
	for _, d := range []apply.Doc{
		{Kind: apply.KindAgentModelConfigSet, Name: "triage-bot", Owner: "triage-bot", Project: "triage", Body: map[string]any{"spec": map[string]any{}}},
		setDoc(apply.KindAgentModelConfigSet, nil),
		setDoc(apply.KindAgentModelConfigSet, []string(nil)),
		setDoc(apply.KindAgentModelConfigSet, []any(nil)),
	} {
		if _, err := h.Plan(context.Background(), d, false); err == nil {
			t.Fatal("plan: want error")
		}
		if _, err := h.Apply(context.Background(), d, apply.Change{}); err == nil {
			t.Fatal("apply: want error")
		}
	}
	if s.count("DELETE /agents/triage-bot/model-configs/"+cfgUID) != 0 {
		t.Fatal("deleted")
	}
}

func envVars(entries ...map[string]any) []any {
	out := make([]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, e)
	}
	return out
}

func TestModelConfigEnvironmentVariablesComparedByKey(t *testing.T) {
	server := envVars(
		map[string]any{"key": "url", "name": "OPENAI_URL"},
		map[string]any{"key": "apikey", "name": "OPENAI_KEY"},
		map[string]any{"key": "extra", "name": "SERVER_ONLY"},
	)
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID,
			map[string]any{"providerName": "openai", "environmentVariables": server}, nil))},
	})
	h := NewModelConfig(c)
	same := modelDoc(map[string]any{"providerName": "openai", "environmentVariables": envVars(
		map[string]any{"key": "apikey", "name": "OPENAI_KEY"},
		map[string]any{"key": "url", "name": "OPENAI_URL"},
	)})
	ch, err := h.Plan(context.Background(), same, false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("reordered list with an extra server key must be unchanged: %+v, %v", ch, err)
	}
	renamed := modelDoc(map[string]any{"providerName": "openai", "environmentVariables": envVars(
		map[string]any{"key": "apikey", "name": "RENAMED"},
	)})
	ch, err = h.Plan(context.Background(), renamed, false)
	if err != nil || ch.Action != apply.Updated || len(ch.Fields) != 1 || !strings.HasPrefix(ch.Fields[0], "spec.environmentVariables") {
		t.Fatalf("renamed name must update: %+v, %v", ch, err)
	}
	missing := modelDoc(map[string]any{"providerName": "openai", "environmentVariables": envVars(
		map[string]any{"key": "newkey", "name": "NEW"},
	)})
	ch, err = h.Plan(context.Background(), missing, false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("a key the server lacks must update: %+v, %v", ch, err)
	}
}

// cfgPage is cfgList with the server's pagination.count, the total number of
// configs, rather than this page's.
func cfgPage(total int, items ...map[string]any) map[string]any {
	m := cfgList(items...)
	m["pagination"] = map[string]any{"count": total, "limit": 100, "offset": 0}
	return m
}

// A page the server shortened (a config vanished while it hydrated the page)
// is not the end of the list while the total says there is more.
func TestModelConfigShortPageIsNotTheEnd(t *testing.T) {
	var others []map[string]any
	for i := 0; i < 99; i++ {
		others = append(others, cfgItem(fmt.Sprintf("other-%d", i), fmt.Sprintf("00000000-0000-0000-0000-%012d", i), map[string]any{"providerName": "x"}, nil))
	}
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {seq: []route{
			{status: 200, body: cfgPage(101, others...)},
			{status: 200, body: cfgPage(101, cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil))},
		}},
	})
	ch, err := NewModelConfig(c).Plan(context.Background(), modelDoc(map[string]any{"providerName": "openai"}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	q := s.rawQueries("GET /agents/triage-bot/model-configs")
	if len(q) != 2 || !strings.Contains(q[1], "offset=99") {
		t.Fatalf("queries = %v", q)
	}
}

func TestModelConfigSetShortPageIsNotTheEnd(t *testing.T) {
	old := "22222222-2222-2222-2222-222222222222"
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {seq: []route{
			{status: 200, body: cfgPage(3, cfgItem("keep", cfgUID, map[string]any{}, nil))},
			{status: 200, body: cfgPage(3, cfgItem("keep", cfgUID, map[string]any{}, nil), cfgItem("old-llm", old, map[string]any{}, nil))},
			{status: 200, body: cfgPage(3)},
		}},
	})
	ch, err := NewModelConfigSet(c).Plan(context.Background(), setDoc(apply.KindAgentModelConfigSet, []string{}), false)
	if err != nil || !reflect.DeepEqual(ch.Fields, []string{"keep", "old-llm"}) {
		t.Fatalf("plan = %+v, %v (queries %v)", ch, err, s.rawQueries("GET /agents/triage-bot/model-configs"))
	}
}

func TestModelConfigClearedDescriptionIsUnchanged(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai"}, nil))},
	})
	ch, err := NewModelConfig(c).Plan(context.Background(), modelDoc(map[string]any{"providerName": "openai", "description": ""}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	c, _ = newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, map[string]any{"providerName": "openai", "description": "old"}, nil))},
	})
	ch, err = NewModelConfig(c).Plan(context.Background(), modelDoc(map[string]any{"providerName": "openai", "description": ""}), false)
	if err != nil || !reflect.DeepEqual(ch.Fields, []string{"spec.description"}) {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

// The server stores a config created without configuration as
// {"policies": []} and keeps it on a PUT that omits configuration.
func TestModelConfigOmittedConfigurationIsLeftAlone(t *testing.T) {
	var put map[string]any
	stored := map[string]any{"providerName": "openai", "configuration": map[string]any{"policies": []any{}}}
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs":           {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID, stored, nil))},
		"PUT /agents/triage-bot/model-configs/" + cfgUID: {status: 200, capture: &put, body: cfgItem("primary-llm", cfgUID, stored, nil)},
	})
	h := NewModelConfig(c)
	ch, err := h.Plan(context.Background(), modelDoc(map[string]any{"providerName": "openai"}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	d := modelDoc(map[string]any{"providerName": "openai", "description": "new"})
	ch, err = h.Plan(context.Background(), d, false)
	if err != nil || !reflect.DeepEqual(ch.Fields, []string{"spec.description"}) {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	if spec, _ := put["spec"].(map[string]any); spec["configuration"] != nil {
		t.Errorf("an omitted configuration must not be sent: %v", spec)
	}
}

func TestModelConfigEmptyPoliciesEqualAbsent(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(cfgItem("primary-llm", cfgUID,
			map[string]any{"providerName": "openai", "configuration": map[string]any{}}, nil))},
	})
	ch, err := NewModelConfig(c).Plan(context.Background(), modelDoc(map[string]any{"providerName": "openai",
		"configuration": map[string]any{"policies": []any{}}}), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

func TestConfigSetApplyReportsDeletedBeforeFailure(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot/model-configs": {status: 200, body: cfgList(
			cfgItem("a-old", cfgUID, map[string]any{}, nil),
			cfgItem("b-old", "22222222-2222-2222-2222-222222222222", map[string]any{}, nil))},
		"DELETE /agents/triage-bot/model-configs/" + cfgUID:                            {status: 204},
		"DELETE /agents/triage-bot/model-configs/22222222-2222-2222-2222-222222222222": {status: 500, body: map[string]any{"message": "boom"}},
	})
	h := NewModelConfigSet(c)
	d := setDoc(apply.KindAgentModelConfigSet, []string{})
	res, err := h.Apply(context.Background(), d, apply.Change{Action: apply.Updated})
	if err == nil || !reflect.DeepEqual(res.Removed, []string{"a-old"}) {
		t.Fatalf("apply = %+v, %v", res, err)
	}
}
