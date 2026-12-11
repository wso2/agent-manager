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
		return WouldDelete, nil
	}
	if f.delAct != "" {
		return f.delAct, nil
	}
	return Deleted, nil
}
func (f *fakeHandler) Settle(_ context.Context, d Doc) (Settled, error) {
	if f.settles == nil {
		f.settles = map[string]int{}
	}
	f.settles[d.Name]++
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
	want := []Action{WouldCreate, WouldUpdate, Unchanged}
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
	if rep.Rows[0].Detail != "rejected ***" || rep.Rows[1].Detail != "plain ***" {
		t.Fatalf("details %q %q", rep.Rows[0].Detail, rep.Rows[1].Detail)
	}
}

func TestResolveRecordsSecretsAndSkipsShortValues(t *testing.T) {
	docs := []Doc{{Body: map[string]any{"a": "${env:CHOREO_AM_LONG}", "b": "${env:CHOREO_AM_SHORT}"}}}
	err := Resolve(docs, ResolveOptions{Env: envOf(map[string]string{"CHOREO_AM_LONG": "long-secret-value", "CHOREO_AM_SHORT": "true"})})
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
