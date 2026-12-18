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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/vault/vaulttest"
)

// configured is replica with the host's settings changed; the test boots it.
func configured(t *testing.T, ctx context.Context, d database, mods []modkit.Module, set func(*modhost.Host)) *modhost.Host {
	t.Helper()
	g := d.open(t)
	closeAtCleanup(t, g)
	require.NoError(t, migrate.ApplyAll(ctx, g, d.driver, mods))
	h := modhost.NewWith(g, d.driver, quiet, mods)
	set(h)
	return h
}

// booted is replica, with its database closed before the test's temporary
// directory is removed, so the host's workers cannot write to it meanwhile.
func booted(t *testing.T, ctx context.Context, d database, mods []modkit.Module) (*modhost.Host, *gorm.DB) {
	t.Helper()
	h, g := replica(t, ctx, d, mods)
	closeAtCleanup(t, g)
	return h, g
}

func closeAtCleanup(t *testing.T, g *gorm.DB) {
	t.Helper()
	t.Cleanup(func() {
		sqlDB, err := g.DB()
		if err != nil {
			return
		}
		_ = sqlDB.Close()
		// Close does not wait for connections in use: a host goroutine's last
		// query closes its connection later, and SQLite then removes its WAL
		// files while the test's temporary directory is being deleted.
		deadline := time.Now().Add(5 * time.Second)
		for sqlDB.Stats().OpenConnections > 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	})
}

// counter is a worker that counts its runs and how many copies are running.
type counter struct{ runs, running atomic.Int32 }

func (c *counter) work(ctx context.Context) error {
	c.runs.Add(1)
	c.running.Add(1)
	defer c.running.Add(-1)
	<-ctx.Done()
	return nil
}

func TestWorkersFollowTheModule(t *testing.T) { eachDatabase(t, workersFollowTheModule) }

func workersFollowTheModule(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var c counter
	var flaky atomic.Int32
	worker := &testModule{manifest: manifest("t-work"), start: func(rt modkit.Runtime) error {
		rt.Go("count", c.work)
		rt.Go("flaky", func(context.Context) error {
			if flaky.Add(1) < 3 {
				return errors.New("failing on purpose")
			}
			panic("and once more")
		})
		return nil
	}}
	other := &testModule{manifest: manifest("t-other")}
	h := configured(t, ctx, d, []modkit.Module{worker, other}, func(h *modhost.Host) { h.WorkerRetryBase = 10 * time.Millisecond })
	defer h.StopWorkers()

	installAll(t, h, "t-work")
	waitFor(t, "the worker to start", func() bool { return c.running.Load() == 1 })
	waitFor(t, "the failing worker to be restarted", func() bool { return flaky.Load() >= 4 })
	assert.EqualValues(t, 1, c.runs.Load())

	h.StopWorkers()
	assert.Zero(t, c.running.Load(), "stopping the server stops the workers")
}

func TestWorkerThatIgnoresCancelIsAbandoned(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	m := &testModule{manifest: manifest("t-stuck"), start: func(rt modkit.Runtime) error {
		rt.Go("stuck", func(context.Context) error {
			<-release
			return nil
		})
		return nil
	}}
	h := configured(t, ctx, databases(t)[0], []modkit.Module{m}, func(h *modhost.Host) { h.WorkerDrainTimeout = 50 * time.Millisecond })
	installAll(t, h, "t-stuck")
	start := time.Now()
	h.StopWorkers()
	assert.Less(t, time.Since(start), 2*time.Second, "a stuck worker holds a stop no longer than the drain timeout")
}

func TestPassiveHostRunsNoWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var c counter
	m := &testModule{manifest: manifest("t-work"), start: func(rt modkit.Runtime) error {
		rt.Go("count", c.work)
		return nil
	}}
	p := configured(t, ctx, databases(t)[0], []modkit.Module{m}, func(h *modhost.Host) { h.Passive = true })
	installAll(t, p, "t-work")
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, c.runs.Load(), "a CLI command does not run a module's workers")
}

