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
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

type fakeHandler struct {
	kind     string
	plan     map[string]Change
	failOn   map[string]error
	key      *KeyOut
	settle   func(name string, call int) (Settled, error)
	settleCx func(ctx context.Context, name string) (Settled, error)
	applied  *[]string
	deleted  *[]string
	settles  map[string]int
	delAct   Action
	planErrs map[string]error
	delErrs  map[string]error
}

func (f *fakeHandler) Kind() string { return f.kind }
func (f *fakeHandler) Plan(_ context.Context, d Doc, _ bool) (Change, error) {
	if err := f.planErrs[d.Name]; err != nil {
		return Change{}, err
	}
	if c, ok := f.plan[d.Name]; ok {
		return c, nil
	}
	return Change{Action: Created}, nil
}
func (f *fakeHandler) Apply(_ context.Context, d Doc, _ Change) (Result, error) {
	*f.applied = append(*f.applied, d.Name)
	if err := f.failOn[d.Name]; err != nil {
		return Result{}, err
	}
	return Result{Key: f.key}, nil
}
func (f *fakeHandler) Delete(_ context.Context, d Doc, dryRun bool) (Action, error) {
	*f.deleted = append(*f.deleted, d.Kind+"/"+d.Name)
	if err := f.delErrs[d.Name]; err != nil {
		return "", err
	}
	if dryRun {
		return Deleted, nil
	}
	if f.delAct != "" {
		return f.delAct, nil
	}
	return Deleted, nil
}
func (f *fakeHandler) Settle(ctx context.Context, d Doc) (Settled, error) {
	if f.settles == nil {
		f.settles = map[string]int{}
	}
	f.settles[d.Name]++
	if f.settleCx != nil {
		return f.settleCx(ctx, d.Name)
	}
	if f.settle == nil {
		return Settled{Done: true}, nil
	}
	return f.settle(d.Name, f.settles[d.Name])
}

func newFake(kind string, applied *[]string) *fakeHandler {
	var del []string
	return &fakeHandler{kind: kind, applied: applied, deleted: &del}
}

func docs(kind string, names ...string) []Doc {
	var out []Doc
	for _, n := range names {
		out = append(out, Doc{Kind: kind, Name: n, Project: "p"})
	}
	return out
}

func TestApplyStopsAtFirstFailure(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.failOn = map[string]error{"b": errors.New("boom")}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b", "c"), Registry{KindLlmProvider: h}, Options{})
	if len(rep.Rows) != 2 || rep.Rows[0].Action != Created || rep.Rows[1].Action != Failed {
		t.Fatalf("rows %+v", rep.Rows)
	}
	if rep.Rows[1].Detail != "boom" || rep.Rows[1].Err == nil {
		t.Fatalf("row %+v", rep.Rows[1])
	}
	if strings.Join(applied, ",") != "a,b" || !rep.Failed() {
		t.Fatalf("applied %v", applied)
	}
}

func TestApplyContinueOnError(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.failOn = map[string]error{"b": errors.New("boom")}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b", "c"), Registry{KindLlmProvider: h}, Options{ContinueOnError: true})
	if len(rep.Rows) != 3 || rep.Rows[2].Action != Created || !rep.Failed() {
		t.Fatalf("rows %+v", rep.Rows)
	}
}

func TestApplyStopsOnFeatureUnavailable(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.failOn = map[string]error{"a": clierr.New(clierr.FeatureUnavailable, "not implemented")}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b"), Registry{KindLlmProvider: h}, Options{ContinueOnError: true})
	if len(rep.Rows) != 1 || rep.Rows[0].Action != Failed || rep.Rows[0].Detail != "AI Gateway is disabled" {
		t.Fatalf("rows %+v", rep.Rows)
	}
}

func TestApplyDryRunWritesNothing(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.plan = map[string]Change{
		"a": {Action: Created},
		"b": {Action: Updated, Fields: []string{"spec.x", "spec.y"}},
		"c": {Action: Unchanged},
	}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b", "c"), Registry{KindLlmProvider: h}, Options{DryRun: true})
	if len(applied) != 0 {
		t.Fatalf("applied %v", applied)
	}
	got := []Action{rep.Rows[0].Action, rep.Rows[1].Action, rep.Rows[2].Action}
	want := []Action{Created, Updated, Unchanged}
	if !rep.DryRun {
		t.Fatal("report not marked dry run")
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("actions %v", got)
		}
	}
	if rep.Rows[1].Detail != "spec.x, spec.y" {
		t.Fatalf("detail %q", rep.Rows[1].Detail)
	}
}

