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

package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
)

// fakeIssuer is the observability module's span key capability.
type fakeIssuer struct {
	err   error
	block bool // wait for the caller's deadline, as a data plane that never answers
	got   []spankeyv1.AgentKeyRequest
	wait  time.Duration
}

func (f *fakeIssuer) AgentKey(ctx context.Context, req spankeyv1.AgentKeyRequest) (spankeyv1.Key, error) {
	f.got = append(f.got, req)
	if dl, ok := ctx.Deadline(); ok {
		f.wait = time.Until(dl)
	}
	if f.block {
		<-ctx.Done()
		return spankeyv1.Key{}, spankeyv1.ErrNoAnswer
	}
	if f.err != nil {
		return spankeyv1.Key{}, f.err
	}
	return spankeyv1.Key{
		Token:     "signed-by-the-plane",
		IssuedAt:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ExpiresAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
	}, nil
}

// withIssuer turns the observability module on with issuer as its span keys.
func withIssuer(t *testing.T, issuer spankeyv1.Issuer) {
	t.Helper()
	coreext.Set(coreext.Static(map[string]any{spankeyv1.ID.ID(): issuer}))
	t.Cleanup(func() { coreext.Set(nil) })
}

// auditLog keeps the records written synchronously; err fails them.
type auditLog struct {
	err    error
	events []audit.Event
}

func (l *auditLog) Record(context.Context, audit.Event) {}
func (l *auditLog) RecordSync(_ context.Context, e audit.Event) error {
	if l.err != nil {
		return l.err
	}
	l.events = append(l.events, e)
	return nil
}
func (l *auditLog) Close(context.Context) error { return nil }

func (l *auditLog) only(t *testing.T) audit.Event {
	t.Helper()
	if len(l.events) != 1 {
		t.Fatalf("audit records: got %d, want 1", len(l.events))
	}
	return l.events[0]
}

// keyContext is a tool call's context: the caller's claims, which name the
// organization's ID and no handle, and the audit recorder.
func keyContext(log *auditLog) context.Context {
	ctx := jwtassertion.ContextWithTokenClaims(context.Background(),
		&jwtassertion.TokenClaims{OuId: testOrgName})
	return audit.WithRecorder(ctx, log)
}

func runCreateExternalAgent(t *testing.T, ctx context.Context, mock *MockToolsetHandler, environment string) (createExternalAgentOutput, error) {
	t.Helper()
	_, out, err := createExternalAgent(mock, mock)(ctx, nil, createExternalAgentInput{
		ProjectName: testProjectName,
		AgentName:   testAgentName,
		DisplayName: testDisplayName,
		Environment: environment,
	})
	if err != nil {
		return createExternalAgentOutput{}, err
	}
	if len(mock.calls["CreateAgent"]) != 1 {
		t.Fatalf("CreateAgent calls: got %d, want 1", len(mock.calls["CreateAgent"]))
	}
	got, ok := out.(createExternalAgentOutput)
	if !ok {
		t.Fatalf("output has type %T", out)
	}
	return got, nil
}

// TestCreateExternalAgentReturnsTheSpanKey: a token naming only the
// organization's ID, with no handle, gets the key.
func TestCreateExternalAgentReturnsTheSpanKey(t *testing.T) {
	issuer := &fakeIssuer{}
	withIssuer(t, issuer)
	log := &auditLog{}
	out, err := runCreateExternalAgent(t, keyContext(log), NewMockToolsetHandler(), "")
	if err != nil {
		t.Fatalf("create_external_agent: %v", err)
	}
	want := tokenDetails{Token: "signed-by-the-plane", ExpiresAt: "2027-01-02T03:04:05Z"}
	if out.TokenDetails == nil || *out.TokenDetails != want || out.Note != "" {
		t.Fatalf("output: got %+v, want key %+v and no note", out, want)
	}
	if len(issuer.got) != 1 {
		t.Fatalf("span key requests: got %d, want 1", len(issuer.got))
	}
	if got, want := issuer.got[0], (spankeyv1.AgentKeyRequest{
		OrgID: testOrgName, Project: testProjectName, Agent: testAgentName, Lifetime: 8760 * time.Hour,
	}); got != want {
		t.Errorf("span key request: got %+v, want %+v", got, want)
	}
	if issuer.wait <= 4*time.Second || issuer.wait > 5*time.Second {
		t.Errorf("the tool waits %v for the key, want 5s", issuer.wait)
	}
	e := log.only(t)
	if e.Action != audit.ActionAgentTokenMint || e.ResourceName != testAgentName || e.ProjectName != testProjectName {
		t.Errorf("audit record: got %+v", e)
	}
}

func TestCreateExternalAgentWithoutAnAnswer(t *testing.T) {
	withIssuer(t, &fakeIssuer{block: true})
	log := &auditLog{}
	start := time.Now()
	out, err := runCreateExternalAgent(t, keyContext(log), NewMockToolsetHandler(), "")
	took := time.Since(start)
	if err != nil {
		t.Fatalf("the agent must be created without a key: %v", err)
	}
	if took > 5*time.Second+500*time.Millisecond {
		t.Errorf("the tool took %v, want at most 5s", took)
	}
	if out.TokenDetails != nil {
		t.Errorf("got a key without an answer: %+v", out.TokenDetails)
	}
	for _, part := range []string{"didn't answer", "/api/v1/observability/agents/" + testAgentName + "/span-key?project=" + testProjectName} {
		if !strings.Contains(out.Note, part) {
			t.Errorf("note %q lacks %q", out.Note, part)
		}
	}
	if strings.Contains(out.Note, "\n") {
		t.Errorf("note is more than one line: %q", out.Note)
	}
	if len(log.events) != 0 {
		t.Errorf("a key that never came was audited: %+v", log.events)
	}
}

func TestCreateExternalAgentWithObservabilityOff(t *testing.T) {
	coreext.Set(nil)
	out, err := runCreateExternalAgent(t, keyContext(&auditLog{}), NewMockToolsetHandler(), "")
	if err != nil {
		t.Fatalf("the agent must be created without a key: %v", err)
	}
	if out.TokenDetails != nil || !strings.Contains(out.Note, "Observability is off") {
		t.Errorf("output: got %+v, want no key and a note", out)
	}
}

func TestCreateExternalAgentKeepsTheAgentWhenTheKeyFails(t *testing.T) {
	for name, tc := range map[string]struct {
		issuer *fakeIssuer
		log    *auditLog
		note   string
	}{
		"busy":           {&fakeIssuer{err: spankeyv1.ErrBusy}, &auditLog{}, "too many span keys"},
		"error":          {&fakeIssuer{err: errors.New("database down")}, &auditLog{}, "could not be made"},
		"audit refusing": {&fakeIssuer{}, &auditLog{err: errors.New("audit sink down")}, "audit log"},
	} {
		t.Run(name, func(t *testing.T) {
			withIssuer(t, tc.issuer)
			out, err := runCreateExternalAgent(t, keyContext(tc.log), NewMockToolsetHandler(), "")
			if err != nil {
				t.Fatalf("the agent must be created without a key: %v", err)
			}
			if out.TokenDetails != nil || !strings.Contains(out.Note, tc.note) || strings.Contains(out.Note, "database down") {
				t.Errorf("output: got %+v, want no key and a note naming %q", out, tc.note)
			}
		})
	}
}
