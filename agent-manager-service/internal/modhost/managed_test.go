//go:build integration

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

package modhost

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/internal/managed"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/vault"
	"github.com/wso2/agent-manager/agent-manager-service/vault/vaulttest"
)

// unitFixture is a module's bound managed resources over the integration database, and an organization.
type unitFixture struct {
	m         managedResources
	ou        string
	ctx       context.Context
	providers repositories.LLMProviderRepository
}

func newUnitFixture(t *testing.T, module string, manages ...string) *unitFixture {
	t.Helper()
	return newUnitFixtureWithSecrets(t, repositories.NewSecretStore(vaulttest.Local(t)), module, manages...)
}

func newUnitFixtureWithSecrets(t *testing.T, secrets *repositories.SecretStore, module string, manages ...string) *unitFixture {
	t.Helper()
	gdb := db.GetDB()
	tmplRepo := repositories.NewLLMProviderTemplateRepo(gdb)
	provRepo := repositories.NewLLMProviderRepo(gdb, secrets)
	srvRepo := repositories.NewMCPServerRepo(gdb, secrets)
	templates := services.NewLLMProviderTemplateService(tmplRepo)
	endpointRepo := repositories.NewModelEndpointRepo(gdb)
	writer := managed.NewService(gdb, templates, services.NewLLMProviderService(provRepo, templates),
		services.NewMCPServerService(srvRepo, nil), tmplRepo, provRepo, srvRepo,
		services.NewModelService(repositories.NewModelRepo(gdb), endpointRepo), endpointRepo,
		repositories.NewModelRepo(gdb))
	if len(manages) == 0 {
		manages = writer.Kinds()
	}
	ou := dbtest.Org(t, gdb)
	return &unitFixture{
		m: managedResources{
			db: gdb, driver: gdb.Name(), module: module, manages: manages, writer: writer,
			core: repositories.NewCoreReadAPI(gdb, secrets, nil),
		},
		ou: ou, ctx: modkit.WithOrgID(context.Background(), ou), providers: provRepo,
	}
}

func provider(handle string) managedv1.Item[managedv1.Provider] {
	key := "sk-1"
	return managedv1.Item[managedv1.Provider]{Revision: 1, SourceLabel: "prod-eu", Spec: managedv1.Provider{
		Handle: handle, DisplayName: handle, Template: "openai",
		Main: &managedv1.Endpoint{URL: "https://api.openai.com/v1", AuthType: "api-key", AuthHeader: "Authorization", Credential: &key},
	}}
}

// moduleRow stands for a row the module writes in u.Tx(): an environment, which any test may create.
func moduleRow(tx *gorm.DB, ou, name string) error {
	now := dbx.Now()
	return tx.Create(&models.Environment{
		ID: uuid.New(), OrgID: uuid.MustParse(ou), Name: name, DisplayName: name, CreatedAt: now, UpdatedAt: now,
	}).Error
}

func (f *unitFixture) has(t *testing.T, handle, env string) (provider, managedRow, envRow bool) {
	t.Helper()
	gdb := db.GetDB()
	_, err := f.providers.Get(context.Background(), f.ou, handle)
	provider = err == nil
	var n int64
	require.NoError(t, gdb.Model(&models.ManagedResource{}).Where("org_id = ?", f.ou).Count(&n).Error)
	managedRow = n > 0
	require.NoError(t, gdb.Model(&models.Environment{}).Where("org_id = ? AND name = ?", f.ou, env).Count(&n).Error)
	envRow = n > 0
	return
}

func TestDoCommitsCoreAndModuleRowsTogether(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	err := f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		res, err := managedv1.Apply(u, managedv1.LLMProvider, provider("p"))
		if err != nil {
			return err
		}
		assert.Equal(t, modkit.OutcomeCreated, res.Outcome)
		return moduleRow(u.Tx(), f.ou, "gw-config")
	})
	require.NoError(t, err)
	p, m, e := f.has(t, "p", "gw-config")
	assert.True(t, p && m && e, "provider %v, managed record %v, module row %v", p, m, e)
}

