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
	"path/filepath"
	"strings"
	"testing"
)

func td(parts ...string) string {
	return filepath.Join(append([]string{"testdata", "read"}, parts...)...)
}

func mustRead(t *testing.T, p string) []Doc {
	t.Helper()
	docs, err := Read([]string{p})
	if err != nil {
		t.Fatalf("Read(%s): %v", p, err)
	}
	return docs
}

func wantErr(t *testing.T, p string, substrs ...string) {
	t.Helper()
	_, err := Read([]string{p})
	if err == nil {
		t.Fatalf("Read(%s): expected error", p)
	}
	for _, s := range substrs {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not mention %q", err, s)
		}
	}
}

func TestReadSkipsOtherAPIVersions(t *testing.T) {
	docs := mustRead(t, td("skips"))
	if len(docs) != 1 || docs[0].Kind != KindLlmProvider || docs[0].Name != "openai-main" {
		t.Fatalf("got %+v", docs)
	}
}

func TestReadMultiDocFile(t *testing.T) {
	docs := mustRead(t, td("multi", "agent.yaml"))
	if len(docs) != 3 {
		t.Fatalf("got %d docs", len(docs))
	}
	kinds := []string{KindAgent, KindAgentModelConfig, KindAgentA2A}
	for i, d := range docs {
		if d.Index != i || d.Kind != kinds[i] {
			t.Errorf("doc %d: got index %d kind %s", i, d.Index, d.Kind)
		}
	}
}

func TestReadInheritsFromAgentInFile(t *testing.T) {
	docs := mustRead(t, td("inherit"))
	if len(docs) != 2 {
		t.Fatalf("got %d docs", len(docs))
	}
	if docs[1].Owner != "triage-bot" || docs[1].Project != "support" {
		t.Errorf("got owner %q project %q", docs[1].Owner, docs[1].Project)
	}
}

func TestReadOwnAnnotationConflicts(t *testing.T) {
	wantErr(t, td("conflict"), "agent.yaml", "other-bot")
}

func TestReadAgentOwnedWithoutAgent(t *testing.T) {
	wantErr(t, td("noagent"), "model.yaml")
}

func TestReadScopeOwnerIsFolderProxy(t *testing.T) {
	scopes := 0
	for _, d := range mustRead(t, td("scope")) {
		if d.Kind == KindMcpProxyScope {
			scopes++
			if d.Owner != "github-mcp" {
				t.Errorf("scope %s owner %q", d.Name, d.Owner)
			}
		}
	}
	if scopes != 2 {
		t.Errorf("got %d scopes", scopes)
	}
}

func TestReadWalksDirectoriesRecursively(t *testing.T) {
	docs := mustRead(t, td("tree"))
	if len(docs) != 2 || docs[0].Name != "openai-main" || docs[1].Name != "triage-bot" {
		t.Fatalf("got %+v", docs)
	}
}

func TestReadSecondAgentIsAnErrorInAnyOrder(t *testing.T) {
	wantErr(t, td("twoagents-a"), "agent.yaml", "Agent")
	wantErr(t, td("twoagents-b"), "agent.yaml", "Agent")
}