func TestApplyCollectsKeysAndSkipsUnchanged(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.key = &KeyOut{Kind: KindLlmProvider, Name: "a", Value: "k"}
	h.plan = map[string]Change{"b": {Action: Unchanged}}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b"), Registry{KindLlmProvider: h}, Options{})
	if len(rep.Keys) != 1 || rep.Keys[0].Value != "k" || strings.Join(applied, ",") != "a" {
		t.Fatalf("keys %v applied %v", rep.Keys, applied)
	}
}

func TestApplyWaitPollsUntilSettled(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(_ string, call int) (Settled, error) {
		if call < 3 {
			return Settled{}, nil
		}
		return Settled{Done: true, Detail: "deployed"}, nil
	}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: time.Second})
	if rep.Rows[0].Action != Created || rep.Rows[0].Detail != "deployed" || h.settles["a"] != 3 {
		t.Fatalf("row %+v settles %v", rep.Rows[0], h.settles)
	}
}

func TestApplyWaitFailedSettle(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(string, int) (Settled, error) { return Settled{Done: true, Failed: true, Detail: "bad"}, nil }
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: time.Second})
	if rep.Rows[0].Action != Failed || rep.Rows[0].Detail != "bad" || !rep.Failed() {
		t.Fatalf("row %+v", rep.Rows[0])
	}
}

func TestApplyWaitTimeout(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(string, int) (Settled, error) { return Settled{}, nil }
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: 5 * time.Millisecond})
	if rep.Rows[0].Action != Failed || !strings.Contains(rep.Rows[0].Detail, "timed out") {
		t.Fatalf("row %+v", rep.Rows[0])
	}
}

func TestDeleteReverseOrder(t *testing.T) {
	var applied, deleted []string
	agent := newFake(KindAgent, &applied)
	agent.deleted = &deleted
	cfg := newFake(KindAgentModelConfig, &applied)
	cfg.deleted = &deleted
	ds := []Doc{{Kind: KindAgentModelConfig, Name: "c", Owner: "x"}, {Kind: KindAgent, Name: "x"}}
	rep := Delete(context.Background(), ds, Registry{KindAgent: agent, KindAgentModelConfig: cfg}, Options{})
	if strings.Join(deleted, ",") != "AgentModelConfig/c,Agent/x" {
		t.Fatalf("deleted %v", deleted)
	}
	if rep.Rows[0].Action != Deleted || rep.Failed() {
		t.Fatalf("rows %+v", rep.Rows)
	}
}

func TestApplySettleErrorUsesFailRowMapping(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(string, int) (Settled, error) {
		return Settled{}, clierr.New(clierr.FeatureUnavailable, "501")
	}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: time.Second})
	if rep.Rows[0].Action != Failed || rep.Rows[0].Detail != "AI Gateway is disabled" || rep.Rows[0].Err == nil {
		t.Fatalf("row %+v", rep.Rows[0])
	}
}

func TestApplySettlePlainErrorKeepsMessage(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(string, int) (Settled, error) { return Settled{}, errors.New("poll broke") }
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: time.Second})
	if rep.Rows[0].Action != Failed || rep.Rows[0].Detail != "poll broke" {
		t.Fatalf("row %+v", rep.Rows[0])
	}
}

func TestApplyMissingHandlerFailsRow(t *testing.T) {
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{}, Options{})
	if len(rep.Rows) != 1 || rep.Rows[0].Action != Failed || !strings.Contains(rep.Rows[0].Detail, "no handler for kind LlmProvider") {
		t.Fatalf("rows %+v", rep.Rows)
	}
	rep = Delete(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: nil}, Options{})
	if len(rep.Rows) != 1 || rep.Rows[0].Action != Failed {
		t.Fatalf("delete rows %+v", rep.Rows)
	}
}

func TestApplyPlanErrorFailsRow(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.planErrs = map[string]error{"a": errors.New("cannot read")}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b"), Registry{KindLlmProvider: h}, Options{})
	if len(rep.Rows) != 1 || rep.Rows[0].Detail != "cannot read" || len(applied) != 0 {
		t.Fatalf("rows %+v applied %v", rep.Rows, applied)
	}
}

