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

package model

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
)

func TestRunInitWritesAModelFolder(t *testing.T) {
	ios, _, _ := testIO(false, false)
	dir := filepath.Join(t.TempDir(), "chat")
	if err := runInit(context.Background(), &InitOptions{IO: ios, Scope: scope(), Name: "chat", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil || len(docs) != 1 || docs[0].Kind != apply.KindModel {
		t.Fatalf("docs = %v, err = %v", docs, err)
	}
	spec := docs[0].Body["spec"].(map[string]any)
	gatewayConfig, _ := spec["gatewayConfig"].(map[string]any)
	if gateways, _ := gatewayConfig["gateways"].([]any); len(gateways) != 1 || gateways[0] != "default" {
		t.Errorf("gatewayConfig = %v", spec["gatewayConfig"])
	}
	target := spec["targets"].([]any)[0].(map[string]any)
	if target["provider"] != placeholderTarget.Provider || spec["routing"] != nil || spec["version"] != "v1.0" {
		t.Errorf("spec = %v", spec)
	}
}

func TestRunInitTwoTargetsGetRouting(t *testing.T) {
	ios, _, _ := testIO(false, false)
	dir := filepath.Join(t.TempDir(), "chat")
	o := &InitOptions{IO: ios, Scope: scope(), Name: "chat", Dir: dir, Targets: []string{"openai-main:gpt-4o", "azure:gpt-4o"}}
	if err := runInit(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	spec := docs[0].Body["spec"].(map[string]any)
	policy := spec["routing"].(map[string]any)["policy"].(map[string]any)
	if len(spec["targets"].([]any)) != 2 || policy["name"] != "model-round-robin" || policy["version"] != "v1" {
		t.Errorf("spec = %v", spec)
	}
}

func TestRunInitRefusals(t *testing.T) {
	for _, o := range []InitOptions{{Name: "Bad Name"}, {Name: "chat", Targets: []string{"nocolon"}}} {
		ios, _, errOut := testIO(false, false)
		dir := filepath.Join(t.TempDir(), "d")
		o.IO, o.Scope, o.Dir = ios, scope(), dir
		if err := runInit(context.Background(), &o); err == nil {
			t.Errorf("%+v: want error", o)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("%+v: nothing may be written", o)
		}
		if o.Name == "chat" && !strings.Contains(errOut.String(), "<provider>:<model>") {
			t.Errorf("stderr = %q", errOut)
		}
	}
}

// init takes the server's rule for a Model's name, so a name the server would
// refuse writes no folder.
func TestRunInitChecksTheModelNameRule(t *testing.T) {
	for name, ok := range map[string]bool{
		"chat-1": true, "a": true, strings.Repeat("a", 63): true,
		"Chat": false, "chat_1": false, "-chat": false, "chat-": false, strings.Repeat("a", 64): false,
	} {
		ios, _, _ := testIO(false, false)
		dir := filepath.Join(t.TempDir(), "m")
		err := runInit(context.Background(), &InitOptions{IO: ios, Scope: scope(), Name: name, Dir: dir})
		if (err == nil) != ok {
			t.Errorf("%q: err = %v", name, err)
		}
		if _, statErr := os.Stat(dir); !ok && statErr == nil {
			t.Errorf("%q: a refused name wrote %s", name, dir)
		}
	}
}

// A provider and model pair given twice is refused before any file is written;
// the same model name under another provider is a separate target.
func TestRunInitRefusesARepeatedTarget(t *testing.T) {
	ios, _, _ := testIO(false, false)
	dir := filepath.Join(t.TempDir(), "m")
	err := runInit(context.Background(), &InitOptions{IO: ios, Scope: scope(), Name: "chat", Dir: dir,
		Targets: []string{"openai-main:gpt-4o", " openai-main : gpt-4o "}})
	if err == nil || !strings.Contains(err.Error(), "openai-main:gpt-4o is given more than once") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(dir); statErr == nil {
		t.Errorf("a refused target wrote %s", dir)
	}
	ios, _, _ = testIO(false, false)
	if err := runInit(context.Background(), &InitOptions{IO: ios, Scope: scope(), Name: "chat", Dir: dir,
		Targets: []string{"openai-main:gpt-4o", "azure-openai:gpt-4o"}}); err != nil {
		t.Errorf("one model name under two providers: %v", err)
	}
}
