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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// migrated opens a database with the core's and mods' migrations applied, and
// a host for mods that has not booted.
func migrated(t *testing.T, ctx context.Context, mods []modkit.Module) *modhost.Host {
	t.Helper()
	d := databases(t)[0]
	g := d.open(t)
	migrateDB(t, ctx, g, d.driver, mods)
	return modhost.NewWith(g, d.driver, quiet, mods)
}

func TestBootStartsOnlyModulesThatAreOn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var offStarted atomic.Bool
	on := &testModule{manifest: manifest("t-on"), start: func(rt modkit.Runtime) error {
		rt.Handle(http.MethodGet, "/ping", "", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
		return nil
	}}
	off := &testModule{manifest: manifest("t-off"), start: func(rt modkit.Runtime) error {
		offStarted.Store(true)
		rt.Handle(http.MethodGet, "/ping", "", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
		return nil
	}}
	h := migrated(t, ctx, []modkit.Module{on, off})
	h.Attach(modhost.Deps{Mount: func(mux *http.ServeMux, r modhost.Route) { mux.HandleFunc(r.Pattern(), r.Handler) }})
	require.NoError(t, h.Boot(ctx, []string{"t-on"}))

	assert.Equal(t, []string{"t-on"}, h.Active())
	assert.True(t, h.On("t-on"))
	assert.False(t, h.On("t-off"))
	assert.False(t, offStarted.Load(), "a module that is off never starts")
	routes := h.APIRoutes()
	require.Contains(t, routes, "GET /ping")
	assert.Len(t, routes, 1, "only the module that is on serves its routes")
	rec := httptest.NewRecorder()
	routes["GET /ping"].ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ping", nil))
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestBootRefusesUnknownModule(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := migrated(t, ctx, []modkit.Module{&testModule{manifest: manifest("t-known")}})
	err := h.Boot(ctx, []string{"nope"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown module "nope"`)
}

func TestBootStopsOnStartError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failing := &testModule{manifest: manifest("t-failing"), start: func(modkit.Runtime) error { return errors.New("boom") }}
	h := migrated(t, ctx, []modkit.Module{failing})
	err := h.Boot(ctx, []string{"t-failing"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `module "t-failing": start: boom`)
}

func TestBootStartsEachModuleOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var starts atomic.Int32
	m := &testModule{manifest: manifest("t-once"), start: func(modkit.Runtime) error { starts.Add(1); return nil }}
	h := migrated(t, ctx, []modkit.Module{m})
	require.NoError(t, h.Boot(ctx, []string{"t-once"}))
	time.Sleep(200 * time.Millisecond)
	assert.EqualValues(t, 1, starts.Load(), "nothing restarts a module after boot")
}

// A module's workers run once every module has started, so a worker finds a
// capability whichever module starts first.
func TestWorkersStartAfterEveryModuleStarted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	found := make(chan bool, 1)
	early := &testModule{manifest: manifest("t-a-early"), start: func(rt modkit.Runtime) error {
		rt.Go("look", func(context.Context) error {
			_, ok := rt.Capability("late/v1")
			found <- ok
			return nil
		})
		return nil
	}}
	late := &testModule{manifest: manifest("t-b-late"), start: func(rt modkit.Runtime) error {
		rt.Provide("late/v1", struct{}{})
		return nil
	}}
	h := migrated(t, ctx, []modkit.Module{early, late})
	require.NoError(t, h.Boot(ctx, []string{"t-a-early", "t-b-late"}))
	select {
	case ok := <-found:
		assert.True(t, ok, "the worker sees a capability of a module that starts after its own")
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not run")
	}
}

func TestBootTwiceIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := migrated(t, ctx, []modkit.Module{&testModule{manifest: manifest("t-twice")}})
	require.NoError(t, h.Boot(ctx, []string{"t-twice"}))
	assert.Error(t, h.Boot(ctx, []string{"t-twice"}))
}

func TestSecondProviderIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider := func(name string) *testModule {
		return &testModule{manifest: manifest(name), start: func(rt modkit.Runtime) error {
			rt.Provide("x/v1", struct{}{})
			return nil
		}}
	}
	h := migrated(t, ctx, []modkit.Module{provider("t-a"), provider("t-b")})
	err := h.Boot(ctx, []string{"t-a", "t-b"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `capability "x/v1" is provided by both t-a and t-b`)
}

// A module subscribes to an event a capability contract declares, whether or
// not the module that raises it is compiled in.
func TestSubscribeToContractTopic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mf := manifest("t-listener")
	mf.Subscribes = []string{elsewhereChanged.Name()}
	m := &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
		modkit.On(rt, elsewhereChanged, func(context.Context, modkit.Event, struct{}) error { return nil })
		return nil
	}}
	h := migrated(t, ctx, []modkit.Module{m})
	require.NoError(t, h.Boot(ctx, []string{"t-listener"}))
}

var (
	elsewhereChanged = modkit.ContractTopic[struct{}]("t-elsewhere.thing_changed")
	publisherChanged = modkit.ContractTopic[struct{}]("t-publisher.thing_changed")
)

// A contract topic named after a compiled-in module is that module's event:
// its manifest must declare it, so the two can't drift apart.
func TestContractTopicMustBeDeclaredByItsModule(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := migrated(t, ctx, []modkit.Module{&testModule{manifest: manifest("t-publisher")}})
	err := h.Boot(ctx, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `module "t-publisher" does not declare "t-publisher.thing_changed"`)

	mf := manifest("t-publisher")
	mf.Events = []modkit.EventType{{Name: publisherChanged.Name(), Description: "A thing changed."}}
	h = migrated(t, ctx, []modkit.Module{&testModule{manifest: mf}})
	require.NoError(t, h.Boot(ctx, nil))
}

// A database missing a migration of a compiled-in module refuses to serve,
// whether the module is on or off.
func TestBootRefusesAnUnmigratedDatabase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, g := replica(t, ctx, databases(t)[0], nil)
	later := &testModule{manifest: manifest("t-later-schema"), migrations: rawSQL(map[string]string{
		"001_x.sql": "CREATE TABLE mod_t_later_schema_x (id INTEGER);\n",
	})}
	err := modhost.NewWith(g, "sqlite", quiet, []modkit.Module{later}).Boot(ctx, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "t-later-schema: 1")
}

// A module looks another module's capability up when it needs it, not in
// Start: there it finds nothing, whichever module starts first, so the
// mistake shows on every boot instead of depending on module names.
func TestLookupDuringStartFindsNoModuleCapability(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider := &testModule{manifest: manifest("t-a-provider"), start: func(rt modkit.Runtime) error {
		rt.Provide("x/v1", struct{}{})
		return nil
	}}
	var found atomic.Bool
	consumer := &testModule{manifest: manifest("t-b-consumer"), start: func(rt modkit.Runtime) error {
		_, ok := rt.Capability("x/v1")
		found.Store(ok)
		return nil
	}}
	h := migrated(t, ctx, []modkit.Module{provider, consumer})
	require.NoError(t, h.Boot(ctx, []string{"t-a-provider", "t-b-consumer"}))
	assert.False(t, found.Load(), "not found during Start, though its provider started first")
	_, ok := h.Capability("x/v1")
	assert.True(t, ok, "found once every module has started")
}
