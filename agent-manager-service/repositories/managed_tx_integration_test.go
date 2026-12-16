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
package repositories

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/connpool"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// The ...Tx write functions run in the transaction they are given and open no connection of their own, so a module
// can call them inside its own transaction. These tests pin that for each kind.

// oneConnection is the integration database with a single connection and a deadline: a function that opens a
// second connection waits for it until the deadline and fails the test instead of passing by luck.
func oneConnection(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	sqlDB, err := db.GetDB().DB()
	require.NoError(t, err)
	before := sqlDB.Stats().MaxOpenConnections
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(before) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return db.GetDB(), ctx
}

func orgUUID(t *testing.T, ou string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(ou)
	require.NoError(t, err)
	return id
}

// lockProbe is a delete hook seam: its Finalize phase checks, from another connection, whether the resource's row
// is already locked, by trying to lock it with a short wait.
type lockProbe struct {
	table, handle string
	orgID         uuid.UUID
	sawLocked     atomic.Bool
	ran           atomic.Bool
}

func (p *lockProbe) Begin(context.Context, string) coreext.Operation    { return p }
func (p *lockProbe) Capability(string) (any, bool)                      { return nil, false }
func (p *lockProbe) Emit(context.Context, *gorm.DB, modkit.Event) error { return nil }
func (p *lockProbe) Run(ctx context.Context, tx *gorm.DB, phase modkit.Phase, _ modkit.HookRequest) error {
	if phase != modkit.Finalize {
		return nil
	}
	p.ran.Store(true)
	// The lock timeouts below (200ms) are the signal; the context only stops a probe that would wait for ever.
	probeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := db.GetDB().WithContext(probeCtx).Transaction(func(other *gorm.DB) error {
		switch db.GetDB().Name() {
		case "postgres":
			if err := other.Exec("SET LOCAL lock_timeout = '200ms'").Error; err != nil {
				return err
			}
		case "sqlserver":
			// A session setting: set back before the pool reuses the connection.
			if err := other.Exec("SET LOCK_TIMEOUT 200").Error; err != nil {
				return err
			}
			defer other.Exec("SET LOCK_TIMEOUT -1")
		}
		return other.Table(p.table).Where("org_id = ? AND handle = ?", p.orgID, p.handle).
			Update("updated_at", gorm.Expr("updated_at")).Error
	})
	// Only a lock wait counts: the UPDATE's lock timeout on PostgreSQL and SQL Server, the writer gate on SQLite,
	// where every writer excludes the others. A connection the pool could not hand out is not a lock.
	p.sawLocked.Store(dberr.IsLockTimeout(err) || errors.Is(err, connpool.ErrWriterBusy))
	if err != nil && !p.sawLocked.Load() {
		return fmt.Errorf("probe: %w", err)
	}
	return nil
}

func installProbe(t *testing.T, p *lockProbe) {
	t.Helper()
	// The probe needs a connection of its own beside the delete's: a pool limited to one would make it wait
	// for a connection, not for the row.
	sqlDB, err := db.GetDB().DB()
	require.NoError(t, err)
	if before := sqlDB.Stats().MaxOpenConnections; before == 1 {
		sqlDB.SetMaxOpenConns(2)
		t.Cleanup(func() { sqlDB.SetMaxOpenConns(before) })
	}
	coreext.Set(p)
	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })
}

// The probe gets a second connection even when the pool is limited to one, and the limit is restored after.
func TestLockProbeHasItsOwnConnection(t *testing.T) {
	sqlDB, err := db.GetDB().DB()
	require.NoError(t, err)
	before := sqlDB.Stats().MaxOpenConnections
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(before) })
	t.Run("probe", func(t *testing.T) {
		installProbe(t, &lockProbe{})
		assert.Equal(t, 2, sqlDB.Stats().MaxOpenConnections)
	})
	assert.Equal(t, 1, sqlDB.Stats().MaxOpenConnections, "restored after the test")
}