func TestDoRollsBackEverythingWhenFnFails(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	boom := errors.New("boom")
	err := f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		if _, err := managedv1.Apply(u, managedv1.LLMProvider, provider("p")); err != nil {
			return err
		}
		if err := moduleRow(u.Tx(), f.ou, "gw-config"); err != nil {
			return err
		}
		return boom
	})
	require.ErrorIs(t, err, boom)
	p, m, e := f.has(t, "p", "gw-config")
	assert.False(t, p || m || e, "provider %v, managed record %v, module row %v", p, m, e)
}

func TestDoRollsBackOnPanicAndDeadline(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	err := f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		_, _ = managedv1.Apply(u, managedv1.LLMProvider, provider("panicked"))
		panic("module bug")
	})
	require.ErrorContains(t, err, "panic: module bug")
	err = f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		_, _ = managedv1.Apply(u, managedv1.LLMProvider, provider("slow"))
		<-ctx.Done()
		time.Sleep(100 * time.Millisecond)
		return nil
	})
	require.ErrorContains(t, err, "did not finish in time")
	for _, h := range []string{"panicked", "slow"} {
		p, _, _ := f.has(t, h, "none")
		assert.False(t, p, h)
	}
}

func TestDoSwallowedClashLeavesNothingHalfWritten(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	_, err := f.providers.Create(context.Background(), f.ou, repositories.LLMProviderInput{
		Handle: "users", DisplayName: "Users", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1"}},
	})
	require.NoError(t, err)
	err = f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		_, err := managedv1.Apply(u, managedv1.LLMProvider, provider("users"))
		var clash *modkit.ClashError
		require.ErrorAs(t, err, &clash)
		return moduleRow(u.Tx(), f.ou, "clash-status") // the unit is still usable
	})
	require.NoError(t, err)
	got, err := f.providers.Get(context.Background(), f.ou, "users")
	require.NoError(t, err)
	assert.Equal(t, "Users", got.DisplayName, "the user's row is untouched")
	_, m, e := f.has(t, "users", "clash-status")
	assert.False(t, m)
	assert.True(t, e)
}

func TestDoRefusals(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway", models.ManagedKindMCPServer)
	ran := false
	fn := func(context.Context, modkit.ManagedTx) error { ran = true; return nil }
	require.ErrorIs(t, f.m.Do(context.Background(), fn), errManagedNoOrg)
	require.ErrorIs(t, f.m.Do(withHookTx(f.ctx, nil), fn), errManagedInHook)
	assert.False(t, ran)
	err := f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		_, err := managedv1.Apply(u, managedv1.LLMProvider, provider("p"))
		return err
	})
	require.ErrorIs(t, err, modkit.ErrManagedUndeclared)
	_, err = f.m.List(f.ctx, models.ManagedKindLLMProvider)
	require.ErrorIs(t, err, modkit.ErrManagedUndeclared)
}

func TestDoRetriesTheWholeUnit(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	var runs atomic.Int32
	err := f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		if _, err := managedv1.Apply(u, managedv1.LLMProvider, provider("retried")); err != nil {
			return err
		}
		if runs.Add(1) == 1 {
			return &pgconn.PgError{Code: "40P01"}
		}
		return nil
	})
	require.NoError(t, err)
	assert.EqualValues(t, 2, runs.Load())
	p, m, _ := f.has(t, "retried", "none")
	assert.True(t, p && m)
}

func TestTxIsUnusableAfterFnReturns(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	var kept modkit.ManagedTx
	require.NoError(t, f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		kept = u
		return nil
	}))
	require.Error(t, moduleRow(kept.Tx(), f.ou, "late"))
	_, err := managedv1.Apply(kept, managedv1.LLMProvider, provider("late"))
	require.ErrorIs(t, err, errUnitEnded)
}

