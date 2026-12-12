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

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestRunInit_WritesAgentFolder(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "bot")
	err := runInit(context.Background(), &InitOptions{IO: io, Name: "triage-bot", Project: "support", Dir: dir,
		LlmProviders: []string{"openai-main"}, McpProxies: []string{"github-mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil || len(docs) != 1 || docs[0].Project != "support" {
		t.Fatalf("docs = %+v, err = %v", docs, err)
	}
	expanded, err := apply.Expand(docs)
	if err != nil {
		t.Fatal(err)
	}
	if err := apply.Validate(expanded); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestRunInit_NoProjectIsValidationError(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "bot")
	err := runInit(context.Background(), &InitOptions{IO: io, Name: "bot", Dir: dir})
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation {
		t.Fatalf("err = %v, want Validation", err)
	}
	if _, serr := apply.Read([]string{dir}); serr == nil {
		t.Error("nothing may be written")
	}
}

func TestRunInit_NameRules(t *testing.T) {
	cases := []struct {
		name, project string
		llm, proxy    []string
		ok            bool
	}{
		{"bot", "support", []string{"my_provider", "OpenAI"}, []string{"gh-mcp"}, true},
		{"1bot", "support", nil, nil, false},
		{"-x", "support", nil, nil, false},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaa", "support", nil, nil, false},
		{"bot", "1proj", nil, nil, false},
		{"bot", "support", []string{"bad name"}, nil, false},
		{"bot", "support", nil, []string{"My_Proxy"}, false},
	}
	for _, c := range cases {
		io, _, _, _ := iostreams.Test()
		dir := filepath.Join(t.TempDir(), "d")
		err := runInit(context.Background(), &InitOptions{IO: io, Name: c.name, Project: c.project, Dir: dir, LlmProviders: c.llm, McpProxies: c.proxy})
		if (err == nil) != c.ok {
			t.Errorf("%+v: err = %v", c, err)
		}
	}
}

func TestRunInit_RefusesRepeatedBindings(t *testing.T) {
	for _, o := range []InitOptions{
		{LlmProviders: []string{"openai-main", "openai-main"}},
		{McpProxies: []string{"github-mcp", "other", "github-mcp"}},
	} {
		io, _, _, _ := iostreams.Test()
		dir := filepath.Join(t.TempDir(), "bot")
		o.IO, o.Name, o.Project, o.Dir = io, "bot", "support", dir
		err := runInit(context.Background(), &o)
		var ce clierr.CLIError
		if !errors.As(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "more than once") {
			t.Fatalf("err = %v", err)
		}
		if _, serr := os.Stat(dir); serr == nil {
			t.Error("the folder was created")
		}
	}
}

// The service refuses a variable name over 255 characters, so init refuses a
// handle whose binding names would exceed it, before writing anything.
func TestRunInit_BindingNameLimit(t *testing.T) {
	for _, c := range []struct {
		n  int
		ok bool
	}{{246, true}, {247, false}} {
		io, _, _, _ := iostreams.Test()
		dir := filepath.Join(t.TempDir(), "bot")
		err := runInit(context.Background(), &InitOptions{IO: io, Name: "bot", Project: "support", Dir: dir,
			LlmProviders: []string{strings.Repeat("a", c.n)}})
		if c.ok {
			if err != nil {
				t.Fatalf("%d: %v", c.n, err)
			}
			continue
		}
		var ce clierr.CLIError
		if !errors.As(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "--llm-provider") || !strings.Contains(ce.Message, "255") {
			t.Fatalf("%d: err = %v", c.n, err)
		}
		if _, serr := os.Stat(dir); !os.IsNotExist(serr) {
			t.Errorf("%d: folder written", c.n)
		}
	}
}

// Distinct handles that map to one binding variable would make two configs
// read the same URL and key, so init refuses them, naming both, before
// writing anything.
func TestRunInit_RefusesCollidingBindingNames(t *testing.T) {
	for _, c := range []struct {
		llm, mcp []string
		want     []string
	}{
		{[]string{"a-b", "a_b"}, nil, []string{`--llm-provider "a-b"`, `--llm-provider "a_b"`, "A_B_BASE_URL"}},
		{[]string{"x-mcp"}, []string{"x"}, []string{`--llm-provider "x-mcp"`, `--mcp-proxy "x"`, "X_MCP_API_KEY"}},
	} {
		io, _, _, _ := iostreams.Test()
		dir := filepath.Join(t.TempDir(), "bot")
		err := runInit(context.Background(), &InitOptions{IO: io, Name: "bot", Project: "support", Dir: dir,
			LlmProviders: c.llm, McpProxies: c.mcp})
		var ce clierr.CLIError
		if !errors.As(err, &ce) || ce.Code != clierr.Validation {
			t.Fatalf("%v %v: err = %v", c.llm, c.mcp, err)
		}
		for _, w := range c.want {
			if !strings.Contains(ce.Message, w) {
				t.Errorf("%q lacks %q", ce.Message, w)
			}
		}
		if _, serr := os.Stat(dir); !os.IsNotExist(serr) {
			t.Errorf("%v %v: folder written", c.llm, c.mcp)
		}
	}
}