func TestTemplateCreateTxSeesItsOwnTransaction(t *testing.T) {
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	in := LLMProviderTemplateInput{Handle: "tx-template", DisplayName: "Tx"}

	errRollback := errors.New("roll back")
	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := repo.CreateTx(context.Background(), tx, orgID, in)
		require.NoError(t, err)
		got, err := repo.GetTx(context.Background(), tx, orgID, in.Handle)
		require.NoError(t, err)
		assert.Equal(t, "Tx", got.DisplayName)
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)
	_, err = repo.Get(context.Background(), ou, in.Handle)
	require.Error(t, err, "rolled back with the caller's transaction")
}

func TestTemplateTxFunctionsOpenNoConnection(t *testing.T) {
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	orgID := orgUUID(t, newOrg(t))
	gdb, ctx := oneConnection(t)
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		in := LLMProviderTemplateInput{Handle: "one-conn", DisplayName: "One"}
		if _, err := repo.CreateTx(ctx, tx, orgID, in); err != nil {
			return err
		}
		in.DisplayName = "Two"
		if _, err := repo.UpdateTx(ctx, tx, orgID, in); err != nil {
			return err
		}
		if _, err := repo.LockTx(ctx, tx, orgID, in.Handle); err != nil {
			return err
		}
		_, err := repo.GetTx(ctx, tx, orgID, in.Handle)
		return err
	})
	require.NoError(t, err)
}

func TestTemplateUpdateLocksTheRow(t *testing.T) {
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	_, err := repo.Create(context.Background(), ou, LLMProviderTemplateInput{Handle: "locked", DisplayName: "A"})
	require.NoError(t, err)

	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	firstLocked := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- db.GetDB().Transaction(func(tx *gorm.DB) error {
			if _, err := repo.UpdateTx(context.Background(), tx, orgID, LLMProviderTemplateInput{Handle: "locked", DisplayName: "B"}); err != nil {
				return err
			}
			close(firstLocked)
			<-release
			return nil
		})
	}()
	select {
	case <-firstLocked:
	case err := <-firstDone:
		t.Fatalf("the first update ended before holding its lock: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the first update did not take its lock")
	}

	secondDone := make(chan error, 1)
	go func() {
		_, err := repo.Update(context.Background(), ou, LLMProviderTemplateInput{Handle: "locked", DisplayName: "C"})
		secondDone <- err
	}()
	select {
	case err := <-secondDone:
		t.Fatalf("the second update ran while the first held the lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	for name, done := range map[string]chan error{"first": firstDone, "second": secondDone} {
		select {
		case err := <-done:
			require.NoError(t, err, name)
		case <-time.After(10 * time.Second):
			t.Fatalf("the %s update did not finish", name)
		}
	}
	got, err := repo.Get(context.Background(), ou, "locked")
	require.NoError(t, err)
	assert.Equal(t, "C", got.DisplayName)
}

func TestTemplateDeleteLocksBeforeHooks(t *testing.T) {
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.Create(context.Background(), ou, LLMProviderTemplateInput{Handle: "doomed", DisplayName: "D"})
	require.NoError(t, err)
	probe := &lockProbe{table: models.LLMProviderTemplate{}.TableName(), handle: "doomed", orgID: orgUUID(t, ou)}
	installProbe(t, probe)

	require.NoError(t, repo.Delete(context.Background(), ou, "doomed"))
	require.True(t, probe.ran.Load())
	assert.True(t, probe.sawLocked.Load(), "the row is locked before the modules' finalize hooks run")
}

func providerInput(handle, credential string) LLMProviderInput {
	return LLMProviderInput{
		Handle: handle, DisplayName: handle, Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{
			URL:  "https://api.openai.com/v1",
			Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization", Value: &credential},
		}},
	}
}

// orphanedSecrets counts the organization's secrets whose owner no longer exists.
func orphanedSecrets(t *testing.T, orgID uuid.UUID, ownerKind, ownerTable string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Table("secrets").
		Where("org_id = ? AND owner_kind = ? AND owner_id NOT IN (SELECT id FROM "+ownerTable+")", orgID, ownerKind).
		Count(&n).Error)
	return n
}

