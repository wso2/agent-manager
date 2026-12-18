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

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// fakeLookups answers names lookups as amp-api does for the test server's
// organizations, acme and other: each has project shop with agents bot and pal.
type fakeLookups struct {
	mu     sync.Mutex
	asked  []obsproto.NamesLookup
	silent bool
	names  *Names
}

// newFakeLookups is names that ask a fakeLookups.
func newFakeLookups() *fakeLookups {
	a := &fakeLookups{}
	a.names = NewNames(a.send)
	return a
}

func (a *fakeLookups) send(_ context.Context, kind string, body any) error {
	ask, ok := body.(obsproto.NamesLookup)
	if kind != obsproto.KindNamesLookup || !ok {
		return errors.New("not a names lookup")
	}
	a.mu.Lock()
	a.asked = append(a.asked, ask)
	silent := a.silent
	a.mu.Unlock()
	if silent {
		return nil
	}
	found := obsproto.NamesFound{ID: ask.ID, Error: obsproto.NamesNotFound}
	if (ask.OrgID == "acme-id" || ask.OrgID == "other-id") && ask.Project == "shop" && (ask.Agent == "bot" || ask.Agent == "pal") {
		found = obsproto.NamesFound{ID: ask.ID, ProjectID: "shop-id", AgentID: ask.Agent + "-id"}
	}
	raw, err := json.Marshal(found)
	if err != nil {
		return err
	}
	return a.names.Found(context.Background(), obsproto.Message{Kind: obsproto.KindNamesFound, Body: raw})
}

// lookups is how many lookups were sent.
func (a *fakeLookups) lookups() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.asked)
}

// TestNamesLookupAsksAmpOnceAMinute: a lookup sends the organization and the
// names, and its answer is kept for a minute, a not found for 10 seconds.
func TestNamesLookupAsksAmpOnceAMinute(t *testing.T) {
	amp := newFakeLookups()
	now := testNow
	amp.names.now = func() time.Time { return now }
	ctx := context.Background()

	project, agent, err := amp.names.lookup(ctx, "acme-id", "shop", "bot")
	if err != nil || project != "shop-id" || agent != "bot-id" {
		t.Fatalf("lookup = %q %q %v, want shop-id bot-id", project, agent, err)
	}
	if got := amp.asked[0]; got.OrgID != "acme-id" || got.Project != "shop" || got.Agent != "bot" || got.ID == "" {
		t.Errorf("sent %+v, want the organization and the names with an ID", got)
	}
	if _, _, err := amp.names.lookup(ctx, "acme-id", "shop", "bot"); err != nil || amp.lookups() != 1 {
		t.Errorf("a second lookup = %v after %d sent, want the kept answer", err, amp.lookups())
	}
	if _, _, err := amp.names.lookup(ctx, "other-id", "shop", "bot"); err != nil || amp.lookups() != 2 {
		t.Errorf("another organization's lookup = %v after %d sent, want its own", err, amp.lookups())
	}
	now = now.Add(keepFound)
	if _, _, err := amp.names.lookup(ctx, "acme-id", "shop", "bot"); err != nil || amp.lookups() != 3 {
		t.Errorf("a lookup a minute on = %v after %d sent, want amp-api asked again", err, amp.lookups())
	}

	for range 2 {
		if _, _, err := amp.names.lookup(ctx, "acme-id", "shop", "nobody"); !errors.Is(err, errNameNotFound) {
			t.Errorf("unknown agent = %v, want not found", err)
		}
	}
	if amp.lookups() != 4 {
		t.Errorf("%d sent, want a not found kept", amp.lookups())
	}
	now = now.Add(keepNotFound)
	if _, _, _ = amp.names.lookup(ctx, "acme-id", "shop", "nobody"); amp.lookups() != 5 {
		t.Errorf("%d sent, want a not found asked again after 10 seconds", amp.lookups())
	}
}

// TestNamesLookupSendsNoBadName: a name amp-api never gives, or no
// organization, is not found without asking amp-api.
func TestNamesLookupSendsNoBadName(t *testing.T) {
	amp := newFakeLookups()
	for _, c := range []struct{ org, project, agent string }{
		{"", "shop", "bot"},
		{"acme-id", "", "bot"},
		{"acme-id", "shop", "Bot"},
		{"acme-id", "shop/x", "bot"},
		{"acme-id", "shop", string(make([]byte, 100))},
	} {
		if _, _, err := amp.names.lookup(context.Background(), c.org, c.project, c.agent); !errors.Is(err, errNameNotFound) {
			t.Errorf("lookup %+v = %v, want not found", c, err)
		}
	}
	if amp.lookups() != 0 {
		t.Errorf("%d lookups sent, want none", amp.lookups())
	}
}

