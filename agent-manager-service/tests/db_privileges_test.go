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

package tests

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
)

// On PostgreSQL the runner connects the server as a role that cannot change
// the schema, so the suite fails if the server ever needs to.
func TestServerLoginCannotChangeTheSchema(t *testing.T) {
	if config.GetConfig().Database.Driver != config.DBDriverPostgres || os.Getenv("TEST_DB_ADMIN_USER") == "" {
		t.Skip("needs PostgreSQL provisioned by scripts/run_tests_isolated.sh")
	}
	var schemaCreate, databaseCreate bool
	require.NoError(t, db.GetDB().Raw(`SELECT has_schema_privilege(current_user, 'public', 'CREATE'),
		has_database_privilege(current_user, current_database(), 'CREATE')`).Row().Scan(&schemaCreate, &databaseCreate))
	require.False(t, schemaCreate, "the server's login can create tables")
	require.False(t, databaseCreate, "the server's login can create schemas")
}
