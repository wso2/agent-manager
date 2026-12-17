// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
)

// userDisplayTestService returns a service whose identity client counts GetUser calls
// and fails while failing is set, with a clock the test moves.
func userDisplayTestService(calls *atomic.Int32, failing *atomic.Bool, now *time.Time) *agentManagerService {
	s := &agentManagerService{
		identityClient: &clientmocks.IdentityClientMock{
			GetUserFunc: func(_ context.Context, userID string) (*thundersvc.ThunderUser, error) {
				calls.Add(1)
				if failing.Load() {
					return nil, errors.New("thunder unavailable")
				}
				return &thundersvc.ThunderUser{ID: userID, Display: "Name of " + userID}, nil
			},
		},
		logger: discardLogger(),
	}
	s.userDisplays.now = func() time.Time { return *now }
	return s
}

func TestResolveUserDisplay_CachesForTheTTL(t *testing.T) {
	var calls atomic.Int32
	var failing atomic.Bool
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s := userDisplayTestService(&calls, &failing, &now)
	ctx := context.Background()

	assert.Equal(t, "Name of u1", s.resolveUserDisplay(ctx, "acme", "u1"))
	now = now.Add(userDisplayCacheTTL - time.Second)
	assert.Equal(t, "Name of u1", s.resolveUserDisplay(ctx, "acme", "u1"))
	assert.EqualValues(t, 1, calls.Load(), "a second request within the TTL makes no Thunder call")

	now = now.Add(time.Second)
	assert.Equal(t, "Name of u1", s.resolveUserDisplay(ctx, "acme", "u1"))
	assert.EqualValues(t, 2, calls.Load(), "after the TTL the user is looked up again")
}

func TestResolveUserDisplay_OrganizationsDoNotShare(t *testing.T) {
	var calls atomic.Int32
	var failing atomic.Bool
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s := userDisplayTestService(&calls, &failing, &now)
	ctx := context.Background()

	s.resolveUserDisplay(ctx, "acme", "u1")
	s.resolveUserDisplay(ctx, "other-org", "u1")
	assert.EqualValues(t, 2, calls.Load())
}

func TestResolveUserDisplay_FailedLookupIsNotCached(t *testing.T) {
	var calls atomic.Int32
	var failing atomic.Bool
	failing.Store(true)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s := userDisplayTestService(&calls, &failing, &now)
	ctx := context.Background()

	assert.Empty(t, s.resolveUserDisplay(ctx, "acme", "u1"))
	failing.Store(false)
	assert.Equal(t, "Name of u1", s.resolveUserDisplay(ctx, "acme", "u1"))
	assert.EqualValues(t, 2, calls.Load())
}

func TestResolveUserDisplay_ConcurrentLookupsMakeOneCall(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	s := &agentManagerService{
		identityClient: &clientmocks.IdentityClientMock{
			GetUserFunc: func(_ context.Context, userID string) (*thundersvc.ThunderUser, error) {
				calls.Add(1)
				<-release
				return &thundersvc.ThunderUser{ID: userID, Display: "Name of " + userID}, nil
			},
		},
		logger: discardLogger(),
	}

	var wg sync.WaitGroup
	displays := make([]string, 10)
	for i := range displays {
		wg.Add(1)
		go func() {
			defer wg.Done()
			displays[i] = s.resolveUserDisplay(context.Background(), "acme", "u1")
		}()
	}
	time.Sleep(20 * time.Millisecond) // let the goroutines reach the lookup
	close(release)
	wg.Wait()

	assert.EqualValues(t, 1, calls.Load())
	for _, d := range displays {
		assert.Equal(t, "Name of u1", d)
	}
}

func TestUserDisplayCache_BoundedInSize(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	c := &userDisplayCache{now: func() time.Time { return now }, maxEntries: 2}
	var calls int
	lookup := func() (string, bool) { calls++; return "name", true }

	c.get("acme", "u1", lookup)
	c.get("acme", "u2", lookup)
	c.get("acme", "u3", lookup) // full: not kept
	c.get("acme", "u3", lookup)
	assert.Equal(t, 4, calls, "a user looked up while the cache is full is not kept")

	now = now.Add(userDisplayCacheTTL)
	c.get("acme", "u3", lookup) // the expired entries are dropped to make room
	c.get("acme", "u3", lookup)
	assert.Equal(t, 5, calls)
	assert.Len(t, c.entries, 1)
}

// The first caller's request ending does not end the shared lookup: the
// lookup gets a context of its own, bounded by userDisplayLookupTimeout, and
// the callers waiting for it get the name.
func TestResolveUserDisplay_FirstCallerCancelledDoesNotFailWaiters(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	s := &agentManagerService{
		identityClient: &clientmocks.IdentityClientMock{
			GetUserFunc: func(ctx context.Context, userID string) (*thundersvc.ThunderUser, error) {
				close(started)
				<-release
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				deadline, ok := ctx.Deadline()
				assert.True(t, ok, "the lookup is bounded")
				assert.WithinDuration(t, time.Now().Add(userDisplayLookupTimeout), deadline, 5*time.Second)
				return &thundersvc.ThunderUser{ID: userID, Display: "Name of " + userID}, nil
			},
		},
		logger: discardLogger(),
	}

	first, cancel := context.WithCancel(context.Background())
	firstDisplay := make(chan string)
	go func() { firstDisplay <- s.resolveUserDisplay(first, "acme", "u1") }()
	<-started
	waiter := make(chan string)
	go func() { waiter <- s.resolveUserDisplay(context.Background(), "acme", "u1") }()
	time.Sleep(20 * time.Millisecond) // let the waiter join the lookup
	cancel()
	close(release)

	assert.Equal(t, "Name of u1", <-firstDisplay)
	assert.Equal(t, "Name of u1", <-waiter)
}

// A lookup that fails because the caller's request ended logs no warning;
// any other failure does.
func TestResolveUserDisplay_NoWarningWhenTheCallerIsGone(t *testing.T) {
	cases := map[string]struct {
		err      error
		cancel   bool
		warnings int
	}{
		"caller cancelled":       {err: context.Canceled, cancel: true, warnings: 0},
		"identity provider down": {err: errors.New("thunder unavailable"), cancel: false, warnings: 1},
		"cancelled, caller not":  {err: context.Canceled, cancel: false, warnings: 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var logs countingHandler
			s := &agentManagerService{
				identityClient: &clientmocks.IdentityClientMock{
					GetUserFunc: func(context.Context, string) (*thundersvc.ThunderUser, error) { return nil, tc.err },
				},
				logger: slog.New(&logs),
			}
			ctx, cancel := context.WithCancel(context.Background())
			if tc.cancel {
				cancel()
			}
			defer cancel()
			assert.Empty(t, s.resolveUserDisplay(ctx, "acme", "u1"))
			assert.EqualValues(t, tc.warnings, logs.warnings.Load())
		})
	}
}

// countingHandler counts the warnings logged through it.
type countingHandler struct{ warnings atomic.Int32 }

func (h *countingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *countingHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level == slog.LevelWarn {
		h.warnings.Add(1)
	}
	return nil
}

func (h *countingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *countingHandler) WithGroup(string) slog.Handler { return h }