// A host told to run no workers still activates the module, as a test server
// does whose database other tests share.
func TestHostWithoutWorkersActivatesTheModule(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var c counter
	var activated atomic.Bool
	m := &testModule{manifest: manifest("t-work"), start: func(rt modkit.Runtime) error {
		activated.Store(true)
		rt.Go("count", c.work)
		return nil
	}}
	h := configured(t, ctx, databases(t)[0], []modkit.Module{m}, func(h *modhost.Host) { h.NoWorkers = true })
	installAll(t, h, "t-work")
	time.Sleep(50 * time.Millisecond)
	assert.True(t, activated.Load(), "the module is active")
	assert.Zero(t, c.runs.Load(), "its workers do not run")
}

func toolModule(name, tool string) *testModule {
	mf := manifest(name)
	mf.Permissions = []modkit.Permission{{Name: "use"}}
	return &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
		rt.MCPTool(modkit.MCPTool{Name: tool, Description: "A tool", ReadOnly: true}, "use",
			func(context.Context, json.RawMessage) (any, error) { return "ok", nil })
		return nil
	}}
}

func TestMCPToolsFollowTheModule(t *testing.T) { eachDatabase(t, mcpToolsFollowTheModule) }

func mcpToolsFollowTheModule(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mods := []modkit.Module{
		toolModule("t-tool", "t_tool_run"), toolModule("t-tool2", "t_tool_run"), toolModule("t-a-tool", "t_tool_run"),
	}
	h, g := booted(t, ctx, d, mods)
	installAll(t, h, "t-tool")
	tools := h.MCPTools()
	require.Len(t, tools, 1)
	assert.Equal(t, "t_tool_run", tools[0].Tool.Name)
	assert.EqualValues(t, "t_tool:use", tools[0].Permission)
	assert.Equal(t, "t_tool:use", tools[0].Action, "the permission names the audit action")

	for _, on := range [][]string{{"t-tool", "t-tool2"}, {"t-a-tool", "t-tool"}} {
		err := modhost.NewWith(g, d.driver, quiet, mods).Boot(ctx, on)
		require.Error(t, err, "two modules that are on cannot add a tool of the same name: %v", on)
	}
	off := modhost.NewWith(g, d.driver, quiet, mods)
	require.NoError(t, off.Boot(ctx, nil))
	assert.Empty(t, off.MCPTools(), "a module that is off adds no tools")
}

func TestMCPToolPermissionDeniedNamesTheScope(t *testing.T) {
	eachDatabase(t, mcpToolPermissionDeniedNamesTheScope)
}

// A tool's modkit.PermissionDenied reaches the core with the permission named in full, as its scopes name it; a
// refusal for a permission the module does not have is no denial.
func mcpToolPermissionDeniedNamesTheScope(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mf := manifest("t-deny")
	mf.Permissions = []modkit.Permission{{Name: "use"}, {Name: "stamp"}}
	m := &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
		rt.MCPTool(modkit.MCPTool{Name: "t_deny_run", Description: "A tool", ReadOnly: true}, "use",
			func(_ context.Context, args json.RawMessage) (any, error) {
				perm := "stamp"
				if string(args) == `"unknown"` {
					perm = "nonesuch"
				}
				return nil, &modkit.PermissionDenied{Permission: perm, Message: "needs " + perm}
			})
		return nil
	}}
	h, _ := booted(t, ctx, d, []modkit.Module{m})
	installAll(t, h, "t-deny")
	tools := h.MCPTools()
	require.Len(t, tools, 1)

	_, err := tools[0].Handler(ctx, json.RawMessage(`{}`))
	var denied *modkit.PermissionDenied
	require.ErrorAs(t, err, &denied)
	assert.Equal(t, "t_deny:stamp", denied.Permission)
	assert.Equal(t, "needs stamp", denied.Message)

	_, err = tools[0].Handler(ctx, json.RawMessage(`"unknown"`))
	require.Error(t, err)
	assert.NotErrorAs(t, err, &denied, "a permission the module does not have is reported as an error")
}