// TestNamesLookupWaitsAWhileOnly: with no answer a lookup fails unavailable
// after its wait, too many waiting lookups fail at once, and a late answer
// is dropped.
func TestNamesLookupWaitsAWhileOnly(t *testing.T) {
	amp := newFakeLookups()
	amp.silent = true
	amp.names.wait = 50 * time.Millisecond
	if _, _, err := amp.names.lookup(context.Background(), "acme-id", "shop", "bot"); !errors.Is(err, errNamesUnavailable) {
		t.Errorf("unanswered lookup = %v, want unavailable", err)
	}
	late, _ := json.Marshal(obsproto.NamesFound{ID: amp.asked[0].ID, ProjectID: "shop-id", AgentID: "bot-id"})
	if err := amp.names.Found(context.Background(), obsproto.Message{Body: late}); err != nil {
		t.Errorf("late answer = %v, want it dropped", err)
	}

	amp.names.wait = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	var waiting sync.WaitGroup
	for i := range maxWaitingLookups {
		waiting.Go(func() { _, _, _ = amp.names.lookup(ctx, "acme-id", "shop", "bot-"+strconv.Itoa(i)) })
	}
	waitFor(t, func() bool { return amp.lookups() == 1+maxWaitingLookups }, "full waiting list")
	if _, _, err := amp.names.lookup(context.Background(), "acme-id", "shop", "pal"); !errors.Is(err, errNamesUnavailable) {
		t.Errorf("lookup past the cap = %v, want unavailable", err)
	}
	cancel()
	waiting.Wait()
}

// TestLookupsOfTheSameNamesShareOneAsk: lookups made while one for the same
// names waits send nothing and get its answer, also when the first gives up.
func TestLookupsOfTheSameNamesShareOneAsk(t *testing.T) {
	amp := newFakeLookups()
	amp.silent = true
	first, giveUp := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, _, err := amp.names.lookup(first, "acme-id", "shop", "bot")
		firstDone <- err
	}()
	waitFor(t, func() bool { return amp.lookups() == 1 }, "the first lookup sent")
	const others = 9
	got := make(chan string, others)
	for range others {
		go func() {
			_, agent, err := amp.names.lookup(context.Background(), "acme-id", "shop", "bot")
			if err != nil {
				agent = err.Error()
			}
			got <- agent
		}()
	}
	waitFor(t, func() bool {
		amp.names.mu.Lock()
		defer amp.names.mu.Unlock()
		f := amp.names.asking[nameKey{"acme-id", "shop", "bot"}]
		return f != nil && f.waiters == 1+others
	}, "every lookup waiting")
	giveUp()
	if err := <-firstDone; !errors.Is(err, errNamesUnavailable) {
		t.Errorf("the lookup that gave up = %v, want unavailable", err)
	}
	answer, _ := json.Marshal(obsproto.NamesFound{ID: amp.asked[0].ID, ProjectID: "shop-id", AgentID: "bot-id"})
	if err := amp.names.Found(context.Background(), obsproto.Message{Body: answer}); err != nil {
		t.Fatal(err)
	}
	for range others {
		if agent := <-got; agent != "bot-id" {
			t.Errorf("a shared lookup got %q, want bot-id", agent)
		}
	}
	if amp.lookups() != 1 {
		t.Errorf("%d lookups sent, want one for all", amp.lookups())
	}
}

// TestNamesLookupFailsWhenNotConnected: a lookup the channel can't send fails unavailable.
func TestNamesLookupFailsWhenNotConnected(t *testing.T) {
	names := NewNames(func(context.Context, string, any) error { return errNotConnected })
	if _, _, err := names.lookup(context.Background(), "acme-id", "shop", "bot"); !errors.Is(err, errNamesUnavailable) {
		t.Errorf("lookup = %v, want unavailable", err)
	}
}

// TestNamesLookupWaitsAWhileForTheSend: a lookup the channel is slow to
// send fails unavailable after its wait, or when its caller gives up, and
// its send gives up with it.
func TestNamesLookupWaitsAWhileForTheSend(t *testing.T) {
	gaveUp := make(chan struct{}, 2)
	names := NewNames(func(ctx context.Context, _ string, _ any) error {
		<-ctx.Done()
		gaveUp <- struct{}{}
		return ctx.Err()
	})
	names.wait = 50 * time.Millisecond
	if _, _, err := names.lookup(context.Background(), "acme-id", "shop", "bot"); !errors.Is(err, errNamesUnavailable) {
		t.Errorf("lookup = %v, want unavailable", err)
	}
	names.wait = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := names.lookup(ctx, "acme-id", "shop", "bot"); !errors.Is(err, errNamesUnavailable) {
		t.Errorf("lookup given up = %v, want unavailable", err)
	}
	for range 2 {
		select {
		case <-gaveUp:
		case <-time.After(5 * time.Second):
			t.Fatal("a send went on after its lookup gave up")
		}
	}
}

// TestNamesForgetOldAnswersPastTheCap: at the cap, expired answers are
// forgotten first, and all are when none has expired.
func TestNamesForgetOldAnswersPastTheCap(t *testing.T) {
	names := NewNames(nil)
	names.now = func() time.Time { return testNow }
	for i := range maxKnownNames {
		names.known[nameKey{org: "acme-id", agent: strconv.Itoa(i)}] = named{until: testNow.Add(-time.Second)}
	}
	names.remember(nameKey{org: "acme-id", agent: "new"}, named{agentID: "new-id", until: testNow.Add(time.Minute)})
	if len(names.known) != 1 {
		t.Errorf("%d answers kept, want the expired ones forgotten", len(names.known))
	}
	for i := range maxKnownNames {
		names.known[nameKey{org: "acme-id", agent: strconv.Itoa(i)}] = named{until: testNow.Add(time.Minute)}
	}
	names.remember(nameKey{org: "acme-id", agent: "newer"}, named{agentID: "newer-id", until: testNow.Add(time.Minute)})
	if len(names.known) != 1 {
		t.Errorf("%d answers kept, want all forgotten but the new one", len(names.known))
	}
}
