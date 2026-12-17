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

package apply

import (
	"reflect"
	"strings"
	"testing"
)

func agentDoc(gwKeys map[string]any) Doc {
	spec := map[string]any{"provisioning": map[string]any{"type": "external"}}
	for k, v := range gwKeys {
		spec[k] = v
	}
	return Doc{
		Kind: KindAgent, Name: "bot", Project: "support", File: "/a/bot.yaml", Index: 3,
		Body: map[string]any{"apiVersion": APIVersion, "kind": KindAgent,
			"metadata": map[string]any{"name": "bot"}, "spec": spec},
	}
}

func item(name string) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": name}, "spec": map[string]any{"x": name}}
}

func gw(m map[string]any) map[string]any { return m }

func TestExpandFullAgent(t *testing.T) {
	in := agentDoc(gw(map[string]any{
		"settings":     map[string]any{"enabled": true},
		"modelConfigs": []any{item("m1"), item("m2")},
		"mcpConfigs":   []any{item("c1")},
		"a2a":          map[string]any{"cardUrl": "http://x"},
	}))
	out, err := Expand([]Doc{in})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 8 {
		t.Fatalf("got %d docs: %+v", len(out), out)
	}
	count := map[string]int{}
	for _, d := range out {
		count[d.Kind]++
		if d.Project != "support" || d.File != "/a/bot.yaml" || d.Index != 3 {
			t.Errorf("%s lost placement: %+v", d.Kind, d)
		}
		if d.Kind != KindAgent && (d.Owner != "bot" || !AgentOwned(d.Kind)) {
			t.Errorf("%s owner %q", d.Kind, d.Owner)
		}
	}
	want := map[string]int{KindAgent: 1, KindAgentGatewaySettings: 1, KindAgentModelConfig: 2, KindAgentMcpConfig: 1,
		KindAgentA2A: 1, KindAgentModelConfigSet: 1, KindAgentMcpConfigSet: 1}
	if !reflect.DeepEqual(count, want) {
		t.Fatalf("got %v", count)
	}
	for _, d := range out {
		switch d.Kind {
		case KindAgentModelConfig:
			if d.Name != "m1" && d.Name != "m2" {
				t.Errorf("name %q", d.Name)
			}
			if d.Body["apiVersion"] != APIVersion || d.Body["kind"] != KindAgentModelConfig ||
				d.Body["metadata"].(map[string]any)["name"] != d.Name || d.Body["spec"].(map[string]any)["x"] != d.Name {
				t.Errorf("body %+v", d.Body)
			}
		case KindAgentGatewaySettings:
			if d.Name != "bot" || d.Body["spec"].(map[string]any)["enabled"] != true {
				t.Errorf("settings %+v", d)
			}
		case KindAgentA2A:
			if d.Name != "bot" || d.Body["spec"].(map[string]any)["cardUrl"] != "http://x" {
				t.Errorf("a2a %+v", d)
			}
		case KindAgentModelConfigSet:
			if d.Name != "bot" || !reflect.DeepEqual(d.Body["spec"], map[string]any{"names": []string{"m1", "m2"}}) {
				t.Errorf("set %+v", d.Body)
			}
		}
	}
}

func TestExpandStripsGatewayKeys(t *testing.T) {
	in := agentDoc(gw(map[string]any{"settings": map[string]any{"enabled": true}}))
	out, err := Expand([]Doc{in})
	if err != nil {
		t.Fatal(err)
	}
	var agent Doc
	for _, d := range out {
		if d.Kind == KindAgent {
			agent = d
		}
	}
	spec := agent.Body["spec"].(map[string]any)
	if _, ok := spec["settings"]; ok {
		t.Error("expanded Agent still has settings")
	}
	if spec["provisioning"] == nil {
		t.Error("expanded Agent lost its other spec fields")
	}
	if _, ok := in.Body["spec"].(map[string]any)["settings"]; !ok {
		t.Error("input Doc was mutated")
	}
}

func TestExpandAbsentListsMakeNoSet(t *testing.T) {
	out, err := Expand([]Doc{agentDoc(gw(map[string]any{"a2a": map[string]any{"cardUrl": "u"}}))})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range out {
		if d.Kind == KindAgentModelConfigSet || d.Kind == KindAgentMcpConfigSet {
			t.Errorf("unexpected %s", d.Kind)
		}
	}
	if len(out) != 2 {
		t.Errorf("got %d docs", len(out))
	}
}

func TestExpandEmptyListMakesSet(t *testing.T) {
	out, err := Expand([]Doc{agentDoc(gw(map[string]any{"modelConfigs": []any{}}))})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range out {
		if d.Kind == KindAgentModelConfigSet {
			if !reflect.DeepEqual(d.Body["spec"], map[string]any{"names": []string{}}) {
				t.Errorf("got %+v", d.Body)
			}
			return
		}
	}
	t.Fatal("no AgentModelConfigSet")
}

