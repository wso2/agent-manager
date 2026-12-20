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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Model names providers and endpoints and is placed only where they are
// served, so it follows them and their gateway configs; delete reverses it.
func TestModelKindsOrder(t *testing.T) {
	before := [][2]string{
		{KindLlmProvider, KindModelEndpoint},
		{KindModelEndpoint, KindModel},
		{KindLlmProvider, KindModel},
		{KindLlmProviderGatewayConfig, KindModelGatewayConfig},
		{KindModelEndpointGatewayConfig, KindModelGatewayConfig},
		{KindModel, KindModelGatewayConfig},
		{KindModelGatewayConfig, KindAgent},
	}
	for _, p := range before {
		if Order(p[0]) < 0 || Order(p[1]) < 0 || Order(p[0]) >= Order(p[1]) {
			t.Errorf("%s (%d) must apply before %s (%d)", p[0], Order(p[0]), p[1], Order(p[1]))
		}
	}
	docs := Sort([]Doc{{Kind: KindModel, Name: "m"}, {Kind: KindModelEndpoint, Name: "e"}, {Kind: KindLlmProvider, Name: "p"}})
	if docs[0].Kind != KindLlmProvider || docs[1].Kind != KindModelEndpoint || docs[2].Kind != KindModel {
		t.Errorf("sorted = %v", docs)
	}
}

func TestValidateRefusesBuiltInEndpoint(t *testing.T) {
	for _, kind := range []string{KindModelEndpoint, KindModelEndpointGatewayConfig} {
		d := Doc{Kind: kind, Name: BuiltInModelEndpoint, File: "/a/ep.yaml"}
		for _, check := range []func([]Doc) error{Validate, ValidateIdentity} {
			err := check([]Doc{d})
			if err == nil || !strings.Contains(err.Error(), "built-in endpoint") || !strings.Contains(err.Error(), "/a/ep.yaml") {
				t.Errorf("%s: err = %v", kind, err)
			}
		}
	}
	if err := Validate([]Doc{{Kind: KindModelEndpoint, Name: "partners"}, {Kind: KindModel, Name: "chat"}}); err != nil {
		t.Errorf("err = %v", err)
	}
}

// Models and endpoints are org-level: one name under two projects is one resource.
func TestValidateModelDuplicateAcrossProjects(t *testing.T) {
	err := Validate([]Doc{{Kind: KindModel, Name: "chat", Project: "a", File: "x"}, {Kind: KindModel, Name: "chat", Project: "b", File: "y"}})
	if err == nil || !strings.Contains(err.Error(), "duplicate Model") {
		t.Errorf("err = %v", err)
	}
}

func TestExpandModelGatewayConfig(t *testing.T) {
	for kind, gcKind := range map[string]string{KindModel: KindModelGatewayConfig, KindModelEndpoint: KindModelEndpointGatewayConfig} {
		in := Doc{Kind: kind, Name: "x", File: "/a/x.yaml", Body: map[string]any{"spec": map[string]any{
			"displayName": "X", "gatewayConfig": map[string]any{"gateways": []any{"blue"}}}}}
		out, err := Expand([]Doc{in})
		if err != nil || len(out) != 2 || out[1].Kind != gcKind || out[1].Name != "x" {
			t.Fatalf("%s: out = %v, err = %v", kind, out, err)
		}
		if _, ok := out[0].Body["spec"].(map[string]any)["gatewayConfig"]; ok {
			t.Errorf("%s still has gatewayConfig", kind)
		}
		bad := Doc{Kind: kind, Name: "x", File: "/a/x.yaml", Body: map[string]any{"spec": map[string]any{"gatewayConfig": nil}}}
		if _, err := Expand([]Doc{bad}); err == nil || !strings.Contains(err.Error(), kind+` "x": spec.gatewayConfig is empty`) {
			t.Errorf("%s: err = %v", kind, err)
		}
		bad.Body["spec"] = map[string]any{"gatewayConfig": "blue"}
		if _, err := Expand([]Doc{bad}); err == nil || !strings.Contains(err.Error(), "must be a mapping") {
			t.Errorf("%s: err = %v", kind, err)
		}
	}
}

func TestReadRefusesSeparateModelGatewayConfig(t *testing.T) {
	dir := t.TempDir()
	body := "apiVersion: " + APIVersion + "\nkind: ModelGatewayConfig\nmetadata:\n  name: chat\nspec: {}\n"
	if err := os.WriteFile(filepath.Join(dir, "gw.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Read([]string{dir})
	if err == nil || !strings.Contains(err.Error(), "put the gateway config under the Model's spec.gatewayConfig") {
		t.Fatalf("err = %v", err)
	}
}