func TestProjectFinalizeCanRefuse(t *testing.T) { eachDatabase(t, projectFinalizeCanRefuse) }

func projectFinalizeCanRefuse(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var refuse atomic.Bool
	m := &withDeleteHooks{testModule: testModule{manifest: manifest("t-proj")}, hooks: func(h modkit.Hooks) {
		h.OnDelete(modkit.ResourceProject, modkit.Finalize, func(_ context.Context, req modkit.HookRequest) error {
			// A write the refusal must undo.
			if err := req.Tx.Exec(`UPDATE schema_migrations SET checksum = checksum WHERE component = 'core'`).Error; err != nil {
				return err
			}
			if refuse.Load() {
				return &modkit.Error{Status: http.StatusConflict, Message: "still in use"}
			}
			return nil
		})
	}}
	h, g := booted(t, ctx, d, []modkit.Module{m})
	installAll(t, h)
	req := modkit.HookRequest{Action: modkit.ActionDelete, ID: uuid.NewString()}

	refuse.Store(true)
	err := inTx(g, func(tx *gorm.DB) error {
		return h.Begin(ctx, modkit.ResourceProject).Run(ctx, tx, modkit.Finalize, req)
	})
	var refused *modkit.Error
	require.ErrorAs(t, err, &refused, "a project finalize hook's error rolls the delete back")
	assert.Equal(t, http.StatusConflict, refused.Status)

	refuse.Store(false)
	require.NoError(t, inTx(g, func(tx *gorm.DB) error {
		return h.Begin(ctx, modkit.ResourceProject).Run(ctx, tx, modkit.Finalize, req)
	}))
}

// secretsModule stores secrets through rt.Secrets() from its exported fields.
type secretsModule struct {
	*testModule
	// The host may activate the module again from its reload goroutine while
	// the test reads the runtime.
	rt atomic.Pointer[modkit.Runtime]
}

func newSecretsModule(name string) *secretsModule {
	s := &secretsModule{}
	s.testModule = &testModule{manifest: manifest(name), start: func(rt modkit.Runtime) error {
		s.rt.Store(&rt)
		return nil
	}}
	return s
}

func (s *secretsModule) runtime() modkit.Runtime { return *s.rt.Load() }

func TestSecretsStayInTheModule(t *testing.T) { eachDatabase(t, secretsStayInTheModule) }