func TestExpandItemWithoutName(t *testing.T) {
	_, err := Expand([]Doc{agentDoc(gw(map[string]any{"mcpConfigs": []any{map[string]any{"spec": map[string]any{}}}}))})
	if err == nil || !strings.Contains(err.Error(), "/a/bot.yaml") || !strings.Contains(err.Error(), "metadata.name") {
		t.Fatalf("got %v", err)
	}
}

func TestExpandLeavesExtensionsAlone(t *testing.T) {
	out, err := Expand([]Doc{agentDoc(map[string]any{"extensions": map[string]any{"other": 1}})})
	if err != nil || len(out) != 1 {
		t.Fatalf("got %+v, %v", out, err)
	}
	if _, ok := out[0].Body["spec"].(map[string]any)["extensions"]; !ok {
		t.Error("extensions must stay in the Agent body untouched")
	}
}

func TestExpandPassesThroughOtherDocs(t *testing.T) {
	plain := Doc{Kind: KindMcpServer, Name: "p", File: "/a/p.yaml"}
	out, err := Expand([]Doc{plain, agentDoc(nil)})
	if err != nil || len(out) != 2 || out[0].Name != "p" || out[1].Kind != KindAgent {
		t.Fatalf("got %+v, %v", out, err)
	}
}

func TestExpandNullListIsAnError(t *testing.T) {
	_, err := Expand([]Doc{agentDoc(gw(map[string]any{"modelConfigs": nil}))})
	if err == nil || !strings.Contains(err.Error(), "/a/bot.yaml") || !strings.Contains(err.Error(), "modelConfigs") || !strings.Contains(err.Error(), "null") {
		t.Fatalf("got %v", err)
	}
}

func providerDoc(spec map[string]any) Doc {
	return Doc{
		Kind: KindLlmProvider, Name: "openai-main", File: "/a/openai.yaml", Index: 2,
		Body: map[string]any{"apiVersion": APIVersion, "kind": KindLlmProvider,
			"metadata": map[string]any{"name": "openai-main"}, "spec": spec},
	}
}

func TestExpandProviderGatewayConfig(t *testing.T) {
	gc := map[string]any{"context": "/openai", "gateways": []any{"default"}}
	in := providerDoc(map[string]any{"template": "openai", "gatewayConfig": gc})
	out, err := Expand([]Doc{in})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Kind != KindLlmProvider || out[1].Kind != KindLlmProviderGatewayConfig {
		t.Fatalf("got %+v", out)
	}
	if _, ok := out[0].Body["spec"].(map[string]any)["gatewayConfig"]; ok {
		t.Error("expanded provider still has gatewayConfig")
	}
	if out[0].Body["spec"].(map[string]any)["template"] != "openai" {
		t.Error("expanded provider lost its other spec fields")
	}
	if _, ok := in.Body["spec"].(map[string]any)["gatewayConfig"]; !ok {
		t.Error("input Doc was mutated")
	}
	c := out[1]
	if c.Name != "openai-main" || c.File != "/a/openai.yaml" || c.Index != 2 {
		t.Errorf("config doc placement: %+v", c)
	}
	want := map[string]any{"apiVersion": APIVersion, "kind": KindLlmProviderGatewayConfig,
		"metadata": map[string]any{"name": "openai-main"}, "spec": gc}
	if !reflect.DeepEqual(c.Body, want) {
		t.Errorf("body = %+v", c.Body)
	}
	// The config must not alias the input.
	c.Body["spec"].(map[string]any)["context"] = "/changed"
	if gc["context"] != "/openai" {
		t.Error("config doc aliases the input")
	}
}

func TestExpandProviderWithoutGatewayConfig(t *testing.T) {
	out, err := Expand([]Doc{providerDoc(map[string]any{"template": "openai"})})
	if err != nil || len(out) != 1 || out[0].Kind != KindLlmProvider {
		t.Fatalf("got %+v, %v", out, err)
	}
}

func TestExpandProviderGatewayConfigErrors(t *testing.T) {
	for name, v := range map[string]any{"null": nil, "list": []any{"x"}, "string": "x"} {
		_, err := Expand([]Doc{providerDoc(map[string]any{"gatewayConfig": v})})
		if err == nil || !strings.Contains(err.Error(), "/a/openai.yaml") || !strings.Contains(err.Error(), "spec.gatewayConfig") {
			t.Errorf("%s: got %v", name, err)
		}
	}
	_, err := Expand([]Doc{providerDoc(map[string]any{"gatewayConfig": nil})})
	if !strings.Contains(err.Error(), "null") {
		t.Errorf("null error should say null: %v", err)
	}
}