// A create that loses to an existing handle writes nothing, even when the caller carries on and commits.
func TestProviderCreateTxLosingTheRaceLeavesNoSecret(t *testing.T) {
	repo := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	_, err := repo.Create(context.Background(), ou, providerInput("dup", "sk-first"))
	require.NoError(t, err)

	err = db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := repo.CreateTx(context.Background(), tx, orgID, providerInput("dup", "sk-second"))
		require.ErrorIs(t, err, utils.ErrLLMProviderExists)
		return nil // the caller swallows the error and commits
	})
	require.NoError(t, err)
	assert.Zero(t, orphanedSecrets(t, orgID, llmProviderSecretOwner, "llm_providers"))
}

func TestProviderTxFunctionsOpenNoConnection(t *testing.T) {
	repo := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	orgID := orgUUID(t, newOrg(t))
	gdb, ctx := oneConnection(t)
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := repo.CreateTx(ctx, tx, orgID, providerInput("one-conn", "sk-1")); err != nil {
			return err
		}
		if _, err := repo.UpdateTx(ctx, tx, orgID, providerInput("one-conn", "sk-2")); err != nil {
			return err
		}
		_, err := repo.LockTx(ctx, tx, orgID, "one-conn")
		return err
	})
	require.NoError(t, err)
}

func TestProviderDeleteLocksBeforeHooks(t *testing.T) {
	repo := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	ou := newOrg(t)
	_, err := repo.Create(context.Background(), ou, providerInput("doomed", "sk"))
	require.NoError(t, err)
	probe := &lockProbe{table: models.LLMProvider{}.TableName(), handle: "doomed", orgID: orgUUID(t, ou)}
	installProbe(t, probe)

	require.NoError(t, repo.Delete(context.Background(), ou, "doomed"))
	require.True(t, probe.ran.Load())
	assert.True(t, probe.sawLocked.Load(), "the row is locked before the modules' finalize hooks run")
}

func mcpInput(handle, credential string) MCPServerInput {
	return MCPServerInput{
		Handle: handle, DisplayName: handle,
		Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com/mcp", Auth: &models.MCPServerAuth{
			Type: "api-key", Header: "Authorization", Value: &credential,
		}},
	}
}

func TestMCPServerCreateTxLosingTheRaceLeavesNoSecret(t *testing.T) {
	repo := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	_, err := repo.Create(context.Background(), ou, mcpInput("dup", "first"))
	require.NoError(t, err)

	err = db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := repo.CreateTx(context.Background(), tx, orgID, mcpInput("dup", "second"))
		require.ErrorIs(t, err, utils.ErrMCPServerExists)
		return nil // the caller swallows the error and commits
	})
	require.NoError(t, err)
	assert.Zero(t, orphanedSecrets(t, orgID, mcpServerSecretOwner, "mcp_servers"))
}

func TestMCPServerTxFunctionsOpenNoConnection(t *testing.T) {
	repo := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	orgID := orgUUID(t, newOrg(t))
	gdb, ctx := oneConnection(t)
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := repo.CreateTx(ctx, tx, orgID, mcpInput("one-conn", "a")); err != nil {
			return err
		}
		if _, err := repo.UpdateTx(ctx, tx, orgID, mcpInput("one-conn", "b")); err != nil {
			return err
		}
		_, err := repo.LockTx(ctx, tx, orgID, "one-conn")
		return err
	})
	require.NoError(t, err)
}

func TestMCPServerDeleteLocksBeforeHooks(t *testing.T) {
	repo := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	ou := newOrg(t)
	_, err := repo.Create(context.Background(), ou, mcpInput("doomed", "x"))
	require.NoError(t, err)
	probe := &lockProbe{table: models.MCPServer{}.TableName(), handle: "doomed", orgID: orgUUID(t, ou)}
	installProbe(t, probe)

	require.NoError(t, repo.Delete(context.Background(), ou, "doomed"))
	require.True(t, probe.ran.Load())
	assert.True(t, probe.sawLocked.Load(), "the row is locked before the modules' finalize hooks run")
}