func secretsStayInTheModule(t *testing.T, d database) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := newSecretsModule("t-sa"), newSecretsModule("t-sb")
	h, g := booted(t, ctx, d, []modkit.Module{a, b})
	h.Attach(modhost.Deps{Secrets: repositories.NewModuleSecretStore(g, repositories.NewSecretStore(vaulttest.Local(t)))})
	installAll(t, h, "t-sa", "t-sb")

	org := uuid.NewString()

	sa, sb := a.runtime().Secrets(), b.runtime().Secrets()
	versions, ok := sa.(modkit.SecretVersioner)
	require.True(t, ok, "module secrets report their stored versions")
	_, err := versions.Version(ctx, org, "providers/p1/api-key")
	require.ErrorIs(t, err, modkit.ErrNotFound, "no version before the first Put")
	require.NoError(t, sa.Put(ctx, org, "providers/p1/api-key", "s3cret"))
	first, err := versions.Version(ctx, org, "providers/p1/api-key")
	require.NoError(t, err)
	require.NoError(t, sa.Put(ctx, org, "providers/p1/api-key", "s3cret-2"), "a second Put replaces the value")
	second, err := versions.Version(ctx, org, "providers/p1/api-key")
	require.NoError(t, err)
	assert.NotEqual(t, first, second, "each Put is a new version")
	_, err = sb.(modkit.SecretVersioner).Version(ctx, org, "providers/p1/api-key")
	require.ErrorIs(t, err, modkit.ErrNotFound, "another module cannot see its version")
	_, err = versions.Version(modkit.WithOrgID(ctx, uuid.NewString()), org, "providers/p1/api-key")
	require.ErrorIs(t, err, modkit.ErrNotFound, "nor a request of another organization")
	got, err := sa.Get(ctx, org, "providers/p1/api-key")
	require.NoError(t, err)
	assert.Equal(t, "s3cret-2", got)

	_, err = sb.Get(ctx, org, "providers/p1/api-key")
	require.ErrorIs(t, err, modkit.ErrNotFound, "another module cannot read the secret at the same path")
	require.NoError(t, sb.Delete(ctx, org, "providers/p1/api-key"))
	_, err = sa.Get(ctx, org, "providers/p1/api-key")
	require.NoError(t, err, "nor delete it")

	assert.EqualValues(t, 1, count(t, g, `SELECT count(*) FROM secrets WHERE owner_kind = ? AND org_id = ?`, "mod:t-sa", org))
	assert.Zero(t, count(t, g, `SELECT count(*) FROM secrets WHERE org_id = ? AND ciphertext = ?`, org, []byte("s3cret-2")),
		"values are stored encrypted")

	_, err = sa.Get(modkit.WithOrgID(ctx, uuid.NewString()), org, "providers/p1/api-key")
	require.ErrorIs(t, err, modkit.ErrNotFound, "a request of another organization does not reach it")
	for _, bad := range []string{"", "../core", "a//b", "a/./b", "/abs", "white space", strings.Repeat("x", 300)} {
		require.Error(t, sa.Put(ctx, org, bad, "v"), "path %q", bad)
	}
	require.Error(t, sa.Put(ctx, org, "empty", ""))

	rolledBack := errors.New("roll back")
	err = g.Transaction(func(tx *gorm.DB) error {
		if err := sa.In(tx).Put(ctx, org, "in-tx", "v"); err != nil {
			return err
		}
		return rolledBack
	})
	require.ErrorIs(t, err, rolledBack)
	_, err = sa.Get(ctx, org, "in-tx")
	require.ErrorIs(t, err, modkit.ErrNotFound, "a write through In rolls back with the transaction")

	require.NoError(t, sa.Delete(ctx, org, "providers/p1/api-key"))
	_, err = sa.Get(ctx, org, "providers/p1/api-key")
	require.ErrorIs(t, err, modkit.ErrNotFound)
}

func TestHandleInternalAt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mf := manifest("t-at")
	mf.AuditActions = []modkit.AuditAction{{Name: "sync"}}
	m := &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
		rt.HandleInternalAt(http.MethodGet, "/api/internal/v1/things/{id}", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(r.PathValue("id")))
		})
		rt.HandleInternalAt(http.MethodPost, "/api/internal/v1/things", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		}, modkit.Audit("sync"))
		return nil
	}}
	clash := &testModule{manifest: manifest("t-clash"), start: func(rt modkit.Runtime) error {
		rt.HandleInternalAt(http.MethodGet, "/api/internal/v1/things/{id}", func(http.ResponseWriter, *http.Request) {})
		return nil
	}}
	mods := []modkit.Module{m, clash}
	h, g := booted(t, ctx, databases(t)[0], mods)
	serve := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeInternalAt().ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}
	installAll(t, h, "t-at")
	rec := serve(http.MethodGet, "/things/7")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "7", rec.Body.String())
	assert.Equal(t, http.StatusAccepted, serve(http.MethodPost, "/things").Code)

	err := modhost.NewWith(g, "sqlite", quiet, mods).Boot(ctx, []string{"t-at", "t-clash"})
	require.Error(t, err, "two modules cannot claim one internal path")

	off := modhost.NewWith(g, "sqlite", quiet, mods)
	require.NoError(t, off.Boot(ctx, nil))
	rec = httptest.NewRecorder()
	off.ServeInternalAt().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/things/7", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code, "not served while its module is off")
}

