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

package migrate_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/tests/modules/testmod"
)

func TestApplyOnPostgres(t *testing.T) {
	g := dbtest.PostgresAdmin(t, dbtest.ScratchPostgres(t, "migrate"))
	mods := []modkit.Module{testmod.Module()}
	require.NoError(t, migrate.ApplyAll(context.Background(), g, config.DBDriverPostgres, mods))
	require.NoError(t, migrate.ApplyAll(context.Background(), g, config.DBDriverPostgres, mods), "a second run applies nothing")
	require.Len(t, recorded(t, g), 3)
}

// Check finds schema_migrations through search_path, as every query does, and
// names both cases when it can't.
func TestPostgresCheckFollowsSearchPath(t *testing.T) {
	ctx := context.Background()
	scratch := dbtest.PostgresAdmin(t, dbtest.ScratchPostgres(t, "migratepath"))
	dbtest.OneSession(t, scratch)
	cs, err := migrate.Components(config.DBDriverPostgres, nil)
	require.NoError(t, err)
	require.NoError(t, scratch.Exec(`CREATE SCHEMA amp`).Error)
	require.NoError(t, scratch.Exec(`SET search_path = amp`).Error)
	_, err = migrate.Apply(ctx, scratch, config.DBDriverPostgres, cs)
	require.NoError(t, err)
	require.NoError(t, migrate.Check(ctx, scratch, config.DBDriverPostgres, cs))

	require.NoError(t, scratch.Exec(`SET search_path = public`).Error)
	err = migrate.Check(ctx, scratch, config.DBDriverPostgres, cs)
	require.Error(t, err)
	require.Contains(t, err.Error(), "search_path")
}