func TestExpandAgentListMustBeList(t *testing.T) {
	_, err := Expand([]Doc{agentDoc(gw(map[string]any{"mcpConfigs": "x"}))})
	if err == nil || !strings.Contains(err.Error(), "must be a list") {
		t.Fatalf("got %v", err)
	}
}

// An empty `gatewayConfig: {}` is still a map, so it expands into a
// gateway-config document with an empty spec. Applying it PUTs an empty
// config, the same as an empty agent `settings` block does.
func TestExpandProviderEmptyGatewayConfig(t *testing.T) {
	out, err := Expand([]Doc{providerDoc(map[string]any{"template": "openai", "gatewayConfig": map[string]any{}})})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[1].Kind != KindLlmProviderGatewayConfig {
		t.Fatalf("got %+v", out)
	}
	spec, ok := out[1].Body["spec"].(map[string]any)
	if !ok || len(spec) != 0 {
		t.Fatalf("spec = %#v", out[1].Body["spec"])
	}
}

// Delete reads only identities: spec problems that apply refuses must not
// block it, and the configs an Agent names are still found.
func TestExpandIdentityIgnoresSpecProblems(t *testing.T) {
	agent := Doc{Kind: KindAgent, Name: "bot", Project: "p", Body: map[string]any{"spec": map[string]any{
		"modelConfigs": nil,
		"mcpConfigs": []any{
			map[string]any{"metadata": map[string]any{"name": "gh"}},
			map[string]any{"spec": map[string]any{}},
		},
	}}}
	provider := Doc{Kind: KindLlmProvider, Name: "openai", Body: map[string]any{"spec": map[string]any{"gatewayConfig": nil}}}
	if _, err := Expand([]Doc{agent}); err == nil {
		t.Fatal("apply must still refuse a null list")
	}
	out, err := ExpandIdentity([]Doc{agent, provider})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, d := range out {
		kinds = append(kinds, d.Kind+"/"+d.Name)
	}
	got := strings.Join(kinds, ",")
	if got != "Agent/bot,AgentMcpConfig/gh,AgentMcpConfigSet/bot,LlmProvider/openai" {
		t.Fatalf("docs = %s", got)
	}
}

