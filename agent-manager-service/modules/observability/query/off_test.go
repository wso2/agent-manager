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

package query

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// fakeModule is a module turned off and on by the test.
type fakeModule struct {
	off     atomic.Bool
	changed chan struct{}
}

func newFakeModule() *fakeModule { return &fakeModule{changed: make(chan struct{}, 1)} }

func (m *fakeModule) Off() bool { return m.off.Load() }

func (m *fakeModule) Changed() <-chan struct{} { return m.changed }

// turn sets the module off or on and signals the change.
func (m *fakeModule) turn(off bool) {
	m.off.Store(off)
	select {
	case m.changed <- struct{}{}:
	default:
	}
}

// signalled reports whether ch was signalled, draining it.
func signalled(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// TestSessionTurnsOffAfterTwoRefusalsInARow: two heartbeats in a row refused
// with module_inactive or invalid_credential turn the module off; any other
// failure in between starts the count over; an accepted heartbeat turns it on.
// Each change signals every listener.
func TestSessionTurnsOffAfterTwoRefusalsInARow(t *testing.T) {
	for _, code := range []string{obsproto.ModuleInactive, obsproto.CredentialRefused} {
		t.Run(code, func(t *testing.T) {
			f, s, _ := newFakeCore(t)
			ctx := context.Background()
			agentKeys, gatewayKeys := s.Changed(), s.Changed()
			both := func() bool { return signalled(agentKeys) && signalled(gatewayKeys) }
			answer := func(status int, code string) {
				f.mu.Lock()
				f.beatStatus, f.beatError = status, code
				f.mu.Unlock()
			}
			answer(http.StatusUnauthorized, code)
			_ = s.beat(ctx)
			answer(http.StatusServiceUnavailable, "unavailable")
			_ = s.beat(ctx)
			answer(http.StatusUnauthorized, code)
			_ = s.beat(ctx)
			if s.Off() {
				t.Fatal("off after refusals that weren't in a row")
			}
			_ = s.beat(ctx)
			if !s.Off() || !both() {
				t.Fatalf("off = %v after two refusals in a row, want true and a signal to each listener", s.Off())
			}
			answer(http.StatusOK, "")
			if err := s.beat(ctx); err != nil {
				t.Fatal(err)
			}
			if s.Off() || !both() {
				t.Fatalf("off = %v after an accepted heartbeat, want false and a signal to each listener", s.Off())
			}
		})
	}
}

// TestSessionRetriesSoonAfterAnOffRefusal: after a refusal with an off code
// the next heartbeat comes within heartbeatInterval, however many failed
// before it, so the second refusal turns the module off soon.
func TestSessionRetriesSoonAfterAnOffRefusal(t *testing.T) {
	f, s, _ := newFakeCore(t)
	if w := s.retryWait(6); w <= heartbeatInterval {
		t.Fatalf("wait after 6 failures = %v, want the backoff, over %v", w, heartbeatInterval)
	}
	f.mu.Lock()
	f.beatStatus, f.beatError = http.StatusUnauthorized, obsproto.ModuleInactive
	f.mu.Unlock()
	_ = s.beat(context.Background())
	if w := s.retryWait(6); w > heartbeatInterval {
		t.Errorf("wait after a refusal with an off code = %v, want at most %v", w, heartbeatInterval)
	}
}

// TestSessionStaysOnForOtherRefusals: a 401 with another code, or a heartbeat
// that never reaches the core, doesn't turn the module off.
func TestSessionStaysOnForOtherRefusals(t *testing.T) {
	f, s, _ := newFakeCore(t)
	ctx := context.Background()
	f.mu.Lock()
	f.beatStatus, f.beatError = http.StatusUnauthorized, "invalid_request"
	f.mu.Unlock()
	for range 3 {
		_ = s.beat(ctx)
	}
	f.srv.Close()
	for range 3 {
		_ = s.beat(ctx)
	}
	if s.Off() {
		t.Error("off after refusals that don't say the module is off")
	}
}

// TestKeysVerifyNothingWhileTheModuleIsOff: while the module is off, the keys
// file and the keys in use hold a key that verifies no token, and their age
// stays as it was; once it is on, amp-api's keys are downloaded back.
func TestKeysVerifyNothingWhileTheModuleIsOff(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	core := newKeyServer(t, querytest.KeySet(t, signer))
	log, logs := jsonLog()
	keys, path := loadKeys(t, signer)
	checked := keys.checkedAt()
	module := newFakeModule()
	kf := newKeyFetcher("amp-api", core.URL, keysInterval, keys, log)
	kf.module = module
	ctx := context.Background()

	module.turn(true)
	kf.Fetch(ctx)
	if verifies(t, keys, signer) {
		t.Fatal("amp-api's key still verifies tokens while the module is off")
	}
	if strings.Contains(string(readFile(t, path)), `"k1"`) {
		t.Errorf("keys file = %s, want only the key that verifies nothing", readFile(t, path))
	}
	if !keys.checkedAt().Equal(checked) {
		t.Errorf("checked at %v, want the keys' age kept at %v", keys.checkedAt(), checked)
	}
	downloads := core.downloads.Load()
	kf.Fetch(ctx)
	if core.downloads.Load() != downloads {
		t.Error("downloaded amp-api's keys while the module is off")
	}
	if n := strings.Count(logs.String(), "the module is off"); n != 1 {
		t.Errorf("logged the module off %d times, want once:\n%s", n, logs.String())
	}

	module.turn(false)
	kf.Fetch(ctx)
	if !verifies(t, keys, signer) {
		t.Error("amp-api's key doesn't verify tokens once the module is on")
	}
}

// TestKeyFetcherRunsAtOnceWhenTheModuleTurns: Run doesn't wait out its
// interval when the module turns off or on.
func TestKeyFetcherRunsAtOnceWhenTheModuleTurns(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	core := newKeyServer(t, querytest.KeySet(t, signer))
	log, _ := jsonLog()
	keys, _ := loadKeys(t, signer)
	module := newFakeModule()
	kf := newKeyFetcher("amp-api", core.URL, time.Hour, keys, log)
	kf.module = module
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go kf.Run(ctx)

	module.turn(true)
	waitFor(t, func() bool { return !verifies(t, keys, signer) }, "the key that verifies nothing")
	module.turn(false)
	waitFor(t, func() bool { return verifies(t, keys, signer) }, "amp-api's keys back")
}

// waitFor fails the test unless cond holds within 5 seconds.
func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("no %s within 5 seconds", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestReadsAreRefusedWhileTheModuleIsOff: every read answers 503 while the
// module is off, even with a good token, and is served again once it is on.
func TestReadsAreRefusedWhileTheModuleIsOff(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, signer)
	module := newFakeModule()
	srv := NewServer(memory.New(), fileLogin(keys), nil, slog.New(slog.DiscardHandler)).RefuseWhileOff(module)
	srv.now = func() time.Time { return testNow }
	token := userToken(t, signer, "acme")

	module.turn(true)
	if w := get(srv, "/traces?"+bot+"&"+testWindow, token); w.Code != http.StatusServiceUnavailable {
		t.Errorf("read while off = %d %s, want 503", w.Code, w.Body.String())
	}
	module.turn(false)
	if w := get(srv, "/traces?"+bot+"&"+testWindow, token); w.Code != http.StatusOK {
		t.Errorf("read while on = %d %s, want 200", w.Code, w.Body.String())
	}
}
