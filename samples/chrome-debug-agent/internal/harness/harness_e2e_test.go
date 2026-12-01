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

package harness

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/executor"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/ledger"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/llm"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/policy"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/session"
)

// scripted is a fake model that plays a fixed investigation.
type scripted struct {
	t     *testing.T
	step  int
	seen  []string // tool results, in order
	calls func(step int, lastTool string) []llm.ToolCall
}

func (m *scripted) Chat(_ context.Context, msgs []llm.Message, tools []llm.Tool) (llm.Message, llm.Usage, error) {
	// Collect every tool result since the model's previous message.
	first := len(msgs)
	for first > 0 && msgs[first-1].Role == "tool" {
		first--
	}
	last := ""
	for _, msg := range msgs[first:] {
		m.seen = append(m.seen, msg.Content)
		last = msg.Content
	}
	if tools == nil {
		return llm.Message{Role: "assistant", Content: "final report"}, llm.Usage{}, nil
	}
	tc := m.calls(m.step, last)
	m.step++
	if tc == nil {
		return llm.Message{Role: "assistant", Content: "done"}, llm.Usage{}, nil
	}
	return llm.Message{Role: "assistant", ToolCalls: tc}, llm.Usage{}, nil
}

func call(id, name string, args map[string]any) llm.ToolCall {
	b, _ := json.Marshal(args)
	return llm.ToolCall{ID: id, Type: "function", Function: llm.FunctionCall{Name: name, Arguments: string(b)}}
}

// TestE2E runs the harness against a real chrome-devtools-mcp and Chrome.
// It needs network access to example.com. Enable with CHROME_E2E=1; set
// MCP_COMMAND to override the default "npx -y chrome-devtools-mcp@1.13.0".
func TestE2E(t *testing.T) {
	if os.Getenv("CHROME_E2E") != "1" {
		t.Skip("set CHROME_E2E=1 to run against a real Chrome")
	}
	cmd := strings.Fields(os.Getenv("MCP_COMMAND"))
	if len(cmd) == 0 {
		cmd = []string{"npx", "-y", "chrome-devtools-mcp@1.13.0"}
	}
	dir := t.TempDir()
	led, err := ledger.Open(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer led.Close()

	linkRe := regexp.MustCompile(`uid=(\S+) link "Learn more"`)
	textRe := regexp.MustCompile(`uid=(\S+) "This domain`)
	var linkUID, textUID string
	model := &scripted{t: t, calls: func(step int, last string) []llm.ToolCall {
		switch step {
		case 0:
			return []llm.ToolCall{call("c0", "navigate", map[string]any{"url": "https://example.com/", "intent": "open the page"})}
		case 1:
			return []llm.ToolCall{call("c1", "take_snapshot", map[string]any{"intent": "see the elements"})}
		case 2:
			if m := linkRe.FindStringSubmatch(last); m != nil {
				linkUID = m[1]
			}
			if m := textRe.FindStringSubmatch(last); m != nil {
				textUID = m[1]
			}
			return []llm.ToolCall{
				// Leads to iana.org, which is not allowed: must be denied.
				call("c2", "click", map[string]any{"uid": linkUID, "intent": "follow the docs link"}),
				// Plain text on the allowed page: low risk, allowed in guarded mode.
				call("c3", "click", map[string]any{"uid": textUID, "intent": "focus the intro text"}),
				// Navigation to the metadata address: hard denial.
				call("c4", "navigate", map[string]any{"url": "http://169.254.169.254/latest/meta-data/", "intent": "check metadata"}),
				// No intent: denied.
				call("c5", "list_console_messages", map[string]any{}),
				// Not a tool the model has: denied.
				call("c6", "evaluate_script", map[string]any{"function": "() => 1", "intent": "run js"}),
			}
		case 3:
			return []llm.ToolCall{call("c7", "list_console_messages", map[string]any{"intent": "look for errors"})}
		}
		return nil
	}}

	h := New(Config{
		MaxSteps: 10, MaxClicks: 5, MaxHighRisk: 2, MaxToolOutputChars: 8000,
		MaxWallTime: 3 * time.Minute, MaxHistory: 60, EvidenceDir: filepath.Join(dir, "evidence"),
		Env: "test", Browser: executor.Options{Command: cmd, FilesystemRoot: filepath.Join(dir, "evidence"),
			ToolTimeout: 60 * time.Second},
	}, model, &policy.Engine{Allowed: []string{"example.com"}, Resolver: policy.DefaultResolver}, led,
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err := os.MkdirAll(filepath.Join(dir, "evidence"), 0o700); err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(1, time.Minute, nil)
	defer mgr.CloseAll()
	s, _ := mgr.Create("alice", policy.ModeGuarded)

	reply, err := h.Turn(context.Background(), s, "Why is example.com broken?")
	if err != nil {
		t.Fatal(err)
	}
	if reply != "done" {
		t.Fatalf("reply = %q", reply)
	}
	if linkUID == "" || textUID == "" {
		t.Fatalf("snapshot did not contain the expected elements; results: %v", model.seen)
	}

	want := []string{
		"tool_result", // navigate ok
		"tool_result", // snapshot ok
		"DENIED by policy (rule deny-offsite-click:deny-domain-not-allowed)",
		"tool_result", // text click ok
		"DENIED by policy (rule hard-private-ip)",
		"DENIED by policy (rule hard-missing-intent)",
		"DENIED by policy (rule hard-unknown-tool)",
		"tool_result", // console
	}
	if len(model.seen) != len(want) {
		t.Fatalf("got %d tool results, want %d: %v", len(model.seen), len(want), model.seen)
	}
	for i, w := range want {
		if !strings.Contains(model.seen[i], w) {
			t.Errorf("result %d: want %q, got %.300q", i, w, model.seen[i])
		}
	}
	if !strings.Contains(model.seen[1], `trust="untrusted"`) {
		t.Error("page output must be marked untrusted")
	}

	if err := ledger.Verify(filepath.Join(dir, "ledger.jsonl")); err != nil {
		t.Fatalf("ledger chain: %v", err)
	}
	recs, _ := led.Session(s.ID)
	var decided, completed, withEvidence int
	for _, r := range recs {
		switch r.Phase {
		case ledger.Decided:
			decided++
		case ledger.Completed:
			completed++
			if len(r.Evidence) == 2 {
				withEvidence++
			}
		}
	}
	// 8 proposals, all decided; 4 allowed ones completed; navigate and the
	// text click captured before/after screenshots.
	if decided != 8 || completed != 4 || withEvidence != 2 {
		t.Fatalf("decided=%d completed=%d withEvidence=%d; records: %+v", decided, completed, withEvidence, recs)
	}
	if s.Clicks != 1 {
		t.Fatalf("clicks = %d, want 1 (the denied click must not count)", s.Clicks)
	}
}
