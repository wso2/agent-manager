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

// Package modhost is the module host. It reads which compiled-in modules are
// on once, at boot, starts each of them once, runs their migrations, and holds
// an immutable snapshot of what the started modules registered. Changing which
// modules are on takes a restart.
package modhost

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// Host is the module host. One per process.
type Host struct {
	db     *gorm.DB
	driver string
	log    *slog.Logger

	mods      map[string]modkit.Module
	manifests map[string]modkit.Manifest

	// EventRetryBase is the first retry delay of a failed module event
	// delivery; zero means DefaultEventRetryBase. Set it before Boot.
	EventRetryBase time.Duration
	// EventDeliveryTimeout bounds one module event delivery; zero means
	// DefaultEventDeliveryTimeout. Set it before Boot.
	EventDeliveryTimeout time.Duration

	// WorkerDrainTimeout is how long a stopping module worker gets to return;
	// zero means DefaultWorkerDrainTimeout. WorkerRetryBase is the first delay
	// before a failed worker restarts; zero means DefaultWorkerRetryBase. Set
	// them before Boot.
	WorkerDrainTimeout time.Duration
	WorkerRetryBase    time.Duration

	// Passive hosts know which modules are on without starting any, for
	// commands (amp module list, health, credential) that run beside a server.
	Passive bool

	// NoWorkers starts modules without starting their background workers.
	// For tests: a module's workers act on every organization in the database,
	// so on a database shared by tests running in parallel they would change
	// other tests' rows mid-test. Set it before Boot.
	NoWorkers bool

	mu     sync.RWMutex
	booted bool
	// on are the modules that are on, sorted; set by Boot.
	on []string
	v  *view
	// d holds the core services the server attached.
	d Deps

	// workMu guards the running module workers. runCtx is Boot's ctx, which
	// workers run under; nil before Boot.
	workMu  sync.Mutex
	runCtx  context.Context
	running map[string]*moduleWorkers
}

// view is an immutable snapshot of what the started modules registered. Boot
// builds it once.
type view struct {
	active []string
	caps   map[string]any
	capBy  map[string]string

	perms *rbac.Registry
	// public and internal hold each started module's routes.
	public   map[string]*http.ServeMux
	internal map[string]*http.ServeMux
	// hooks are the delete hooks, by resource and phase, in start order.
	hooks map[string]map[modkit.Phase][]hookEntry
	subs  map[string][]subEntry
	// workers are each started module's background workers.
	workers map[string][]workerEntry
	// at holds every HandleInternalAt route, served by internalAt.
	at         []Route
	internalAt *http.ServeMux
	// tools are the started modules' MCP tools, in start order.
	tools []toolEntry
	// routes are each started module's public routes, as registered.
	routes map[string][]Route
}

func newView() *view {
	return &view{
		caps: map[string]any{}, capBy: map[string]string{}, perms: rbac.NewRegistry(),
		public: map[string]*http.ServeMux{}, internal: map[string]*http.ServeMux{},
		hooks: map[string]map[modkit.Phase][]hookEntry{}, subs: map[string][]subEntry{},
		workers: map[string][]workerEntry{}, routes: map[string][]Route{},
	}
}

// Capability returns what a started module provides under a capability id.
func (h *Host) Capability(name string) (any, bool) {
	impl, ok := h.current().caps[name]
	return impl, ok
}

// Permissions is the permission registry of the module set.
func (h *Host) Permissions() *rbac.Registry {
	return h.current().perms
}

// New creates the host for the modules compiled into this binary. driver is
// the database driver name ("sqlite", "postgres" or "sqlserver").
func New(db *gorm.DB, driver string, log *slog.Logger) *Host {
	return NewWith(db, driver, log, modkit.Registered())
}

