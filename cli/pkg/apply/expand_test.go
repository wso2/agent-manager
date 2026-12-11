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

func agentDoc(ext map[string]any) Doc {
	spec := map[string]any{"provisioning": map[string]any{"type": "external"}}
	if ext != nil {
		spec["extensions"] = ext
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

func gw(m map[string]any) map[string]any { return map[string]any{ExtensionKey: m} }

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

func TestExpandStripsExtensions(t *testing.T) {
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
	if _, ok := spec["extensions"]; ok {
		t.Error("expanded Agent still has extensions")
	}
	if spec["provisioning"] == nil {
		t.Error("expanded Agent lost its other spec fields")
	}
	if _, ok := in.Body["spec"].(map[string]any)["extensions"]; !ok {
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

func TestExpandUnknownKey(t *testing.T) {
	_, err := Expand([]Doc{agentDoc(gw(map[string]any{"bindings": []any{}}))})
	if err == nil || !strings.Contains(err.Error(), "/a/bot.yaml") || !strings.Contains(err.Error(), "bindings") {
		t.Fatalf("got %v", err)
	}
}

func TestExpandUnknownExtension(t *testing.T) {
	_, err := Expand([]Doc{agentDoc(map[string]any{"other": map[string]any{}})})
	if err == nil || !strings.Contains(err.Error(), "/a/bot.yaml") || !strings.Contains(err.Error(), "other") {
		t.Fatalf("got %v", err)
	}
}

func TestExpandPassesThroughOtherDocs(t *testing.T) {
	plain := Doc{Kind: KindLlmProvider, Name: "p", File: "/a/p.yaml"}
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