func TestRouteOptions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer audit.SetModuleActions(nil)
	mf := manifest("t-opt")
	mf.DisplayName = "Options"
	mf.Permissions = []modkit.Permission{{Name: "key:manage"}}
	mf.AuditActions = []modkit.AuditAction{{Name: "key:rotate", Class: "credential"}, {Name: "key:list", Class: "credential", Severity: "warning"}}
	ok := func(http.ResponseWriter, *http.Request) {}
	m := &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
		rt.Handle(http.MethodPost, "/keys/{id}/rotate", "key:manage", ok, modkit.Audit("key:rotate"))
		rt.Handle(http.MethodGet, "/keys", "key:manage", ok, modkit.Audit("key:list"))
		rt.Handle(http.MethodGet, "/plain", "", ok)
		return nil
	}}
	var mounted []modhost.Route
	h, _ := booted(t, ctx, databases(t)[0], []modkit.Module{m})
	h.Attach(modhost.Deps{Mount: func(mux *http.ServeMux, r modhost.Route) {
		mounted = append(mounted, r)
		mux.HandleFunc(r.Pattern(), r.Handler)
	}})
	installAll(t, h, "t-opt")
	byPath := map[string]modhost.Route{}
	for _, r := range mounted {
		byPath[r.Path] = r
	}
	rotate := byPath["/keys/{id}/rotate"]
	assert.Equal(t, "t_opt:key:rotate", rotate.AuditAction)
	assert.True(t, byPath["/keys"].AuditRead, "Audit on a read records the read")
	assert.Equal(t, "t_opt:key:list", byPath["/keys"].AuditAction)
	assert.Empty(t, byPath["/plain"].AuditAction)
	var listed []string
	for _, r := range h.Routes("t-opt") {
		listed = append(listed, r.Pattern())
	}
	assert.Equal(t, []string{"POST /keys/{id}/rotate", "GET /keys", "GET /plain"}, listed)

	assert.Equal(t, audit.ClassCredential, audit.Action("t_opt:key:rotate").Class())
	assert.Equal(t, audit.SeverityCritical, audit.Action("t_opt:key:rotate").Severity())
	assert.Equal(t, audit.SeverityWarning, audit.Action("t_opt:key:list").Severity())
}