// NewWith creates a host for an explicit set of modules; tests use it to stand
// in for a different binary. Like modkit.Register, it panics on module names
// that are invalid or would share tables, and on modules whose resource
// handles clash in the identity provider.
func NewWith(db *gorm.DB, driver string, log *slog.Logger, mods []modkit.Module) *Host {
	h := &Host{
		db: db, driver: driver, log: log,
		mods: map[string]modkit.Module{}, manifests: map[string]modkit.Manifest{},
		v: newView(), running: map[string]*moduleWorkers{},
	}
	for _, m := range mods {
		mf := m.Manifest()
		if err := modkit.CheckName(mf.Name, h.names()); err != nil {
			panic(err.Error())
		}
		if err := checkReserved(mf); err != nil {
			panic(err.Error())
		}
		if err := checkResourceClash(mf, h.manifests); err != nil {
			panic("modhost: " + err.Error())
		}
		h.mods[mf.Name] = m
		h.manifests[mf.Name] = mf
	}
	return h
}

// checkReserved refuses a module named after a core permission resource.
func checkReserved(mf modkit.Manifest) error {
	if ns := mf.PermissionNamespace(); slices.Contains(rbac.ReservedResources(), ns) {
		return fmt.Errorf("modhost: module name %q is reserved for the core's %s:* permissions", mf.Name, ns)
	}
	return nil
}

