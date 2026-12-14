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
package managed

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// Every path takes the core row's lock before any module row, so two writers of one row never deadlock. On
// SQLite one writer runs at a time, so these only prove something on PostgreSQL.

const lockOrderRounds = 20

// moduleRow stands for a row a module writes after the core's: an environment, which any test may create.
func moduleRow(tx *gorm.DB, org uuid.UUID, name string) error {
	now := dbx.Now()
	return tx.Create(&models.Environment{
		ID: uuid.New(), OrgID: org, Name: name, DisplayName: name, CreatedAt: now, UpdatedAt: now,
	}).Error
}

// race runs a and b at once, n times, and fails on a deadlock in either.
func race(t *testing.T, a, b func(round int) error) {
	t.Helper()
	if db.GetDB().Name() != "postgres" {
		t.Skip("one writer at a time on SQLite: there is no lock order to test")
	}
	for round := range lockOrderRounds {
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, fn := range []func(int) error{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[i] = fn(round)
			}()
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			var pgErr *pgconn.PgError
			if err != nil && asPg(err, &pgErr) && pgErr.Code == "40P01" {
				t.Fatalf("round %d: writer %d deadlocked: %v", round, i, err)
			}
		}
	}
}

func asPg(err error, target **pgconn.PgError) bool {
	return errors.As(err, target)
}

// sharedRow is one module row every unit of a test updates after its core write, so two units contend on it
// as they do on the core row: a writer that took them in the other order would deadlock.
func (f *fixture) sharedRow(t *testing.T) {
	t.Helper()
	require.NoError(t, moduleRow(db.GetDB(), f.org, "shared-module-row"))
}

// unit is a module's unit of work: the core write, then the module's row.
func (f *fixture) unit(fn func(tx *gorm.DB) error, _ string) error {
	return db.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := fn(tx); err != nil && !dbx.Retryable(err) {
			return nil // a refused write ends the unit without its row; only a deadlock fails the test
		} else if err != nil {
			return err
		}
		return tx.Model(&models.Environment{}).Where("org_id = ? AND name = ?", f.org, "shared-module-row").
			Update("updated_at", dbx.Now()).Error
	})
}

func TestApplyVersusRESTUpdateDoesNotDeadlock(t *testing.T) {
	f := newFixture(t)
	f.sharedRow(t)
	_, err := f.apply("ai-gateway", models.ManagedKindLLMProvider, provider("shared", "sk"), 1)
	require.NoError(t, err)
	race(t,
		func(round int) error {
			return f.unit(func(tx *gorm.DB) error {
				_, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindLLMProvider,
					provider("shared", "sk"), int64(10+round), "prod-eu")
				return err
			}, fmt.Sprintf("apply-%d", round))
		},
		func(int) error {
			_, err := f.repos.providers.Update(context.Background(), f.ou, repositories.LLMProviderInput{
				Handle: "shared", DisplayName: "shared", Template: "openai",
				Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1"}},
			})
			return err
		})
}

// finalizeWritesARow is a delete hook that writes a module row in the delete's transaction, as the AI Gateway's
// teardown does.
type finalizeWritesARow struct{ org uuid.UUID }

func (h finalizeWritesARow) Begin(context.Context, string) coreext.Operation    { return h }
func (h finalizeWritesARow) Capability(string) (any, bool)                      { return nil, false }
func (h finalizeWritesARow) Emit(context.Context, *gorm.DB, modkit.Event) error { return nil }
func (h finalizeWritesARow) Run(_ context.Context, tx *gorm.DB, phase modkit.Phase, _ modkit.HookRequest) error {
	if phase != modkit.Finalize {
		return nil
	}
	return moduleRow(tx, h.org, "teardown-"+uuid.NewString())
}

func TestApplyVersusDeleteOfReleasedRowDoesNotDeadlock(t *testing.T) {
	f := newFixture(t)
	f.sharedRow(t)
	coreext.Set(finalizeWritesARow{org: f.org})
	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })
	race(t,
		func(round int) error {
			return f.unit(func(tx *gorm.DB) error {
				_, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindMCPServer,
					server(fmt.Sprintf("released-%d", round)), 1, "prod-eu")
				return err
			}, fmt.Sprintf("apply-%d", round))
		},
		func(round int) error {
			h := fmt.Sprintf("released-%d", round)
			_, err := f.repos.servers.Create(context.Background(), f.ou, repositories.MCPServerInput{
				Handle: h, DisplayName: h, Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com"},
			})
			if created := err == nil; !created {
				return err // the import created it first: a clash, not a deadlock
			}
			return f.repos.servers.Delete(context.Background(), f.ou, h)
		})
}

func TestApplyVersusReleaseSweepDoesNotDeadlock(t *testing.T) {
	f := newFixture(t)
	f.sharedRow(t)
	race(t,
		func(round int) error {
			return f.unit(func(tx *gorm.DB) error {
				_, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindMCPServer,
					server("swept"), int64(10+round), "prod-eu")
				return err
			}, fmt.Sprintf("apply-%d", round))
		},
		func(round int) error {
			return f.unit(func(tx *gorm.DB) error {
				return f.svc.Release(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindMCPServer, "swept")
			}, fmt.Sprintf("sweep-%d", round))
		})
}

// A provider import locks its organization template before the provider, as a unit that changes the template
// and then the provider does, so the two cannot each hold what the other waits for.
func TestApplyVersusTemplateThenProviderDoesNotDeadlock(t *testing.T) {
	f := newFixture(t)
	f.sharedRow(t)
	_, err := f.apply("ai-gateway", models.ManagedKindLLMProviderTemplate, template("own"), 1)
	require.NoError(t, err)
	onOwn := func() managedv1.Provider {
		p := provider("on-own", "sk")
		p.Template = "own"
		return p
	}
	_, err = f.apply("ai-gateway", models.ManagedKindLLMProvider, onOwn(), 1)
	require.NoError(t, err)
	race(t,
		func(round int) error {
			return f.unit(func(tx *gorm.DB) error {
				_, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindLLMProvider,
					onOwn(), int64(100+2*round), "prod-eu")
				return err
			}, "")
		},
		func(round int) error {
			return f.unit(func(tx *gorm.DB) error {
				if _, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindLLMProviderTemplate,
					template("own"), int64(100+2*round), "prod-eu"); err != nil {
					return err
				}
				_, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindLLMProvider,
					onOwn(), int64(101+2*round), "prod-eu")
				return err
			}, "")
		})
}
