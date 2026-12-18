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
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller/controllertest"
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
	signer := controllertest.NewSigner(t, "k1")
	keys := loadKeys(t, signer)
	module := newFakeModule()
	srv := NewServer(memory.New(), fileLogin(keys), nil, slog.New(slog.DiscardHandler)).RefuseWhileOff(module)
	srv.now = func() time.Time { return testNow }
	token := userToken(t, signer, "acme")

	module.turn(true)
	if w := get(srv, apiPrefix+"/traces?"+bot+"&"+testWindow, token); w.Code != http.StatusServiceUnavailable {
		t.Errorf("read while off = %d %s, want 503", w.Code, w.Body.String())
	}
	module.turn(false)
	if w := get(srv, apiPrefix+"/traces?"+bot+"&"+testWindow, token); w.Code != http.StatusOK {
		t.Errorf("read while on = %d %s, want 200", w.Code, w.Body.String())
	}
}
