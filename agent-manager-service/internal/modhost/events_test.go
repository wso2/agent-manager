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

package modhost_test

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// subscriber is a module that handles agent.created with fn.
func subscriber(name string, fn modkit.EventHandler) *testModule {
	mf := manifest(name)
	mf.Subscribes = []string{modkit.EventAgentCreated}
	return &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
		rt.Subscribe(modkit.EventAgentCreated, fn)
		return nil
	}}
}

// newOrg is an organization for events to belong to: the database holds no row for it.
func newOrg(t *testing.T, _ *gorm.DB) string {
	t.Helper()
	return uuid.Must(uuid.NewV7()).String()
}

func emit(t *testing.T, h *modhost.Host, org string) {
	t.Helper()
	require.NoError(t, h.Begin(context.Background(), modkit.ResourceAgent).Emit(context.Background(), nil,
		modkit.Event{Type: modkit.EventAgentCreated, OrgID: org, Subject: "a1", Data: []byte(`{}`)}))
}

func TestEventDeliveryDoesNotWaitForASlowModule(t *testing.T) {
	eachDatabase(t, eventDeliveryDoesNotWaitForASlowModule)
}

func eventDeliveryDoesNotWaitForASlowModule(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	slowStarted := make(chan struct{}, 4)
	fast := make(chan string, 4)
	slow := subscriber("t-slow", func(ctx context.Context, _ modkit.Event) error {
		slowStarted <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ctx.Err()
	})
	quick := subscriber("t-fast", func(_ context.Context, e modkit.Event) error {
		fast <- e.Subject
		return nil
	})
	g := d.open(t)
	h := bootWith(t, ctx, d, g, []modkit.Module{slow, quick}, func(h *modhost.Host) { h.EventDeliveryTimeout = 20 * time.Second })
	installAll(t, h, "t-slow", "t-fast")
	org := newOrg(t, g)

	emit(t, h, org)
	<-slowStarted
	emit(t, h, org)
	for range 2 {
		select {
		case <-fast:
		case <-time.After(5 * time.Second):
			t.Fatal("the fast module waited for the slow one")
		}
	}
	close(release)
}

func TestShutdownDoesNotCountAsAFailedAttempt(t *testing.T) {
	d := databases(t)[0]
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 1)
	m := subscriber("t-held", func(ctx context.Context, _ modkit.Event) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	g := d.open(t)
	h := bootWith(t, ctx, d, g, []modkit.Module{m}, nil)
	require.NoError(t, h.Boot(ctx, []string{"t-held"}))
	emit(t, h, newOrg(t, g))
	<-started
	cancel()
	waitFor(t, "the delivery to be given back", func() bool {
		return count(t, g, `SELECT count(*) FROM module_event_deliveries WHERE module = 't-held' AND claimed_by IS NULL`) == 1
	})
	assert.EqualValues(t, 0, count(t, g, `SELECT attempts FROM module_event_deliveries WHERE module = 't-held'`))
}

func TestEventRetentionAndUninstallPurge(t *testing.T) {
	eachDatabase(t, eventRetentionAndUninstallPurge)
}

func eventRetentionAndUninstallPurge(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	never := func(context.Context, modkit.Event) error { return context.Canceled }
	g := d.open(t)
	mods := []modkit.Module{subscriber("t-keep", never), subscriber("t-gone", never)}
	require.NoError(t, migrate.ApplyAll(ctx, g, d.driver, mods))
	var logs syncBuffer
	h := modhost.NewWith(g, d.driver, slog.New(slog.NewTextHandler(&logs, nil)), mods)
	installAll(t, h, "t-keep", "t-gone")
	org := newOrg(t, g)
	old := dbx.Now().Add(-modhost.EventRetention - time.Hour)
	for i, module := range []string{"t-keep", "t-keep", "t-gone"} {
		id := uuid.Must(uuid.NewV7()).String()
		created := dbx.Now()
		var failed any
		if i == 0 {
			created = old // expired, and failed long ago
			failed = old
		}
		// Together, so the drainer's sweep never sees the event without its
		// delivery. Not due, so the drainer leaves them alone.
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(`INSERT INTO module_events (id, org_id, type, source, data, created_at) VALUES (?, ?, ?, 'core', '{}', ?)`,
				id, org, modkit.EventAgentCreated, created).Error; err != nil {
				return err
			}
			return tx.Exec(`INSERT INTO module_event_deliveries (event_id, module, attempts, available_at, failed_at) VALUES (?, ?, 0, ?, ?)`,
				id, module, dbx.Now().Add(time.Hour), failed).Error
		}))
	}

	h.ExpireEvents(ctx, "")
	assert.EqualValues(t, 1, count(t, g, `SELECT count(*) FROM module_event_deliveries WHERE module = 't-keep'`), "the expired delivery is gone")
	assert.EqualValues(t, 2, count(t, g, `SELECT count(*) FROM module_events`), "and so is its event")
	// An expired delivery was work a module never did: the sweep says which.
	assert.Contains(t, logs.String(), "module event deliveries expired unhandled")
	assert.Contains(t, logs.String(), "module=t-keep deliveries=1")
}