// A create stores what it returns: storing the credentials after the row leaves its times as created.
func TestCreateTxStoresTheTimesItReturns(t *testing.T) {
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	providers := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	servers := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	time.Sleep(time.Millisecond)
	_, err := providers.Create(context.Background(), ou, providerInput("timed", "sk"))
	require.NoError(t, err)
	_, err = servers.Create(context.Background(), ou, mcpInput("timed", "x"))
	require.NoError(t, err)

	var p models.LLMProvider
	require.NoError(t, db.GetDB().Where("org_id = ? AND handle = ?", orgID, "timed").Take(&p).Error)
	assert.True(t, p.UpdatedAt.Equal(p.CreatedAt), "provider updated_at %v, created_at %v", p.UpdatedAt, p.CreatedAt)
	var s models.MCPServer
	require.NoError(t, db.GetDB().Where("org_id = ? AND handle = ?", orgID, "timed").Take(&s).Error)
	assert.True(t, s.UpdatedAt.Equal(s.CreatedAt), "server updated_at %v, created_at %v", s.UpdatedAt, s.CreatedAt)
}

// beforeDelete runs fn in the validate phase of a delete, after the delete read the row and before it locks it.
type beforeDelete struct{ fn func() error }

func (b *beforeDelete) Begin(context.Context, string) coreext.Operation    { return b }
func (b *beforeDelete) Capability(string) (any, bool)                      { return nil, false }
func (b *beforeDelete) Emit(context.Context, *gorm.DB, modkit.Event) error { return nil }
func (b *beforeDelete) Run(_ context.Context, _ *gorm.DB, phase modkit.Phase, _ modkit.HookRequest) error {
	if phase != modkit.Validate {
		return nil
	}
	return b.fn()
}

// A delete releases the credentials the row holds when it is locked, not the ones it read before: a credential
// added in between is not left behind.
func TestDeleteReleasesTheCredentialsOfTheLockedRow(t *testing.T) {
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	providers := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	servers := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	// Created with no credential; one is added between the delete's read and its lock.
	noKey := providerInput("swap", "")
	noKey.Upstream.Main.Auth = nil
	_, err := providers.Create(context.Background(), ou, noKey)
	require.NoError(t, err)
	noAuth := mcpInput("swap", "")
	noAuth.Upstream.Auth = nil
	_, err = servers.Create(context.Background(), ou, noAuth)
	require.NoError(t, err)

	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })
	coreext.Set(&beforeDelete{fn: func() error {
		_, err := providers.Update(context.Background(), ou, providerInput("swap", "sk-new"))
		return err
	}})
	require.NoError(t, providers.Delete(context.Background(), ou, "swap"))
	coreext.Set(&beforeDelete{fn: func() error {
		_, err := servers.Update(context.Background(), ou, mcpInput("swap", "new"))
		return err
	}})
	require.NoError(t, servers.Delete(context.Background(), ou, "swap"))
	assert.Zero(t, orphanedSecrets(t, orgID, llmProviderSecretOwner, "llm_providers"))
	assert.Zero(t, orphanedSecrets(t, orgID, mcpServerSecretOwner, "mcp_servers"))
}

