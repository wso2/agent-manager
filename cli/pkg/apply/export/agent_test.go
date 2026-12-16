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
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

const (
	agentKey    = "GET /agents/triage-bot"
	settingsKey = "GET /agents/triage-bot/configurations"
	modelsKey   = "GET /agents/triage-bot/model-configs"
	mcpsKey     = "GET /agents/triage-bot/mcp-configs"
	cardKey     = "GET /agents/triage-bot/agent-card"
	a2aProxyKey = "GET /a2a-proxies/triage-bot"
)

func agentServerDoc() map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "Agent",
		"metadata": map[string]any{
			"name": "triage-bot", "uid": uid1, "creationTimestamp": ts,
			"annotations": map[string]any{apply.AnnotationProject: "triage"},
		},
		"spec": map[string]any{
			"displayName":  "Triage Bot",
			"provisioning": map[string]any{"type": "external"},
			"agentType":    map[string]any{"type": "agent-api"},
			"labels":       map[string]any{"team": "support"},
		},
		"status": map[string]any{"state": "ACTIVE", "createdBy": "admin"},
	}
}

func settingsServer() map[string]any {
	return map[string]any{
		"agentName": "triage-bot", "projectName": "triage", "environment": "development",
		"enableApiKeySecurity": true, "enableAutoInstrumentation": false,
		"resilienceTimeoutSeconds": 60,
		"corsConfig":               map[string]any{"enabled": true, "allowOrigin": []any{"https://app.example"}},
	}
}

func modelCfg(name, uid, provider string) map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "AgentModelConfig",
		"metadata": map[string]any{"name": name, "uid": uid, "creationTimestamp": ts,
			"annotations": map[string]any{apply.AnnotationProject: "triage", apply.AnnotationAgent: "triage-bot"}},
		"spec": map[string]any{"providerName": provider, "description": name + " model",
			"environmentVariables": []any{map[string]any{"key": "url", "name": strings.ToUpper(name) + "_URL"}}},
		"status": map[string]any{"url": "https://gw/" + name, "authInfo": map[string]any{"type": "api-key", "value": "gw-key"}},
	}
}

func mcpCfg(name, uid, proxy string) map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "AgentMcpConfig",
		"metadata": map[string]any{"name": name, "uid": uid, "creationTimestamp": ts},
		"spec":     map[string]any{"proxyName": proxy},
		"status":   map[string]any{"url": "https://gw/" + name},
	}
}

func listOf(docs ...map[string]any) map[string]any {
	l := make([]any, len(docs))
	for i, d := range docs {
		l[i] = d
	}
	return map[string]any{"list": l, "count": len(docs), "pagination": map[string]any{"limit": 100, "offset": 0, "total": len(docs)}}
}

func card(source, url string) map[string]any {
	return map[string]any{"source": source, "sourceUrl": url, "status": "fetched", "lastError": ""}
}

func proxyResp(header string) map[string]any {
	spec := map[string]any{"agent": "triage-bot", "protocol": "a2a"}
	if header != "" {
		spec["upstream"] = map[string]any{"auth": map[string]any{"header": header}}
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "A2aProxy",
		"metadata": map[string]any{"name": "triage-bot"}, "spec": spec,
		"status": map[string]any{"state": "DEPLOYED", "gatewayUrl": "https://gw"},
	}
}

// fullAgentRoutes serves an agent with every optional part present.
func fullAgentRoutes() map[string]route {
	return map[string]route{
		agentKey:    {status: 200, body: agentServerDoc()},
		settingsKey: {status: 200, body: settingsServer()},
		modelsKey:   {status: 200, body: listOf(modelCfg("fast", uid1, "openai-main"), modelCfg("smart", uid2, "openai-main"))},
		mcpsKey:     {status: 200, body: listOf(mcpCfg("docs", uid1, "docs-mcp"))},
		cardKey:     {status: 200, body: card("external", "https://agent.example/card.json")},
		a2aProxyKey: {status: 200, body: proxyResp("X-Upstream-Key")},
	}
}

// bareAgentRoutes serves an agent with no settings, configs or A2A.
func bareAgentRoutes() map[string]route {
	return map[string]route{
		agentKey:    {status: 200, body: agentServerDoc()},
		settingsKey: {status: 404, body: nf()},
		modelsKey:   {status: 200, body: listOf()},
		mcpsKey:     {status: 200, body: listOf()},
		cardKey:     {status: 404, body: nf()},
	}
}