// syncBuffer is a bytes.Buffer a logger can write to from several goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestModulesCannotTakeCoreResourceNames(t *testing.T) {
	for _, name := range []string{"agent", "org", "amp", "events"} {
		assert.Panics(t, func() {
			modhost.NewWith(nil, "sqlite", quiet, []modkit.Module{&testModule{manifest: manifest(name)}})
		}, name)
	}
	// The AI Gateway's permissions are its own, so no core resource is
	// named after it.
	assert.NotPanics(t, func() {
		modhost.NewWith(nil, "sqlite", quiet, []modkit.Module{&testModule{manifest: manifest("ai-gateway")}})
	})
}

// bootWith migrates g and creates a host for mods, after configure; the test boots it.
func bootWith(t *testing.T, ctx context.Context, d database, g *gorm.DB, mods []modkit.Module, configure func(*modhost.Host)) *modhost.Host {
	t.Helper()
	require.NoError(t, migrate.ApplyAll(ctx, g, d.driver, mods))
	h := modhost.NewWith(g, d.driver, quiet, mods)
	if configure != nil {
		configure(h)
	}
	return h
}

// A replica claims only the event types its modules handle, so one running
// another version of a module leaves a newer event type for a replica that
// handles it.
func TestDeliveryWaitsForAReplicaThatHandlesItsType(t *testing.T) {
	eachDatabase(t, deliveryWaitsForAReplicaThatHandlesItsType)
}

func deliveryWaitsForAReplicaThatHandlesItsType(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	nop := func(context.Context, modkit.Event) error { return nil }
	g := d.open(t)
	h := bootWith(t, ctx, d, g, []modkit.Module{subscriber("t-old", nop)}, nil)
	installAll(t, h, "t-old")
	org := newOrg(t, g)
	id := uuid.Must(uuid.NewV7()).String()
	require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO module_events (id, org_id, type, source, data, created_at) VALUES (?, ?, ?, 'core', '{}', ?)`,
			id, org, modkit.EventAgentDeleted, dbx.Now()).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO module_event_deliveries (event_id, module, attempts, available_at) VALUES (?, 't-old', 0, ?)`,
			id, dbx.Now()).Error
	}))

	emit(t, h, org)
	waitFor(t, "the handled delivery to be made", func() bool {
		return count(t, g, `SELECT count(*) FROM module_event_deliveries WHERE event_id <> ?`, id) == 0
	})
	assert.EqualValues(t, 1, count(t, g, `SELECT count(*) FROM module_event_deliveries WHERE event_id = ? AND claimed_by IS NULL`, id),
		"the delivery of a type the module does not handle here stays queued")
}

// An event raised while a module that handles it is off is queued for it,
// and handled once a restart turns the module on.
func TestDeliveriesWaitForOffModule(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan string, 4)
	consumer := subscriber("t-later", func(_ context.Context, e modkit.Event) error {
		got <- e.Subject
		return nil
	})
	other := &testModule{manifest: manifest("t-other")}
	mods := []modkit.Module{consumer, other}
	d := databases(t)[0]
	g := d.open(t)
	off := bootWith(t, ctx, d, g, mods, nil)
	installAll(t, off, "t-other")
	org := newOrg(t, g)
	emit(t, off, org)
	assert.EqualValues(t, 1, count(t, g, `SELECT count(*) FROM module_event_deliveries WHERE module = 't-later'`),
		"queued for the module while it is off")

	on := modhost.NewWith(g, d.driver, quiet, mods)
	installAll(t, on, "t-later", "t-other")
	select {
	case subject := <-got:
		assert.Equal(t, "a1", subject)
	case <-time.After(5 * time.Second):
		t.Fatal("the delivery was not made once the module was on")
	}
	waitFor(t, "the delivery to be done", func() bool {
		return count(t, g, `SELECT count(*) FROM module_event_deliveries WHERE module = 't-later'`) == 0
	})
}

func TestUndeclaredSubscribeFailsStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &testModule{manifest: manifest("t-undeclared"), start: func(rt modkit.Runtime) error {
		rt.Subscribe(modkit.EventAgentDeleted, func(context.Context, modkit.Event) error { return nil })
		return nil
	}}
	h := migrated(t, ctx, []modkit.Module{m})
	err := h.Boot(ctx, []string{"t-undeclared"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `subscribes to "agent.deleted" without listing it in Subscribes`)
}

// A type listed in Subscribes must get a handler in Start: otherwise its
// deliveries are queued and never claimed.
func TestListedButUnsubscribedFailsStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mf := manifest("t-listed")
	mf.Subscribes = []string{modkit.EventAgentDeleted}
	h := migrated(t, ctx, []modkit.Module{&testModule{manifest: mf}})
	err := h.Boot(ctx, []string{"t-listed"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `lists "agent.deleted" in Subscribes but did not subscribe to it in Start`)
}

// A module's Subscribes must name event types the core, a module or a
// capability contract declares.
func TestSubscribesToAnUnknownEventFailsBoot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mf := manifest("t-unknown-sub")
	mf.Subscribes = []string{"nobody.declares"}
	h := migrated(t, ctx, []modkit.Module{&testModule{manifest: mf}})
	assert.ErrorContains(t, h.Boot(ctx, nil), `"nobody.declares"`)
}