// A delete removes only the row it validated: one deleted and recreated under the same handle in between is a
// different resource, so the delete reports not-found and leaves it alone, without running the finalize hooks.
func TestDeleteLeavesARowRecreatedUnderTheSameHandle(t *testing.T) {
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	templates := NewLLMProviderTemplateRepo(db.GetDB())
	providers := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	servers := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })

	cases := []struct {
		name, table string
		create      func() error
		del         func() error
		notFound    error
	}{
		{
			"template", models.LLMProviderTemplate{}.TableName(),
			func() error {
				_, err := templates.Create(context.Background(), ou, LLMProviderTemplateInput{Handle: "again", DisplayName: "A"})
				return err
			},
			func() error { return templates.Delete(context.Background(), ou, "again") },
			utils.ErrLLMProviderTemplateNotFound,
		},
		{
			"provider", models.LLMProvider{}.TableName(),
			func() error {
				_, err := providers.Create(context.Background(), ou, providerInput("again", "sk"))
				return err
			},
			func() error { return providers.Delete(context.Background(), ou, "again") },
			utils.ErrLLMProviderNotFound,
		},
		{
			"MCP server", models.MCPServer{}.TableName(),
			func() error {
				_, err := servers.Create(context.Background(), ou, mcpInput("again", "x"))
				return err
			},
			func() error { return servers.Delete(context.Background(), ou, "again") },
			utils.ErrMCPServerNotFound,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.NoError(t, c.create())
			var finalized atomic.Bool
			coreext.Set(&replaceOnValidate{
				replace: func() error {
					if err := db.GetDB().Table(c.table).Where("org_id = ? AND handle = ?", orgID, "again").
						Delete(nil).Error; err != nil {
						return err
					}
					return c.create()
				},
				finalized: &finalized,
			})
			require.ErrorIs(t, c.del(), c.notFound)
			assert.False(t, finalized.Load(), "no finalize hook runs for the replacement")
			var n int64
			require.NoError(t, db.GetDB().Table(c.table).Where("org_id = ? AND handle = ?", orgID, "again").Count(&n).Error)
			assert.EqualValues(t, 1, n, "the replacement stays")
			coreext.Set(coreext.Static(nil))
			require.NoError(t, c.del())
		})
	}
}

// replaceOnValidate replaces the row in the validate phase of a delete and records whether finalize ran.
type replaceOnValidate struct {
	replace   func() error
	finalized *atomic.Bool
}

func (r *replaceOnValidate) Begin(context.Context, string) coreext.Operation    { return r }
func (r *replaceOnValidate) Capability(string) (any, bool)                      { return nil, false }
func (r *replaceOnValidate) Emit(context.Context, *gorm.DB, modkit.Event) error { return nil }
func (r *replaceOnValidate) Run(_ context.Context, _ *gorm.DB, phase modkit.Phase, _ modkit.HookRequest) error {
	if phase == modkit.Finalize {
		r.finalized.Store(true)
		return nil
	}
	return r.replace()
}

// failingEmit makes every resource event fail, as a full or broken outbox would; the write that raised it fails.
type failingEmit struct{}

var errEmit = errors.New("outbox unavailable")

func (failingEmit) Begin(context.Context, string) coreext.Operation { return failingEmit{} }

func (failingEmit) Capability(string) (any, bool) { return nil, false }

func (failingEmit) Run(context.Context, *gorm.DB, modkit.Phase, modkit.HookRequest) error { return nil }

func (failingEmit) Emit(context.Context, *gorm.DB, modkit.Event) error { return errEmit }