func TestDeleteStopsAtErrorUnlessContinue(t *testing.T) {
	var applied, deleted []string
	h := newFake(KindLlmProvider, &applied)
	h.deleted = &deleted
	h.delErrs = map[string]error{"b": errors.New("in use")}
	ds := docs(KindLlmProvider, "a", "b", "c") // deleted c, b, a
	rep := Delete(context.Background(), ds, Registry{KindLlmProvider: h}, Options{})
	if len(rep.Rows) != 2 || rep.Rows[1].Action != Failed || !rep.Failed() {
		t.Fatalf("rows %+v", rep.Rows)
	}
	deleted = nil
	rep = Delete(context.Background(), ds, Registry{KindLlmProvider: h}, Options{ContinueOnError: true})
	if len(rep.Rows) != 3 || rep.Rows[1].Action != Failed || rep.Rows[2].Action != Deleted {
		t.Fatalf("continue rows %+v", rep.Rows)
	}
}

func TestDeleteStopsOnFeatureUnavailableEvenWithContinue(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.delErrs = map[string]error{"b": clierr.New(clierr.FeatureUnavailable, "501")}
	rep := Delete(context.Background(), docs(KindLlmProvider, "a", "b", "c"), Registry{KindLlmProvider: h}, Options{ContinueOnError: true})
	if len(rep.Rows) != 2 || rep.Rows[1].Detail != "AI Gateway is disabled" {
		t.Fatalf("rows %+v", rep.Rows)
	}
}

func TestEngineScrubsResolvedSecrets(t *testing.T) {
	const secret = "sk-live-0123456789"
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	ce := clierr.New("BAD", "rejected "+secret)
	reason := "because " + secret
	ce.Reason = &reason
	ce.AdditionalData = map[string]any{"echo": secret, "n": 1}
	h.failOn = map[string]error{"a": ce, "b": errors.New("plain " + secret)}
	ds := docs(KindLlmProvider, "a", "b")
	ds[0].Secrets = []string{secret}
	rep := Apply(context.Background(), ds, Registry{KindLlmProvider: h}, Options{ContinueOnError: true})
	for _, r := range rep.Rows {
		if strings.Contains(r.Detail, secret) || strings.Contains(r.Err.Error(), secret) {
			t.Fatalf("leaked in %+v", r)
		}
	}
	var got clierr.CLIError
	if !errors.As(rep.Rows[0].Err, &got) || got.Code != "BAD" || strings.Contains(*got.Reason, secret) || got.AdditionalData["echo"] != "***" || got.AdditionalData["n"] != 1 {
		t.Fatalf("clierr not preserved: %+v", got)
	}
	if rep.Rows[0].Detail != "rejected ***: because ***" || rep.Rows[1].Detail != "plain ***" {
		t.Fatalf("details %q %q", rep.Rows[0].Detail, rep.Rows[1].Detail)
	}
}

func TestResolveRecordsSecretsAndSkipsShortValues(t *testing.T) {
	docs := []Doc{{Body: map[string]any{"a": "${env:CHOREO_AM_LONG}", "b": "${env:CHOREO_AM_SHORT}"}}}
	err := Resolve(docs, ResolveOptions{Env: envOf(map[string]string{"CHOREO_AM_LONG": "long-secret-value", "CHOREO_AM_SHORT": "yes"})})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs[0].Secrets) != 1 || docs[0].Secrets[0] != "long-secret-value" {
		t.Fatalf("secrets = %v", docs[0].Secrets)
	}
}

func TestRedactReplacesLongestSecretFirst(t *testing.T) {
	// "abcdef" is a substring of "abcdefghij"; replacing it first would leave
	// "***ghij" visible.
	secrets := []string{"abcdef", "abcdefghij"}
	got := redact(errors.New("echo abcdefghij end"), secrets)
	if got.Error() != "echo *** end" {
		t.Fatalf("got %q", got.Error())
	}
	if secrets[0] != "abcdef" {
		t.Fatalf("redact reordered the caller's slice: %v", secrets)
	}
}

func TestApplyWaitFailedSettleScrubsSecrets(t *testing.T) {
	const secret = "sk-live-0123456789"
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(string, int) (Settled, error) {
		return Settled{Done: true, Failed: true, Detail: "gateway rejected key " + secret}, nil
	}
	ds := docs(KindLlmProvider, "a")
	ds[0].Secrets = []string{secret}
	rep := Apply(context.Background(), ds, Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: time.Second})
	r := rep.Rows[0]
	if r.Action != Failed || r.Detail != "gateway rejected key ***" {
		t.Fatalf("row %+v", r)
	}
}