func TestRegistrationsThatFailActivationG1(t *testing.T) {
	ok := func(http.ResponseWriter, *http.Request) {}
	tool := func(context.Context, json.RawMessage) (any, error) { return "ok", nil }
	cases := map[string]func(rt modkit.Runtime){
		"unknown audit action":      func(rt modkit.Runtime) { rt.Handle(http.MethodGet, "/x", "", ok, modkit.Audit("nope")) },
		"worker without a name":     func(rt modkit.Runtime) { rt.Go("", func(context.Context) error { return nil }) },
		"worker twice":              func(rt modkit.Runtime) { w := func(context.Context) error { return nil }; rt.Go("w", w); rt.Go("w", w) },
		"tool without a permission": func(rt modkit.Runtime) { rt.MCPTool(modkit.MCPTool{Name: "t_x", Description: "x"}, "", tool) },
		"tool with a bad name":      func(rt modkit.Runtime) { rt.MCPTool(modkit.MCPTool{Name: "Bad-Name", Description: "x"}, "p", tool) },
		"tool with a bad schema": func(rt modkit.Runtime) {
			rt.MCPTool(modkit.MCPTool{Name: "t_x", Description: "x", InputSchema: json.RawMessage(`[]`)}, "p", tool)
		},
		"internal-at outside the internal API": func(rt modkit.Runtime) {
			rt.HandleInternalAt(http.MethodGet, "/api/v1/x", ok)
		},
		"internal-at on a core path": func(rt modkit.Runtime) {
			rt.HandleInternalAt(http.MethodPost, "/api/internal/v1/workloads/heartbeat", ok, modkit.Audit("act"))
		},
		"internal-at under module routes": func(rt modkit.Runtime) {
			rt.HandleInternalAt(http.MethodGet, "/api/internal/v1/m/t-bad/x", ok)
		},
		"internal-at write without an audit action": func(rt modkit.Runtime) {
			rt.HandleInternalAt(http.MethodPost, "/api/internal/v1/x", ok)
		},
		"also-requires an unknown permission": func(rt modkit.Runtime) {
			rt.Handle(http.MethodPost, "/x", "p", ok, modkit.AlsoRequires("nope"))
		},
		"any-permission beside a permission": func(rt modkit.Runtime) {
			rt.Handle(http.MethodGet, "/x", "p", ok, modkit.AnyPermission("p"))
		},
		"any-permission write without an audit action": func(rt modkit.Runtime) {
			rt.Handle(http.MethodPost, "/x", "", ok, modkit.AnyPermission("p"))
		},
		"platform-admin on an org path": func(rt modkit.Runtime) {
			rt.Handle(http.MethodGet, "/orgs/{orgName}/x", "p", ok, modkit.PlatformAdmin())
		},
		"platform-admin on a workload route": func(rt modkit.Runtime) {
			rt.HandleInternal(http.MethodGet, "/x", "s", ok, modkit.PlatformAdmin())
		},
		"org override on a workload route": func(rt modkit.Runtime) {
			rt.HandleInternal(http.MethodGet, "/orgs/{orgName}/x", "s", ok, modkit.AllowOrgOverride())
		},
		"webhook write without an audit action": func(rt modkit.Runtime) {
			rt.HandleWebhook(http.MethodPost, "/events", ok)
		},
		"platform-admin on a webhook": func(rt modkit.Runtime) {
			rt.HandleWebhook(http.MethodPost, "/events", ok, modkit.Audit("act"), modkit.PlatformAdmin())
		},
		"also-requires on a webhook": func(rt modkit.Runtime) {
			rt.HandleWebhook(http.MethodPost, "/events", ok, modkit.Audit("act"), modkit.AlsoRequires("p"))
		},
		"org override on a webhook": func(rt modkit.Runtime) {
			rt.HandleWebhook(http.MethodPost, "/orgs/{orgName}/events", ok, modkit.Audit("act"), modkit.AllowOrgOverride())
		},
		"webhook with no handler": func(rt modkit.Runtime) {
			rt.HandleWebhook(http.MethodPost, "/events", nil, modkit.Audit("act"))
		},
	}
	for name, register := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mf := manifest("t-bad")
			mf.Permissions = []modkit.Permission{{Name: "p"}}
			mf.AuditActions = []modkit.AuditAction{{Name: "act"}}
			mf.Events = []modkit.EventType{{Name: "t-bad.quiet"}}
			m := &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
				register(rt)
				return nil
			}}
			h, _ := booted(t, ctx, databases(t)[0], []modkit.Module{m})
			require.Error(t, h.Boot(ctx, []string{"t-bad"}))
			assert.Empty(t, h.Active())
		})
	}
	bad := map[string]func(*modkit.Manifest){
		"audit action with a bad name": func(mf *modkit.Manifest) { mf.AuditActions = []modkit.AuditAction{{Name: "Bad Name"}} },
		"audit action of no class":     func(mf *modkit.Manifest) { mf.AuditActions = []modkit.AuditAction{{Name: "a", Class: "fun"}} },
		"event of another module":      func(mf *modkit.Manifest) { mf.Events = []modkit.EventType{{Name: "core.thing"}} },
	}
	for name, change := range bad {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mf := manifest("t-bad")
			change(&mf)
			h, _ := booted(t, ctx, databases(t)[0], []modkit.Module{&testModule{manifest: mf}})
			require.Error(t, h.Boot(ctx, []string{"t-bad"}))
		})
	}
}

// A manifest lists only the events modules handle; a webhook type is declared
// once, in the API spec, so a manifest naming one is refused.
func TestManifestRefusesASpecEventType(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mf := manifest("ai-gateway")
	mf.Events = []modkit.EventType{{Name: "ai-gateway.gateway.created"}}
	h, _ := booted(t, ctx, databases(t)[0], []modkit.Module{&testModule{manifest: mf}})
	assert.ErrorContains(t, h.Boot(ctx, nil), "declared in the API spec")
}

