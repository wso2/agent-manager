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
	"errors"
	"path/filepath"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestRunInit_WritesAgentFolder(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "bot")
	err := runInit(&InitOptions{IO: io, Name: "triage-bot", Project: "support", Dir: dir,
		LlmProviders: []string{"openai-main"}, McpProxies: []string{"github-mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil || len(docs) != 1 || docs[0].Project != "support" {
		t.Fatalf("docs = %+v, err = %v", docs, err)
	}
}

func TestRunInit_NoProjectIsValidationError(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "bot")
	err := runInit(&InitOptions{IO: io, Name: "bot", Dir: dir})
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation {
		t.Fatalf("err = %v, want Validation", err)
	}
	if _, serr := apply.Read([]string{dir}); serr == nil {
		t.Error("nothing may be written")
	}
}