func totalSettles(h *fakeHandler) int {
	n := 0
	for _, c := range h.settles {
		n += c
	}
	return n
}

func TestApplyWriteStopOnDisabledGatewaySkipsWait(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.failOn = map[string]error{"b": clierr.New(clierr.FeatureUnavailable, "501")}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b", "c"), Registry{KindLlmProvider: h},
		Options{Wait: true, ContinueOnError: true, Poll: time.Millisecond, WaitTimeout: time.Second})
	if n := totalSettles(h); n != 0 {
		t.Fatalf("polled %d times after a disabled gateway", n)
	}
	if len(rep.Rows) != 2 || rep.Rows[0].Action != Created || rep.Rows[1].Action != Failed {
		t.Fatalf("rows %+v", rep.Rows)
	}
}

func TestApplySettleStopOnDisabledGatewayStopsPolling(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(string, int) (Settled, error) {
		return Settled{}, clierr.New(clierr.FeatureUnavailable, "501")
	}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b", "c"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: time.Second})
	if n := totalSettles(h); n != 1 {
		t.Fatalf("polled %d times, want 1", n)
	}
	failed := 0
	for _, r := range rep.Rows {
		if r.Action == Failed {
			failed++
			if r.Detail != gatewayDisabled {
				t.Fatalf("row %+v", r)
			}
		} else if r.Action != Created {
			t.Fatalf("row %+v", r)
		}
	}
	if failed != 1 || len(rep.Rows) != 3 {
		t.Fatalf("rows %+v", rep.Rows)
	}
}

func TestApplyWaitPassesDeadlineToSettle(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settleCx = func(ctx context.Context, _ string) (Settled, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("Settle got no deadline")
		}
		select {
		case <-ctx.Done():
			return Settled{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
			return Settled{}, nil
		}
	}
	start := time.Now()
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: 20 * time.Millisecond})
	if time.Since(start) > 400*time.Millisecond {
		t.Fatalf("wait overran its timeout")
	}
	if rep.Rows[0].Action != Failed || !strings.Contains(rep.Rows[0].Detail, "timed out") {
		t.Fatalf("row %+v", rep.Rows[0])
	}
}

func TestApplyWaitChecksDeadlineBetweenSettles(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settleCx = func(context.Context, string) (Settled, error) {
		time.Sleep(30 * time.Millisecond)
		return Settled{}, nil
	}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a", "b"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: 10 * time.Millisecond})
	if n := totalSettles(h); n != 1 {
		t.Fatalf("polled %d times after the deadline, want 1", n)
	}
	for _, r := range rep.Rows {
		if r.Action != Failed || !strings.Contains(r.Detail, "timed out") {
			t.Fatalf("row %+v", r)
		}
	}
}

func TestApplyWaitKeepsSettleDoneAtDeadline(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settleCx = func(context.Context, string) (Settled, error) {
		time.Sleep(20 * time.Millisecond)
		return Settled{Done: true, Detail: "deployed"}, nil
	}
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: 5 * time.Millisecond})
	if rep.Rows[0].Action != Created || rep.Rows[0].Detail != "deployed" {
		t.Fatalf("row %+v", rep.Rows[0])
	}
}

func TestApplyWaitTimeoutKeepsWhatItWaitedFor(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	h.settle = func(string, int) (Settled, error) { return Settled{Detail: "proxy \"p\" not found yet"}, nil }
	rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h},
		Options{Wait: true, Poll: time.Millisecond, WaitTimeout: 5 * time.Millisecond})
	if rep.Rows[0].Action != Failed || rep.Rows[0].Detail != "timed out waiting to settle: proxy \"p\" not found yet" {
		t.Fatalf("row %+v", rep.Rows[0])
	}
}