// cancelled is a context that has already ended, so the first statement run with it fails.
func cancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// A write that fails part way returns the error and, inside the caller's transaction, leaves the rollback to the
// caller: a missing secret store, an event that cannot be raised, a handle that is not there, or a context that
// ended. None of them is mistaken for success.
func TestTxWritesReportTheirFailures(t *testing.T) {
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	providers := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	servers := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	templates := NewLLMProviderTemplateRepo(db.GetDB())
	noSecrets := NewLLMProviderRepo(db.GetDB(), nil)
	serversNoSecrets := NewMCPServerRepo(db.GetDB(), nil)
	_, err := providers.Create(context.Background(), ou, providerInput("there", "sk"))
	require.NoError(t, err)
	_, err = servers.Create(context.Background(), ou, mcpInput("there", "x"))
	require.NoError(t, err)
	_, err = templates.Create(context.Background(), ou, LLMProviderTemplateInput{Handle: "there", DisplayName: "T"})
	require.NoError(t, err)

	// inTx runs fn in a transaction that is always rolled back, and returns fn's error.
	inTx := func(fn func(tx *gorm.DB) error) error {
		var got error
		_ = db.GetDB().Transaction(func(tx *gorm.DB) error {
			got = fn(tx)
			return errors.New("roll back")
		})
		return got
	}

	t.Run("no secret store", func(t *testing.T) {
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := noSecrets.CreateTx(context.Background(), tx, orgID, providerInput("new", "sk"))
			return err
		}), ErrNoSecretStore)
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := noSecrets.UpdateTx(context.Background(), tx, orgID, providerInput("there", "sk-2"))
			return err
		}), ErrNoSecretStore)
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := serversNoSecrets.CreateTx(context.Background(), tx, orgID, mcpInput("new", "x"))
			return err
		}), ErrNoSecretStore)
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := serversNoSecrets.UpdateTx(context.Background(), tx, orgID, mcpInput("there", "y"))
			return err
		}), ErrNoSecretStore)
	})

	t.Run("missing handle", func(t *testing.T) {
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := providers.UpdateTx(context.Background(), tx, orgID, providerInput("missing", "sk"))
			return err
		}), utils.ErrLLMProviderNotFound)
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := servers.UpdateTx(context.Background(), tx, orgID, mcpInput("missing", "x"))
			return err
		}), utils.ErrMCPServerNotFound)
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := templates.UpdateTx(context.Background(), tx, orgID, LLMProviderTemplateInput{Handle: "missing"})
			return err
		}), utils.ErrLLMProviderTemplateNotFound)
		require.ErrorIs(t, inTx(func(tx *gorm.DB) error {
			_, err := templates.CreateTx(context.Background(), tx, orgID, LLMProviderTemplateInput{Handle: "there"})
			return err
		}), utils.ErrLLMProviderTemplateExists)
	})

	t.Run("context ended", func(t *testing.T) {
		ctx := cancelled()
		for name, write := range map[string]func(tx *gorm.DB) error{
			"provider create": func(tx *gorm.DB) error {
				_, err := providers.CreateTx(ctx, tx, orgID, providerInput("new", "sk"))
				return err
			},
			"provider lock": func(tx *gorm.DB) error { _, err := providers.LockTx(ctx, tx, orgID, "there"); return err },
			"server create": func(tx *gorm.DB) error { _, err := servers.CreateTx(ctx, tx, orgID, mcpInput("new", "x")); return err },
			"server lock":   func(tx *gorm.DB) error { _, err := servers.LockTx(ctx, tx, orgID, "there"); return err },
			"template create": func(tx *gorm.DB) error {
				_, err := templates.CreateTx(ctx, tx, orgID, LLMProviderTemplateInput{Handle: "new"})
				return err
			},
			"template lock": func(tx *gorm.DB) error { _, err := templates.LockTx(ctx, tx, orgID, "there"); return err },
		} {
			err := inTx(write)
			require.ErrorIs(t, err, context.Canceled, name)
		}
		for name, write := range map[string]func() error{
			"provider create": func() error { _, err := providers.Create(ctx, ou, providerInput("new", "sk")); return err },
			"provider update": func() error { _, err := providers.Update(ctx, ou, providerInput("there", "sk")); return err },
			"server create":   func() error { _, err := servers.Create(ctx, ou, mcpInput("new", "x")); return err },
			"server update":   func() error { _, err := servers.Update(ctx, ou, mcpInput("there", "x")); return err },
			"template create": func() error { _, err := templates.Create(ctx, ou, LLMProviderTemplateInput{Handle: "new"}); return err },
			"template update": func() error {
				_, err := templates.Update(ctx, ou, LLMProviderTemplateInput{Handle: "there"})
				return err
			},
			"template get": func() error { _, err := templates.Get(ctx, ou, "there"); return err },
		} {
			require.Error(t, write(), name)
		}
	})

	t.Run("event not raised", func(t *testing.T) {
		coreext.Set(failingEmit{})
		t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })
		for name, write := range map[string]func(tx *gorm.DB) error{
			"provider create": func(tx *gorm.DB) error {
				_, err := providers.CreateTx(context.Background(), tx, orgID, providerInput("new", "sk"))
				return err
			},
			"provider update": func(tx *gorm.DB) error {
				_, err := providers.UpdateTx(context.Background(), tx, orgID, providerInput("there", "sk-2"))
				return err
			},
			"server create": func(tx *gorm.DB) error {
				_, err := servers.CreateTx(context.Background(), tx, orgID, mcpInput("new", "x"))
				return err
			},
			"server update": func(tx *gorm.DB) error {
				_, err := servers.UpdateTx(context.Background(), tx, orgID, mcpInput("there", "y"))
				return err
			},
		} {
			require.ErrorIs(t, inTx(write), errEmit, name)
		}
	})
}