func TestDoOpensNoSecondConnection(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	sqlDB, err := db.GetDB().DB()
	require.NoError(t, err)
	before := sqlDB.Stats().MaxOpenConnections
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(before) })
	require.NoError(t, f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		if _, err := managedv1.Apply(u, managedv1.LLMProviderTemplate, managedv1.Item[managedv1.Template]{
			Revision: 1, Spec: managedv1.Template{Handle: "own", DisplayName: "Own", EndpointURL: "https://llm.example.com"},
		}); err != nil {
			return err
		}
		p := provider("on-own")
		p.Spec.Template = "own"
		if _, err := managedv1.Apply(u, managedv1.LLMProvider, p); err != nil {
			return err
		}
		_, err := managedv1.Apply(u, managedv1.MCPServer, managedv1.Item[managedv1.Server]{
			Revision: 1, Spec: managedv1.Server{Handle: "srv", DisplayName: "srv", Upstream: managedv1.Endpoint{URL: "https://mcp.example.com"}},
		})
		return err
	}))
	rows, err := f.m.List(f.ctx, models.ManagedKindLLMProvider)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "on-own", rows[0].Handle)
}

// recorder keeps the audit records written.
type recorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recorder) Record(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recorder) RecordSync(ctx context.Context, e audit.Event) error { r.Record(ctx, e); return nil }
func (r *recorder) Close(context.Context) error                         { return nil }

func (r *recorder) actions() []audit.Action {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []audit.Action
	for _, e := range r.events {
		out = append(out, e.Action)
	}
	return out
}

func TestAuditIsWrittenAfterCommitOnly(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	rec := &recorder{}
	ctx := audit.WithRecorder(f.ctx, rec)
	_ = f.m.Do(ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		_, _ = managedv1.Apply(u, managedv1.LLMProvider, provider("rolled-back"))
		return errors.New("roll back")
	})
	assert.Empty(t, rec.actions(), "a rolled-back unit records nothing")

	require.NoError(t, f.m.Do(ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		_, err := managedv1.Apply(u, managedv1.LLMProvider, provider("kept"))
		return err
	}))
	newer := provider("kept")
	newer.Revision = 2
	require.NoError(t, f.m.Do(ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		if _, err := managedv1.Apply(u, managedv1.LLMProvider, newer); err != nil {
			return err
		}
		if _, err := managedv1.Apply(u, managedv1.LLMProvider, newer); err != nil { // stale: no record
			return err
		}
		return managedv1.Detach(u, managedv1.LLMProvider, "kept")
	}))
	assert.Equal(t, []audit.Action{audit.ActionLLMProviderCreate, audit.ActionLLMProviderUpdate, audit.ActionManagedResourceDetach}, rec.actions())
}

// The core refuses to boot a module that manages a kind it does not offer.
func TestBootRefusesUnservedKind(t *testing.T) {
	w := newUnitFixture(t, "m").m.writer
	require.NoError(t, checkManaged(modkit.Manifest{Manages: []string{models.ManagedKindMCPServer}}, w))
	require.ErrorContains(t, checkManaged(modkit.Manifest{Manages: []string{"widget/v1"}}, w), "does not offer")
	require.NoError(t, checkManaged(modkit.Manifest{Manages: []string{"widget/v1"}}, nil), "a CLI host checks nothing")
}

// A module's Core().Managed() writes as that module, and only once the core has a writer.
func TestManagedIsBoundToTheCallingModule(t *testing.T) {
	f := newUnitFixture(t, "unused")
	h := New(db.GetDB(), db.GetDB().Name(), nil)
	h.Attach(Deps{Core: f.m.core})
	r := &runtime{h: h, name: "ai-gateway", mf: modkit.Manifest{Manages: []string{models.ManagedKindLLMProvider}}}
	assert.IsType(t, modkit.UnimplementedManaged{}, r.Core().Managed(), "no writer, no writes")

	h.Attach(Deps{Core: f.m.core, Managed: f.m.writer})
	require.NoError(t, r.Core().Managed().Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		_, err := managedv1.Apply(u, managedv1.LLMProvider, provider("bound"))
		return err
	}))
	var rec models.ManagedResource
	require.NoError(t, db.GetDB().Where("org_id = ?", f.ou).Take(&rec).Error)
	assert.Equal(t, "ai-gateway", rec.Manager, "the host fills in the module; nothing the module sends can")
}