func TestFailRowShowsServerReason(t *testing.T) {
	var applied []string
	h := newFake(KindLlmProvider, &applied)
	reason := `invalid URL: endpoint "main": host could not be resolved: secret-host-value`
	ce := clierr.New("BAD_REQUEST", "Bad request")
	ce.Reason = &reason
	h.failOn = map[string]error{"a": ce}
	ds := docs(KindLlmProvider, "a")
	ds[0].Secrets = []string{"secret-host-value"}
	rep := Apply(context.Background(), ds, Registry{KindLlmProvider: h}, Options{})
	want := `Bad request: invalid URL: endpoint "main": host could not be resolved: ***`
	if rep.Rows[0].Detail != want {
		t.Fatalf("detail = %q", rep.Rows[0].Detail)
	}
	same := clierr.New("X", "boom")
	r2 := "boom"
	same.Reason = &r2
	h.failOn = map[string]error{"a": same}
	if rep := Apply(context.Background(), docs(KindLlmProvider, "a"), Registry{KindLlmProvider: h}, Options{}); rep.Rows[0].Detail != "boom" {
		t.Fatalf("a reason equal to the message is not repeated: %q", rep.Rows[0].Detail)
	}
}

func TestNoteAppendedToEveryRow(t *testing.T) {
	var applied []string
	h := newFake(KindAgent, &applied)
	h.plan = map[string]Change{
		"same": {Action: Unchanged},
		"diff": {Action: Updated, Fields: []string{"spec.description"}},
	}
	in := docs(KindAgent, "diff", "new", "same")
	for i := range in {
		in[i].Note = "n"
	}
	for _, dry := range []bool{false, true} {
		rep := Apply(context.Background(), in, Registry{KindAgent: h}, Options{DryRun: dry})
		want := map[string]string{"diff": "spec.description; n", "new": "n", "same": "n"}
		for _, r := range rep.Rows {
			if r.Detail != want[r.Name] {
				t.Errorf("dry=%v %s detail = %q, want %q", dry, r.Name, r.Detail, want[r.Name])
			}
		}
	}
	rep := Delete(context.Background(), in, Registry{KindAgent: h}, Options{})
	for _, r := range rep.Rows {
		if r.Detail != "n" {
			t.Errorf("delete %s detail = %q", r.Name, r.Detail)
		}
	}
}

// A secret the server redacts cannot be compared, so an unchanged row that
// carries one says how to send it anyway.
func TestUnchangedRowWithSecretHintsResend(t *testing.T) {
	var applied []string
	h := newFake(KindMcpServer, &applied)
	h.plan = map[string]Change{"s": {Action: Unchanged}, "plain": {Action: Unchanged}, "u": {Action: Updated, Fields: []string{"spec.x"}}}
	secretBody := func() map[string]any {
		return map[string]any{"spec": map[string]any{"upstream": map[string]any{"auth": map[string]any{"value": "Bearer k"}}}}
	}
	in := []Doc{
		{Kind: KindMcpServer, Name: "s", Body: secretBody()},
		{Kind: KindMcpServer, Name: "plain", Body: map[string]any{"spec": map[string]any{}}},
		{Kind: KindMcpServer, Name: "u", Body: secretBody()},
	}
	for _, dry := range []bool{false, true} {
		rep := Apply(context.Background(), in, Registry{KindMcpServer: h}, Options{DryRun: dry})
		want := map[string]string{"s": SecretNotCompared, "plain": "", "u": "spec.x"}
		for _, r := range rep.Rows {
			if r.Detail != want[r.Name] {
				t.Errorf("dry=%v %s detail = %q, want %q", dry, r.Name, r.Detail, want[r.Name])
			}
		}
	}
	rep := Apply(context.Background(), in[:1], Registry{KindMcpServer: h}, Options{Resend: true, DryRun: true})
	if rep.Rows[0].Detail != "" {
		t.Errorf("resend detail = %q", rep.Rows[0].Detail)
	}
	in[0].Note = "n"
	rep = Apply(context.Background(), in[:1], Registry{KindMcpServer: h}, Options{})
	if rep.Rows[0].Detail != SecretNotCompared+"; n" {
		t.Errorf("with note detail = %q", rep.Rows[0].Detail)
	}
}

// setStub is a config Set handler whose plan, result and errors the test
// chooses. An Apply without a result set deletes what the plan listed.
type setStub struct {
	kind     string
	change   Change
	planErr  error
	result   *Result
	applyErr error
}

func (s *setStub) Kind() string { return s.kind }
func (s *setStub) Plan(context.Context, Doc, bool) (Change, error) {
	return s.change, s.planErr
}
func (s *setStub) Apply(_ context.Context, _ Doc, c Change) (Result, error) {
	if s.result != nil {
		return *s.result, s.applyErr
	}
	return Result{Removed: c.Fields}, s.applyErr
}
func (s *setStub) Delete(context.Context, Doc, bool) (Action, error) { return Kept, nil }
func (s *setStub) Settle(context.Context, Doc) (Settled, error)      { return Settled{Done: true}, nil }