func TestAgentExport(t *testing.T) {
	c, f := newFake(t, fullAgentRoutes())
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	want := []Doc{{
		"apiVersion": v1, "kind": "Agent",
		"metadata": map[string]any{"name": "triage-bot", "annotations": map[string]any{apply.AnnotationProject: "triage"}},
		"spec": map[string]any{
			"displayName":  "Triage Bot",
			"provisioning": map[string]any{"type": "external"},
			"agentType":    map[string]any{"type": "agent-api"},
			"labels":       map[string]any{"team": "support"},
			"settings": map[string]any{
				"enableApiKeySecurity": true, "enableAutoInstrumentation": false,
				"resilienceTimeoutSeconds": float64(60),
				"corsConfig":               map[string]any{"enabled": true, "allowOrigin": []any{"https://app.example"}},
			},
			"modelConfigs": []any{
				map[string]any{"metadata": map[string]any{"name": "fast"}, "spec": map[string]any{"providerName": "openai-main", "description": "fast model",
					"environmentVariables": []any{map[string]any{"key": "url", "name": "FAST_URL"}}}},
				map[string]any{"metadata": map[string]any{"name": "smart"}, "spec": map[string]any{"providerName": "openai-main", "description": "smart model",
					"environmentVariables": []any{map[string]any{"key": "url", "name": "SMART_URL"}}}},
			},
			"mcpConfigs": []any{
				map[string]any{"metadata": map[string]any{"name": "docs"}, "spec": map[string]any{"proxyName": "docs-mcp"}},
			},
			"a2a": map[string]any{"cardUrl": "https://agent.example/card.json"},
			"a2aProxy": map[string]any{"spec": map[string]any{"upstream": map[string]any{"auth": map[string]any{
				"header": "X-Upstream-Key", "value": "${env:CHOREO_AM_TRIAGE_BOT_A2A_AUTH}",
			}}}},
		},
	}}
	if !reflect.DeepEqual(res.Placeholders, []string{"CHOREO_AM_TRIAGE_BOT_A2A_AUTH"}) {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
	if !reflect.DeepEqual(docs, want) {
		t.Fatalf("docs =\n%s\nwant\n%s", asJSON(t, docs), asJSON(t, want))
	}
	// Every agent route carries ?project=.
	for _, k := range []string{agentKey, settingsKey, modelsKey, mcpsKey, cardKey, a2aProxyKey} {
		qs := f.rawQueries(k)
		if len(qs) == 0 || !strings.Contains(qs[0], "project=triage") {
			t.Errorf("%s queries = %v, want project=triage", k, qs)
		}
	}
}

// TestAgentExportOmitsEmptyParts: an empty list written back would delete
// every config on apply, so parts the agent lacks must be absent.
func TestAgentExportOmitsEmptyParts(t *testing.T) {
	c, f := newFake(t, bareAgentRoutes())
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	spec := sub(t, docs[0], "spec")
	for _, k := range []string{"settings", "modelConfigs", "mcpConfigs", "a2a"} {
		if _, has := spec[k]; has {
			t.Errorf("spec.%s present: %v", k, spec[k])
		}
	}
	// No card source: the proxy is not even asked about.
	if n := f.count(a2aProxyKey); n != 0 {
		t.Errorf("a2a-proxy called %d times for an agent without a card", n)
	}
}

func TestAgentExportPlatformCardOmitsA2A(t *testing.T) {
	r := bareAgentRoutes()
	r[cardKey] = route{status: 200, body: card("platform", "https://gw/card")}
	c, _ := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	if _, has := sub(t, docs[0], "spec")["a2a"]; has {
		t.Errorf("a2a exported for a platform card source")
	}
}

func TestAgentExportA2AWithoutProxy(t *testing.T) {
	r := bareAgentRoutes()
	r[cardKey] = route{status: 200, body: card("external", "https://agent.example/card.json")}
	r[a2aProxyKey] = route{status: 404, body: nf()}
	c, _ := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	a2a := sub(t, docs[0], "spec", "a2a")
	if !reflect.DeepEqual(a2a, map[string]any{"cardUrl": "https://agent.example/card.json"}) {
		t.Errorf("a2a = %v", a2a)
	}
}

func TestAgentExportProxyWithoutHeader(t *testing.T) {
	r := bareAgentRoutes()
	r[cardKey] = route{status: 200, body: card("external", "https://agent.example/card.json")}
	r[a2aProxyKey] = route{status: 200, body: proxyResp("")}
	c, _ := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	if p := sub(t, docs[0], "spec", "a2aProxy"); !reflect.DeepEqual(p, map[string]any{}) {
		t.Errorf("a2aProxy = %#v, want an empty mapping (proxied, no upstream auth)", p)
	}
}

func TestAgentExportPagesConfigs(t *testing.T) {
	page1 := make([]map[string]any, 100)
	for i := range page1 {
		page1[i] = modelCfg(fmt.Sprintf("m%03d", i), uid1, "openai-main")
	}
	r := bareAgentRoutes()
	r[modelsKey] = route{seq: []route{
		{status: 200, body: listOf(page1...)},
		{status: 200, body: listOf(modelCfg("last", uid2, "openai-main"))},
		{status: 200, body: listOf()},
	}}
	c, f := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	if got := len(sub(t, docs[0], "spec")["modelConfigs"].([]any)); got != 101 {
		t.Errorf("modelConfigs = %d, want 101", got)
	}
	qs := f.rawQueries(modelsKey)
	if len(qs) != 3 || !strings.Contains(qs[0], "limit=100") || !strings.Contains(qs[1], "offset=100") || !strings.Contains(qs[2], "offset=101") {
		t.Errorf("queries = %v", qs)
	}
}

func TestAgentRoundTrip(t *testing.T) {
	c, _ := newFake(t, fullAgentRoutes())
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	// agent + settings + a2a + 2 model configs + 1 mcp config + 2 set docs
	if got := planAll(t, c, docs); len(got) != 8 {
		t.Fatalf("planned %d documents, want 8", len(got))
	}
}

func TestAgentRoundTripBare(t *testing.T) {
	c, _ := newFake(t, bareAgentRoutes())
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	planAll(t, c, docs)
}

func TestAgentExportCarriesProjectEvenWhenServerOmitsIt(t *testing.T) {
	r := bareAgentRoutes()
	d := agentServerDoc()
	delete(d["metadata"].(map[string]any), "annotations")
	r[agentKey] = route{status: 200, body: d}
	c, _ := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	ann := sub(t, docs[0], "metadata", "annotations")
	if ann[apply.AnnotationProject] != "triage" {
		t.Errorf("annotations = %v", ann)
	}
}

func TestOrgLevelKindsNeverCarryProject(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)}, // fixture carries the project annotation
		gwcfgKey:    {status: 404, body: nf()},
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	if meta := sub(t, docs[0], "metadata"); meta["annotations"] != nil {
		t.Errorf("metadata = %v, want no annotations", meta)
	}
}