// conflictOnce is a writer whose first Apply fails with a deadlock.
type conflictOnce struct {
	ManagedWriter
	failed atomic.Bool
}

func (w *conflictOnce) Apply(ctx context.Context, tx *gorm.DB, org uuid.UUID, module, kind string, spec any, rev int64, label string) (modkit.ApplyResult, error) {
	if !w.failed.Swap(true) {
		return modkit.ApplyResult{}, &pgconn.PgError{Code: "40P01"}
	}
	return w.ManagedWriter.Apply(ctx, tx, org, module, kind, spec, rev, label)
}

// A lock conflict re-runs the unit even when fn records it and returns nil, so the import is not lost.
func TestDoRetriesASwallowedLockConflict(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	f.m.writer = &conflictOnce{ManagedWriter: f.m.writer}
	var runs atomic.Int32
	require.NoError(t, f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		runs.Add(1)
		_, _ = managedv1.Apply(u, managedv1.LLMProvider, provider("swallowed")) // the module swallows the error
		return nil
	}))
	assert.EqualValues(t, 2, runs.Load())
	p, m, _ := f.has(t, "swallowed", "none")
	assert.True(t, p && m, "applied on the second run")
}

// A module cannot open a nested transaction in a unit: rolling it back would undo a managed write but not its
// audit record.
func TestModuleCannotNestATransaction(t *testing.T) {
	f := newUnitFixture(t, "ai-gateway")
	err := f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		if _, err := managedv1.Apply(u, managedv1.LLMProvider, provider("nested")); err != nil {
			return err
		}
		return u.Tx().Transaction(func(*gorm.DB) error { return errors.New("never reached") })
	})
	require.ErrorIs(t, err, errNestedInUnit)
	p, _, _ := f.has(t, "nested", "none")
	assert.False(t, p, "the unit failed, so nothing committed")
}

// SQL Server's savepoint statements are refused too, however a module spells them.
func TestModuleCannotUseSQLServerSavepoints(t *testing.T) {
	for _, stmt := range []string{"SAVE TRANSACTION sp1", "save tran sp1", "ROLLBACK TRANSACTION sp1", "  rollback tran sp1"} {
		t.Run(stmt, func(t *testing.T) {
			f := newUnitFixture(t, "ai-gateway")
			err := f.m.Do(f.ctx, func(ctx context.Context, u modkit.ManagedTx) error {
				return u.Tx().Exec(stmt).Error
			})
			require.ErrorIs(t, err, errNestedInUnit)
		})
	}
}

type referenceVault struct{ *vaulttest.External }

func (v referenceVault) Reserve(ref vault.Ref) (string, error) {
	return v.PromotionReference(ref)
}

func (v referenceVault) Abandon(ctx context.Context, ref vault.Ref, path string) error {
	return v.Destroy(ctx, ref, vault.Sealed{ExternalRef: path})
}