func setDoc(kind string) Doc {
	return Doc{Kind: kind, Name: "bot", Owner: "bot", Project: "p"}
}

func rowsText(rows []Row) string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%s %s %s %s|%s\n", r.Kind, r.Name, r.Project, r.Action, r.Detail)
	}
	return b.String()
}

func TestConfigSetRowHiddenWhenNothingRemoved(t *testing.T) {
	for _, kind := range []string{KindAgentMcpConfigSet, KindAgentModelConfigSet} {
		reg := Registry{kind: &setStub{kind: kind, change: Change{Action: Unchanged}}}
		if rep := Apply(context.Background(), []Doc{setDoc(kind)}, reg, Options{}); len(rep.Rows) != 0 {
			t.Errorf("apply %s rows = %q, want none", kind, rowsText(rep.Rows))
		}
		if rep := Delete(context.Background(), []Doc{setDoc(kind)}, reg, Options{}); len(rep.Rows) != 0 {
			t.Errorf("delete %s rows = %q, want none", kind, rowsText(rep.Rows))
		}
	}
}

func TestConfigSetRowBecomesDeletedConfigRows(t *testing.T) {
	cases := []struct {
		kind, item string
		dryRun     bool
		want       Action
	}{
		{KindAgentMcpConfigSet, KindAgentMcpConfig, false, Deleted},
		{KindAgentMcpConfigSet, KindAgentMcpConfig, true, Deleted},
		{KindAgentModelConfigSet, KindAgentModelConfig, false, Deleted},
	}
	for _, c := range cases {
		reg := Registry{c.kind: &setStub{kind: c.kind, change: Change{Action: Updated, Fields: []string{"github-mcp", "old"}}}}
		rep := Apply(context.Background(), []Doc{setDoc(c.kind)}, reg, Options{DryRun: c.dryRun})
		want := fmt.Sprintf("%[1]s github-mcp p %[2]s|\n%[1]s old p %[2]s|\n", c.item, c.want)
		if got := rowsText(rep.Rows); got != want {
			t.Errorf("%s dry=%v rows =\n%s\nwant\n%s", c.kind, c.dryRun, got, want)
		}
		if rep.Rows[0].Owner != "bot" {
			t.Errorf("owner = %q", rep.Rows[0].Owner)
		}
	}
}

func TestConfigSetFailureShownOnAgent(t *testing.T) {
	reg := Registry{KindAgentMcpConfigSet: &setStub{kind: KindAgentMcpConfigSet, planErr: errors.New("list failed")}}
	rep := Apply(context.Background(), []Doc{setDoc(KindAgentMcpConfigSet)}, reg, Options{})
	want := "Agent bot p failed|removing MCP configs not in the file: list failed\n"
	if got := rowsText(rep.Rows); got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	if !rep.Failed() || rep.Rows[0].Err == nil {
		t.Fatal("the failure must still fail the run")
	}
}

func TestConfigSetRealRunReportsWhatApplyDeleted(t *testing.T) {
	// The plan saw "a"; by Apply time another client removed it and added
	// "b", which Apply deleted. The row must name "b".
	reg := Registry{KindAgentMcpConfigSet: &setStub{kind: KindAgentMcpConfigSet,
		change: Change{Action: Updated, Fields: []string{"a"}}, result: &Result{Removed: []string{"b"}}}}
	rep := Apply(context.Background(), []Doc{setDoc(KindAgentMcpConfigSet)}, reg, Options{})
	if got, want := rowsText(rep.Rows), "AgentMcpConfig b p deleted|\n"; got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}

func TestConfigSetApplyFailureShowsWhatWasDeleted(t *testing.T) {
	reg := Registry{KindAgentMcpConfigSet: &setStub{kind: KindAgentMcpConfigSet,
		change: Change{Action: Updated, Fields: []string{"a", "b"}}, result: &Result{Removed: []string{"a"}}, applyErr: errors.New("boom")}}
	rep := Apply(context.Background(), []Doc{setDoc(KindAgentMcpConfigSet)}, reg, Options{})
	want := "AgentMcpConfig a p deleted|\nAgent bot p failed|removing MCP configs not in the file: boom\n"
	if got := rowsText(rep.Rows); got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}
