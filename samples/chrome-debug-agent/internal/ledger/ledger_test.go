// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package ledger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChainAndTamper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"a", "b", "a", "b", "a"} {
		if _, err := l.Append(Record{SessionID: s, Phase: SessionEvent}); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
	if err := Verify(path); err != nil {
		t.Fatalf("fresh ledger should verify: %v", err)
	}

	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")

	// Editing a record breaks its hash.
	edited := strings.Replace(lines[2], `"phase":"SESSION"`, `"phase":"COMPLETED"`, 1)
	write(t, path, append(append([]string{}, lines[:2]...), append([]string{edited}, lines[3:]...)...))
	if err := Verify(path); err == nil || !strings.Contains(err.Error(), "edited") {
		t.Fatalf("edit not detected: %v", err)
	}

	// Removing a record breaks the session chain.
	write(t, path, append(append([]string{}, lines[:2]...), lines[3:]...))
	if err := Verify(path); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("deletion not detected: %v", err)
	}
}

func TestOutcomeUnknownOnRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	l, _ := Open(path)
	l.Append(Record{SessionID: "s", ActionID: "a1", Phase: Decided, Decision: "allow", Tool: "click"})
	l.Append(Record{SessionID: "s", ActionID: "a2", Phase: Decided, Decision: "allow", Tool: "click"})
	l.Append(Record{SessionID: "s", ActionID: "a2", Phase: Completed})
	l.Append(Record{SessionID: "s", ActionID: "a3", Phase: Decided, Decision: "deny", Tool: "click"})
	l.Close()

	l2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l2.Close()
	recs, _ := readAll(path)
	last := recs[len(recs)-1]
	if last.Phase != OutcomeUnknown || last.ActionID != "a1" {
		t.Fatalf("want OUTCOME_UNKNOWN for a1, got %+v", last)
	}
	if len(recs) != 5 {
		t.Fatalf("only a1 was unfinished, got %d records", len(recs))
	}
	if err := Verify(path); err != nil {
		t.Fatalf("chain must survive restart: %v", err)
	}
}

func TestRedactURL(t *testing.T) {
	got, sum := RedactURL("https://user:pw@app.example.com/reset?token=secret&email=a@b.c#frag")
	if got != "https://app.example.com/reset" || len(sum) != 64 {
		t.Fatalf("got %q %q", got, sum)
	}
}

func write(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