// spec.a2aProxy rides in the one A2A document under spec.proxy, as the A2aProxy spec, so the card and the proxy
// keep the order the server needs.
func TestExpandA2AProxy(t *testing.T) {
	auth := map[string]any{"header": "X-Key", "value": "v"}
	cases := map[string]struct {
		keys map[string]any
		want map[string]any
	}{
		"direct": {
			map[string]any{"a2a": map[string]any{"cardUrl": "u"}},
			map[string]any{"cardUrl": "u"},
		},
		"bare key proxies without auth": {
			map[string]any{"a2a": map[string]any{"cardUrl": "u"}, "a2aProxy": nil},
			map[string]any{"cardUrl": "u", "proxy": map[string]any{}},
		},
		"empty mapping proxies without auth": {
			map[string]any{"a2a": map[string]any{"cardUrl": "u"}, "a2aProxy": map[string]any{}},
			map[string]any{"cardUrl": "u", "proxy": map[string]any{}},
		},
		"upstream auth": {
			map[string]any{"a2a": map[string]any{"cardUrl": "u"},
				"a2aProxy": map[string]any{"spec": map[string]any{"upstream": map[string]any{"auth": auth}}}},
			map[string]any{"cardUrl": "u", "proxy": map[string]any{"upstream": map[string]any{"auth": auth}}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := Expand([]Doc{agentDoc(gw(tc.keys))})
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			for _, d := range out {
				if d.Kind == KindAgentA2A {
					got, _ = d.Body["spec"].(map[string]any)
				}
				if d.Kind == KindAgent {
					if _, ok := d.Body["spec"].(map[string]any)["a2aProxy"]; ok {
						t.Error("the Agent sent to the server still carries a2aProxy")
					}
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("AgentA2A spec = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestExpandA2AProxyErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		keys map[string]any
		want string
	}{
		"old proxy key":     {map[string]any{"a2a": map[string]any{"cardUrl": "u", "proxy": map[string]any{}}}, "spec.a2a.proxy is now spec.a2aProxy"},
		"proxy without a2a": {map[string]any{"a2aProxy": map[string]any{}}, "spec.a2aProxy needs spec.a2a.cardUrl"},
		"metadata given": {map[string]any{"a2a": map[string]any{"cardUrl": "u"},
			"a2aProxy": map[string]any{"metadata": map[string]any{"name": "x"}}}, "spec.a2aProxy.metadata is not allowed"},
		"another agent": {map[string]any{"a2a": map[string]any{"cardUrl": "u"},
			"a2aProxy": map[string]any{"spec": map[string]any{"agent": "other"}}}, "must be the agent's own name"},
		"not a mapping": {map[string]any{"a2a": map[string]any{"cardUrl": "u"}, "a2aProxy": "yes"}, "spec.a2aProxy must be a mapping"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Expand([]Doc{agentDoc(gw(tc.keys))})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, err := ExpandIdentity([]Doc{agentDoc(gw(tc.keys))}); err != nil {
				t.Errorf("delete must not refuse the file: %v", err)
			}
		})
	}
}

func serverDoc(project string, spec map[string]any) Doc {
	meta := map[string]any{"name": "github"}
	return Doc{Kind: KindMcpServer, Name: "github", Project: project, File: "/a/s.yaml",
		Body: map[string]any{"apiVersion": APIVersion, "kind": KindMcpServer, "metadata": meta, "spec": spec}}
}

// spec.mcpProxy becomes the McpProxy that fronts the server: named after it, in
// its project, with spec.mcpServer filled in and the server's display name by
// default. The server's own document no longer carries the key.
func TestExpandServerProxy(t *testing.T) {
	in := serverDoc("shop", map[string]any{
		"displayName": "GitHub",
		"upstream":    map[string]any{"url": "https://mcp.example.com"},
		"mcpProxy":    map[string]any{"spec": map[string]any{"version": "v1", "gateways": []any{"blue"}}},
	})
	out, err := Expand([]Doc{in})
	if err != nil || len(out) != 2 {
		t.Fatalf("out = %+v, err = %v", out, err)
	}
	server, proxy := out[0], out[1]
	if _, ok := server.Body["spec"].(map[string]any)["mcpProxy"]; ok {
		t.Error("the server's document still carries spec.mcpProxy")
	}
	if _, ok := in.Body["spec"].(map[string]any)["mcpProxy"]; !ok {
		t.Error("Expand changed its input")
	}
	if proxy.Kind != KindMcpProxy || proxy.Name != "github" || proxy.Project != "shop" || proxy.Owner != "github" {
		t.Fatalf("proxy = %+v", proxy)
	}
	want := map[string]any{"version": "v1", "gateways": []any{"blue"}, "mcpServer": "github", "displayName": "GitHub"}
	if got := proxy.Body["spec"]; !reflect.DeepEqual(got, want) {
		t.Errorf("spec = %v", got)
	}
	meta := proxy.Body["metadata"].(map[string]any)
	if !reflect.DeepEqual(meta["annotations"], map[string]any{AnnotationProject: "shop"}) {
		t.Errorf("metadata = %v", meta)
	}
	if err := Validate(out); err != nil {
		t.Errorf("validate: %v", err)
	}

	// A delete writes no proxy: deleting the server deletes it.
	out, err = ExpandIdentity([]Doc{in})
	if err != nil || len(out) != 1 || out[0].Kind != KindMcpServer {
		t.Fatalf("delete: out = %+v, err = %v", out, err)
	}
	// No key, no proxy.
	out, _ = Expand([]Doc{serverDoc("", map[string]any{"displayName": "GitHub"})})
	if len(out) != 1 {
		t.Fatalf("no mcpProxy: out = %+v", out)
	}
	// A bare key is a proxy with the defaults.
	out, err = Expand([]Doc{serverDoc("", map[string]any{"displayName": "GitHub", "mcpProxy": nil})})
	if err != nil || len(out) != 2 || out[1].Body["metadata"].(map[string]any)["annotations"] != nil {
		t.Fatalf("bare key: out = %+v, err = %v", out, err)
	}
}

func TestExpandServerProxyRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		proxy any
		want  string
	}{
		"not a mapping":    {"yes", "spec.mcpProxy must be a mapping"},
		"metadata given":   {map[string]any{"metadata": map[string]any{"name": "x"}}, "spec.mcpProxy.metadata is not allowed"},
		"spec not a map":   {map[string]any{"spec": "x"}, "spec.mcpProxy.spec must be a mapping"},
		"another server":   {map[string]any{"spec": map[string]any{"mcpServer": "other"}}, "must be the server's own name"},
		"its own upstream": {map[string]any{"spec": map[string]any{"upstream": map[string]any{"url": "u"}}}, "spec.mcpProxy.spec.upstream is not allowed"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := serverDoc("", map[string]any{"mcpProxy": tc.proxy})
			if _, err := Expand([]Doc{doc}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, err := ExpandIdentity([]Doc{doc}); err != nil {
				t.Errorf("delete must not refuse the file: %v", err)
			}
		})
	}
}
