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
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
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
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(0) })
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
	probeCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err := db.GetDB().WithContext(probeCtx).Transaction(func(other *gorm.DB) error {
		if db.GetDB().Name() == "postgres" {
			if err := other.Exec("SET LOCAL lock_timeout = '200ms'").Error; err != nil {
				return err
			}
		}
		return other.Table(p.table).Where("org_id = ? AND handle = ?", p.orgID, p.handle).
			Update("updated_at", gorm.Expr("updated_at")).Error
	})
	// Only a lock wait counts: a lock timeout on PostgreSQL, the writer gate on SQLite.
	p.sawLocked.Store(dbx.Retryable(err) || errors.Is(err, context.DeadlineExceeded))
	if err != nil && !p.sawLocked.Load() {
		return fmt.Errorf("probe: %w", err)
	}
	return nil
}

func installProbe(t *testing.T, p *lockProbe) {
	t.Helper()
	coreext.Set(p)
	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })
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

	var secondDone atomic.Bool
	release := make(chan struct{})
	firstLocked := make(chan struct{})
	go func() {
		_ = db.GetDB().Transaction(func(tx *gorm.DB) error {
			_, err := repo.UpdateTx(context.Background(), tx, orgID, LLMProviderTemplateInput{Handle: "locked", DisplayName: "B"})
			close(firstLocked)
			<-release
			return err
		})
	}()
	<-firstLocked
	done := make(chan error, 1)
	go func() {
		_, err := repo.Update(context.Background(), ou, LLMProviderTemplateInput{Handle: "locked", DisplayName: "C"})
		secondDone.Store(true)
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	assert.False(t, secondDone.Load(), "the second update waits for the first's lock")
	close(release)
	require.NoError(t, <-done)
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