func TestAgentErrors(t *testing.T) {
	missing := func(key string, rt route) map[string]route {
		r := fullAgentRoutes()
		r[key] = rt
		return r
	}
	boom := route{status: 500, body: map[string]any{"code": "BOOM", "message": "x"}}
	off := route{status: 501, body: map[string]any{"code": "MODULE_DISABLED", "message": "off"}}
	cases := []struct {
		name   string
		routes map[string]route
		code   string
	}{
		{"agent missing", missing(agentKey, route{status: 404, body: nf()}), "NOT_FOUND"},
		{"settings fail", missing(settingsKey, boom), "BOOM"},
		{"models fail", missing(modelsKey, boom), "BOOM"},
		{"mcp fail", missing(mcpsKey, boom), "BOOM"},
		{"card fails", missing(cardKey, boom), "BOOM"},
		{"proxy fails", missing(a2aProxyKey, boom), "BOOM"},
		{"agent itself disabled", missing(agentKey, off), clierr.FeatureUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newFake(t, tc.routes)
			_, err := Agent(context.Background(), c, "triage", "triage-bot")
			var ce clierr.CLIError
			if !errors.As(err, &ce) || ce.Code != tc.code {
				t.Fatalf("err = %v, want code %s", err, tc.code)
			}
		})
	}
}

// TestAgentPlatformCardLeavesProxyAlone: a proxy behind a platform card source
// is not exported, and is not even read.
func TestAgentPlatformCardLeavesProxyAlone(t *testing.T) {
	r := bareAgentRoutes()
	r[cardKey] = route{status: 200, body: card("platform", "https://gw/card")}
	r[a2aProxyKey] = route{status: 200, body: proxyResp("X-Key")}
	c, f := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	if err != nil {
		t.Fatal(err)
	}
	if _, has := sub(t, res.Docs[0], "spec")["a2a"]; has || f.count(a2aProxyKey) != 0 {
		t.Errorf("a2a exported or proxy read (calls %d)", f.count(a2aProxyKey))
	}
}

func TestAgentExportShortPageIsNotTheEnd(t *testing.T) {
	page1 := make([]map[string]any, 99)
	for i := range page1 {
		page1[i] = modelCfg(fmt.Sprintf("m%03d", i), uid1, "openai-main")
	}
	withTotal := func(m map[string]any) map[string]any {
		m["pagination"] = map[string]any{"limit": 100, "offset": 0, "count": 100}
		return m
	}
	r := bareAgentRoutes()
	r[modelsKey] = route{seq: []route{
		{status: 200, body: withTotal(listOf(page1...))},
		{status: 200, body: withTotal(listOf(modelCfg("last", uid2, "openai-main")))},
	}}
	c, f := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(sub(t, res.Docs[0], "spec")["modelConfigs"].([]any)); got != 100 {
		t.Errorf("modelConfigs = %d, want 100 (queries %v)", got, f.rawQueries(modelsKey))
	}
}