func TestManagedCredentialsStageBeforeTransaction(t *testing.T) {
	external := referenceVault{vaulttest.NewExternal()}
	store := repositories.NewSecretStore(vault.Of(external))
	f := newUnitFixtureWithSecrets(t, store, "ai-gateway")
	initial := provider("staged")
	changed := provider("staged")
	changed.Revision++
	rotated := "rotated"
	changed.Spec.Main.Credential = &rotated
	require.NoError(t, f.m.Do(f.ctx, func(_ context.Context, u modkit.ManagedTx) error {
		if err := moduleRow(u.Tx(), f.ou, "staged-env"); err != nil {
			return err
		}
		if _, err := managedv1.Apply(u, managedv1.LLMProvider, initial); err != nil {
			return err
		}
		// The whole unit must retry even if the module treats this failure as nonfatal.
		_, _ = managedv1.Apply(u, managedv1.LLMProvider, changed)
		return nil
	}))
	p, m, e := f.has(t, "staged", "staged-env")
	assert.True(t, p && m && e)
	saved, err := f.providers.Get(f.ctx, f.ou, "staged")
	require.NoError(t, err)
	require.NotNil(t, saved.Upstream.Main.Auth.SecretID)
	var secret models.Secret
	require.NoError(t, db.GetDB().Where("id = ?", *saved.Upstream.Main.Auth.SecretID).Take(&secret).Error)
	assert.Equal(t, vaulttest.ExternalProvider, secret.Provider)
	assert.Empty(t, secret.Ciphertext)
	require.NotNil(t, secret.ExternalRef)
	assert.Equal(t, "Bearer "+rotated, external.Value(*secret.ExternalRef))
}

func TestMCPServerCredentialsStageBeforeTransaction(t *testing.T) {
	external := referenceVault{vaulttest.NewExternal()}
	store := repositories.NewSecretStore(vault.Of(external))
	f := newUnitFixtureWithSecrets(t, store, "ai-gateway")
	servers := repositories.NewMCPServerRepo(db.GetDB(), store)
	key := "initial"
	input := repositories.MCPServerInput{
		Handle: "staged-server", DisplayName: "Staged server",
		Upstream: models.MCPServerUpstream{
			URL:  "https://example.com/mcp",
			Auth: &models.MCPServerAuth{Type: "api-key", Header: "Authorization", Value: &key},
		},
	}
	created, err := servers.Create(f.ctx, f.ou, input)
	require.NoError(t, err)
	require.NotNil(t, created.Upstream.Auth.SecretID)
	key = "rotated"
	updated, err := servers.Update(f.ctx, f.ou, input)
	require.NoError(t, err)
	assert.Equal(t, created.Upstream.Auth.SecretID, updated.Upstream.Auth.SecretID)
	var secret models.Secret
	require.NoError(t, db.GetDB().Where("id = ?", *created.Upstream.Auth.SecretID).Take(&secret).Error)
	assert.Empty(t, secret.Ciphertext)
	require.NotNil(t, secret.ExternalRef)
	assert.Equal(t, key, external.Value(*secret.ExternalRef))
}

func TestModuleSecretsStageAfterRollingBackTheTransaction(t *testing.T) {
	external := referenceVault{vaulttest.NewExternal()}
	store := repositories.NewSecretStore(vault.Of(external))
	f := newUnitFixtureWithSecrets(t, store, "ai-gateway")
	gdb := db.GetDB()
	secrets := repositories.NewModuleSecretStore(gdb, store)
	owner := uuid.New()
	var attempts int
	require.NoError(t, repositories.WithCredentialStaging(f.ctx, gdb, func(ctx context.Context, tx *gorm.DB) error {
		attempts++
		if attempts > 1 {
			_, bounded := ctx.Deadline()
			assert.True(t, bounded, "credential replay must have a deadline even if the caller had none")
		}
		if err := moduleRow(tx, f.ou, "module-staged"); err != nil {
			return err
		}
		return secrets.Put(ctx, tx, f.ou, "test-module", owner, "credential")
	}))
	assert.Equal(t, 2, attempts)
	var row models.Secret
	require.NoError(t, gdb.Where("org_id = ? AND owner_id = ?", f.ou, owner).Take(&row).Error)
	assert.Empty(t, row.Ciphertext)
	require.NotNil(t, row.ExternalRef)
	assert.Equal(t, "credential", external.Value(*row.ExternalRef))
	_, _, env := f.has(t, "absent-provider", "module-staged")
	assert.True(t, env)
}
