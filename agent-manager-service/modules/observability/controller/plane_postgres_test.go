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

package controller

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/planedb"
)

func init() { postgresPlaneDB = scratchPlaneDB }

// scratchPlaneDB is a throwaway PostgreSQL database on the configured server, opened as observability-controller opens
// its own, which makes the plane's tables from nothing; false when the tier is not on PostgreSQL.
func scratchPlaneDB(t *testing.T) (*gorm.DB, bool) {
	t.Helper()
	if config.GetConfig().Database.Driver != config.DBDriverPostgres {
		return nil, false
	}
	server := config.GetConfig().DBServer
	// The plane makes its own tables, so it logs in as the admin role, the way dbtest.PostgresAdmin picks it.
	user, password := server.User, server.Password
	if u := os.Getenv("TEST_DB_ADMIN_USER"); u != "" {
		user, password = u, os.Getenv("TEST_DB_ADMIN_PASSWORD")
	}
	c := planedb.Config{
		URL:  fmt.Sprintf("postgres://%s:%d/%s?sslmode=disable", server.Host, server.Port, dbtest.ScratchPostgres(t, "obsplane")),
		User: user, Password: password,
	}
	db, err := planedb.Open(context.Background(), c, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { planedb.Close(db) })
	applied, err := planedb.Migrate(context.Background(), db)
	require.NoError(t, err)
	require.Zero(t, applied, "a second start applies nothing")
	return db, true
}