// A row deleted by someone else between a delete's read and its lock is reported as not found.
func TestDeleteOfARowGoneBeforeTheLock(t *testing.T) {
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	templates := NewLLMProviderTemplateRepo(db.GetDB())
	providers := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	servers := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })
	_, err := templates.Create(context.Background(), ou, LLMProviderTemplateInput{Handle: "gone", DisplayName: "G"})
	require.NoError(t, err)
	_, err = providers.Create(context.Background(), ou, providerInput("gone", "sk"))
	require.NoError(t, err)
	_, err = servers.Create(context.Background(), ou, mcpInput("gone", "x"))
	require.NoError(t, err)

	for _, c := range []struct {
		table    string
		del      func() error
		notFound error
	}{
		{models.LLMProviderTemplate{}.TableName(), func() error { return templates.Delete(context.Background(), ou, "gone") }, utils.ErrLLMProviderTemplateNotFound},
		{models.LLMProvider{}.TableName(), func() error { return providers.Delete(context.Background(), ou, "gone") }, utils.ErrLLMProviderNotFound},
		{models.MCPServer{}.TableName(), func() error { return servers.Delete(context.Background(), ou, "gone") }, utils.ErrMCPServerNotFound},
	} {
		var finalized atomic.Bool
		coreext.Set(&replaceOnValidate{
			replace: func() error {
				return db.GetDB().Table(c.table).Where("org_id = ? AND handle = ?", orgID, "gone").Delete(nil).Error
			},
			finalized: &finalized,
		})
		require.ErrorIs(t, c.del(), c.notFound, c.table)
		assert.False(t, finalized.Load(), c.table)
	}
}

// A managed row cannot be deleted: it is removed at its source, or detached first.
func TestDeleteOfAManagedRowIsRefused(t *testing.T) {
	ou := newOrg(t)
	orgID := orgUUID(t, ou)
	templates := NewLLMProviderTemplateRepo(db.GetDB())
	providers := NewLLMProviderRepo(db.GetDB(), testSecrets(t))
	servers := NewMCPServerRepo(db.GetDB(), testSecrets(t))
	tmpl, err := templates.Create(context.Background(), ou, LLMProviderTemplateInput{Handle: "managed", DisplayName: "M"})
	require.NoError(t, err)
	prov, err := providers.Create(context.Background(), ou, providerInput("managed", "sk"))
	require.NoError(t, err)
	srv, err := servers.Create(context.Background(), ou, mcpInput("managed", "x"))
	require.NoError(t, err)
	for kind, id := range map[string]string{
		models.ManagedKindLLMProviderTemplate: tmpl.UUID,
		models.ManagedKindLLMProvider:         prov.UUID,
		models.ManagedKindMCPServer:           srv.UUID,
	} {
		require.NoError(t, db.GetDB().Create(&models.ManagedResource{
			Kind: kind, ResourceID: uuid.MustParse(id), OrgID: orgID, Manager: "ai-gateway", Revision: 1, UpdatedAt: time.Now().UTC(),
		}).Error)
	}
	require.ErrorIs(t, providers.Delete(context.Background(), ou, "managed"), utils.ErrManagedByModule)
	require.ErrorIs(t, servers.Delete(context.Background(), ou, "managed"), utils.ErrManagedByModule)
	require.ErrorIs(t, templates.Delete(context.Background(), ou, "managed"), utils.ErrManagedByModule)
}