func (h *Host) names() []string {
	out := make([]string, 0, len(h.mods))
	for n := range h.mods {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Modules lists the compiled-in modules, sorted.
func (h *Host) Modules() []string { return h.names() }

func (h *Host) current() *view {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.v
}

// Active lists the started modules in start order.
func (h *Host) Active() []string {
	return append([]string(nil), h.current().active...)
}

// On reports whether a module is on, as Boot was told.
func (h *Host) On(name string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return slices.Contains(h.on, name)
}

// ModuleState is a compiled-in module's name for people and whether it is on; an unknown module is reported by
// its name, off.
func (h *Host) ModuleState(name string) (displayName string, on bool) {
	displayName = name
	if mf, ok := h.manifests[name]; ok && mf.DisplayName != "" {
		displayName = mf.DisplayName
	}
	return displayName, h.On(name)
}

// Boot checks that the database is migrated for this binary, then starts the
// modules in on once each, and their workers once every one has started. An
// unknown module or a Start error stops it. A passive host only records on.
// Boot runs once per host; it never changes the schema: that is Migrate's job.
func (h *Host) Boot(ctx context.Context, on []string) error {
	on = slices.Clone(on)
	slices.Sort(on)
	on = slices.Compact(on)
	for _, n := range on {
		if _, ok := h.mods[n]; !ok {
			return fmt.Errorf("unknown module %q (known: %s)", n, strings.Join(h.names(), ", "))
		}
	}
	h.mu.Lock()
	if h.booted {
		h.mu.Unlock()
		return errors.New("modhost: Boot called twice")
	}
	h.booted = true
	h.on = on
	h.mu.Unlock()
	if err := h.CheckSchema(ctx); err != nil {
		return err
	}
	if h.Passive {
		return nil
	}
	h.workMu.Lock()
	h.runCtx = ctx
	h.workMu.Unlock()
	v, err := h.buildView(ctx, on)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.v = v
	h.mu.Unlock()
	rbac.SetCurrent(v.perms)
	h.log.Info("modhost:modules started", "on", v.active)
	h.publishCatalogs()
	h.startWorkers(v)
	go h.drain(ctx)
	return nil
}

// buildView registers what every compiled-in module declares (permissions,
// role grants and delete hooks), on or off, then starts the modules in on, in
// name order, into a new snapshot. The first error stops it.
func (h *Host) buildView(ctx context.Context, on []string) (*view, error) {
	v := h.seedCore(newView())
	for _, name := range h.names() {
		mf := h.manifests[name]
		if err := checkManifest(mf); err != nil {
			return nil, fmt.Errorf("module %q: %w", name, err)
		}
		if err := checkManaged(mf, h.deps().Managed); err != nil {
			return nil, fmt.Errorf("module %q: %w", name, err)
		}
		if err := declare(v.perms, mf); err != nil {
			return nil, fmt.Errorf("module %q: %w", name, err)
		}
		for _, t := range mf.Subscribes {
			if !h.knownEvent(t) {
				return nil, fmt.Errorf("module %q: Subscribes: no core event, module manifest or capability contract declares %q", name, t)
			}
		}
		if err := h.registerDeleteHooks(name, v); err != nil {
			return nil, fmt.Errorf("module %q: delete hooks: %w", name, err)
		}
	}
	for _, t := range modkit.ContractTopics() {
		mf, ok := h.manifests[strings.SplitN(t, ".", 2)[0]]
		if !ok {
			continue
		}
		if _, ok := mf.Event(t); !ok {
			return nil, fmt.Errorf("module %q does not declare %q, which a capability contract names as its event", mf.Name, t)
		}
	}
	for _, name := range on {
		if err := h.activate(ctx, name, v); err != nil {
			return nil, fmt.Errorf("module %q: start: %w", name, err)
		}
		v.active = append(v.active, name)
	}
	return v, nil
}

// activate runs one module's Start against the snapshot being built. A module
// that uses a Runtime feature this core does not implement yet fails to start.
func (h *Host) activate(ctx context.Context, name string, v *view) error {
	mf := h.manifests[name]
	if mf.CoreAPI != modkit.CoreAPIVersion {
		return fmt.Errorf("targets core API v%d, this core implements v%d", mf.CoreAPI, modkit.CoreAPIVersion)
	}
	if err := checkWorkloads(mf); err != nil {
		return err
	}
	rt := h.runtime(name, v)
	rt.building.Store(true)
	err := h.mods[name].Start(ctx, rt)
	rt.building.Store(false)
	if err == nil {
		err = rt.err()
	}
	if err == nil {
		err = h.commit(rt, v)
	}
	return err
}

// commit adds what a module registered during a successful Start to the
// snapshot: its permissions, routes and subscriptions. Nothing is
// added unless all of it is accepted.
func (h *Host) commit(rt *runtime, v *view) error {
	name := rt.name
	if err := checkEndpoints(rt.mf, rt.internal); err != nil {
		return err
	}
	for _, t := range rt.mf.Subscribes {
		if !slices.ContainsFunc(rt.subs, func(s subEntry) bool { return s.event == t }) {
			return fmt.Errorf("module %q lists %q in Subscribes but did not subscribe to it in Start", name, t)
		}
	}
	d := h.deps()
	var pub, internal *http.ServeMux
	if d.Mount != nil && len(rt.routes) > 0 {
		var err error
		if pub, err = mountPublic(d.Mount, rt.routes); err != nil {
			return err
		}
	}
	if len(rt.internal) > 0 || len(rt.webhooks) > 0 {
		var err error
		if internal, err = h.mountInternal(name, rt.internal, rt.webhooks, d.MountInternal); err != nil {
			return err
		}
	}
	var at *http.ServeMux
	if len(rt.at) > 0 {
		var err error
		if at, err = mountInternalAt(d.MountInternal, append(slices.Clone(v.at), rt.at...)); err != nil {
			return err
		}
	}
	for _, t := range rt.tools {
		for _, other := range v.tools {
			if other.tool.Name == t.tool.Name {
				return fmt.Errorf("MCP tool %s is already added by %s", t.tool.Name, other.module)
			}
		}
	}
	if at != nil {
		v.at, v.internalAt = append(v.at, rt.at...), at
	}
	v.tools = append(v.tools, rt.tools...)
	if len(rt.routes) > 0 {
		v.routes[name] = rt.routes
	}
	if pub != nil {
		v.public[name] = pub
	}
	if internal != nil {
		v.internal[name] = internal
	}
	for _, s := range rt.subs {
		v.subs[s.event] = append(v.subs[s.event], s)
	}
	if len(rt.workers) > 0 {
		v.workers[name] = rt.workers
	}
	return nil
}

// ---- listing ----

// ModuleInfo describes one compiled-in module.
type ModuleInfo struct {
	modkit.Manifest
	// On is true when amp.yaml (or AMP_MODULES) turns the module on.
	On bool `json:"on"`
	// Started is true when the module started in this process.
	Started bool `json:"started"`
}

// List describes every module compiled into the binary.
func (h *Host) List() []ModuleInfo {
	v := h.current()
	out := make([]ModuleInfo, 0, len(h.mods))
	for _, name := range h.names() {
		out = append(out, ModuleInfo{Manifest: h.manifests[name], On: h.On(name), Started: slices.Contains(v.active, name)})
	}
	return out
}
