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

package observability

import (
	"io/fs"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
)

func init() { postgresQueueDB = scratchQueueDB }

// scratchQueueDB is a throwaway database with the module's tables on the
// configured server, when the tier runs on PostgreSQL.
func scratchQueueDB(t *testing.T) (*gorm.DB, bool) {
	t.Helper()
	if config.GetConfig().Database.Driver != config.DBDriverPostgres {
		return nil, false
	}
	db := dbtest.PostgresAdmin(t, dbtest.ScratchPostgres(t, "obsqueue"))
	files, err := fs.Glob(migrations, "migrations/postgres/*.sql")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		sql, err := fs.ReadFile(migrations, f)
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(sql)).Error, f)
	}
	return db, true
}