// internalAtUsers are the modules allowed to call Runtime.HandleInternalAt: the
// observability module for good, the AI Gateway until its controllers can
// register as workloads (wso2/agent-manager#2493). A new caller fails this test.
var internalAtUsers = map[string]bool{
	"aigateway":     true, // its controller API at /api/internal/v1
	"observability": true, // its plane's WebSocket at /api/internal/v1/ws/observability/connect, checked with Runtime.CheckIn
}

// webhookUsers are the modules allowed to call Runtime.HandleWebhook, whose routes the core doesn't
// authenticate: each handler must verify its sender's signature. A new caller fails this test, so adding one
// is a reviewed decision.
var webhookUsers = map[string]bool{
	// The developer portal's plan and subscription webhook at /m/ai-hub/webhooks/events: the portal signs each
	// delivery with a shared secret (HMAC-SHA256) and can't present a workload token.
	"aihub": true,
}

func TestHandleWebhookUsers(t *testing.T) {
	root := filepath.Join("..", "..", "modules")
	found := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(src), "HandleWebhook(") {
			rel, _ := filepath.Rel(root, path)
			found[strings.Split(filepath.ToSlash(rel), "/")[0]] = true
		}
		return nil
	})
	require.NoError(t, err)
	for dir := range found {
		assert.True(t, webhookUsers[dir], "modules/%s calls HandleWebhook: list it in webhookUsers, with why its sender can't use a workload token", dir)
	}
	for dir := range webhookUsers {
		assert.True(t, found[dir], "modules/%s no longer calls HandleWebhook: drop it from webhookUsers", dir)
	}
}

// TestWebhooks serves a module's webhook on the internal server without a workload token, and answers
// module_inactive while the module is off, as its workload routes do.
func TestWebhooks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mf := manifest("t-hook")
	mf.AuditActions = []modkit.AuditAction{{Name: "sync"}}
	m := &testModule{manifest: mf, start: func(rt modkit.Runtime) error {
		rt.HandleWebhook(http.MethodPost, "/events", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Signature") != "good" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
		}, modkit.Audit("sync"))
		return nil
	}}
	h, g := booted(t, ctx, databases(t)[0], []modkit.Module{m})
	installAll(t, h, "t-hook")
	srv := h.ServeInternal()
	post := func(signature string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/m/t-hook/webhooks/events", strings.NewReader("{}"))
		req.Header.Set("X-Signature", signature)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	t.Run("the handler authenticates the sender; the core asks for no token", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, post("good").Code)
		assert.Equal(t, http.StatusUnauthorized, post("bad").Code)
	})

	t.Run("a route outside the module's webhooks is not served", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/m/t-hook/webhooks/other", nil))
		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("while the module is off it answers module_inactive", func(t *testing.T) {
		off := modhost.NewWith(g, "sqlite", quiet, []modkit.Module{m})
		require.NoError(t, off.Boot(ctx, nil))
		rec := httptest.NewRecorder()
		off.ServeInternal().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/m/t-hook/webhooks/events", nil))
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Contains(t, rec.Body.String(), modhost.ErrModuleInactive)
	})
}

func TestHandleInternalAtUsers(t *testing.T) {
	root := filepath.Join("..", "..", "modules")
	found := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(src), "HandleInternalAt(") {
			rel, _ := filepath.Rel(root, path)
			found[strings.Split(filepath.ToSlash(rel), "/")[0]] = true
		}
		return nil
	})
	require.NoError(t, err)
	for dir := range found {
		assert.True(t, internalAtUsers[dir], "modules/%s calls HandleInternalAt, which only the modules in internalAtUsers may", dir)
	}
	for dir := range internalAtUsers {
		assert.True(t, found[dir], "modules/%s no longer calls HandleInternalAt: drop it from internalAtUsers", dir)
	}
}
