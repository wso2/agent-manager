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

package cli

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// credModule exists only in this test: a module with two
// service workloads.
type credModule struct{}

func (credModule) Manifest() modkit.Manifest {
	return modkit.Manifest{
		Name: "t-cred", CoreAPI: modkit.CoreAPIVersion,
		Workloads: []modkit.WorkloadSpec{
			{Name: "svc", Kind: modkit.WorkloadService, Scopes: []string{"s"}, Protocols: []string{"t-cred/v1"}},
			{Name: "other", Kind: modkit.WorkloadService, Scopes: []string{"s"}, Protocols: []string{"t-cred/v1"}},
		},
	}
}
func (credModule) Migrations() fs.FS                           { return nil }
func (credModule) DeleteHooks(modkit.Hooks)                    {}
func (credModule) Start(context.Context, modkit.Runtime) error { return nil }

// credHost is a host on a fresh SQLite database with credModule on, or with
// every module off.
func credHost(t *testing.T, on ...string) *modhost.Host {
	t.Helper()
	// Not t.TempDir: the host may still touch the database as the test ends,
	// which would fail its removal.
	dir, err := os.MkdirTemp("", "cli-credential-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	g, err := gorm.Open(sqlitedialect.Open("file:"+filepath.Join(dir, "amp.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_time_format=sqlite"),
		&gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := g.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, migrate.ApplyAll(ctx, g, "sqlite", []modkit.Module{credModule{}}))
	h := modhost.NewWith(g, "sqlite", slog.New(slog.DiscardHandler), []modkit.Module{credModule{}})
	h.Passive = true
	require.NoError(t, h.Boot(ctx, on))
	return h
}

func TestCredentialRefusedForOffModule(t *testing.T) {
	t.Setenv("AMP_MODULES", "")
	h := credHost(t)
	ctx := audit.WithRecorder(context.Background(), audit.NewNoopRecorder())
	_, err := h.IssueCredential(ctx, "t-cred", "svc", "svc")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `module "t-cred" is off in amp.yaml (list it under modules: and restart)`)
}

// Under Compose, AMP_MODULES decides which modules are on, so the refusal
// names it rather than amp.yaml.
func TestCredentialRefusalNamesAMPModules(t *testing.T) {
	t.Setenv("AMP_MODULES", "ai-gateway")
	h := credHost(t)
	ctx := audit.WithRecorder(context.Background(), audit.NewNoopRecorder())
	_, err := h.IssueCredential(ctx, "t-cred", "svc", "svc")
	require.Error(t, err)
	assert.Equal(t, `module "t-cred" is off (AMP_MODULES=ai-gateway) (add it to AMP_MODULES and restart)`, err.Error())
}

// TestKeptCredentialIsOnlyOneTheDatabaseHolds: an --out file is kept only
// while the database holds its credential for that workload, so one left
// from a reset database or a revoked credential is replaced.
func TestKeptCredentialIsOnlyOneTheDatabaseHolds(t *testing.T) {
	h := credHost(t, "t-cred")
	ctx := audit.WithRecorder(context.Background(), audit.NewNoopRecorder())
	cred, err := h.IssueCredential(ctx, "t-cred", "svc", "svc")
	require.NoError(t, err)
	dir := t.TempDir()
	file := func(body string) string {
		p := filepath.Join(dir, "credential")
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}

	kept, err := keptCredential(ctx, h, "t-cred", "svc", filepath.Join(dir, "missing"))
	require.NoError(t, err)
	assert.False(t, kept, "a missing file")
	for body, want := range map[string]bool{cred.Secret + "\n": true, "\n": false, "garbage\n": false, cred.ID + ".wrong\n": false} {
		kept, err := keptCredential(ctx, h, "t-cred", "svc", file(body))
		require.NoError(t, err)
		assert.Equal(t, want, kept, "%q", body)
	}
	kept, err = keptCredential(ctx, h, "t-cred", "other", file(cred.Secret))
	require.NoError(t, err)
	assert.False(t, kept, "another workload's credential")

	require.NoError(t, h.RevokeCredential(ctx, "t-cred", cred.ID))
	kept, err = keptCredential(ctx, h, "t-cred", "svc", file(cred.Secret))
	require.NoError(t, err)
	assert.False(t, kept, "a revoked credential")
}
