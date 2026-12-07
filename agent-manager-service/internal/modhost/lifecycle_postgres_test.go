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

package modhost_test

import (
	"testing"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
)

func init() { postgresDatabase = scratchPostgres }

// scratchPostgres creates a throwaway database on the configured server, when
// the tier runs on PostgreSQL.
func scratchPostgres(t *testing.T) (database, bool) {
	if config.GetConfig().Database.Driver != config.DBDriverPostgres {
		return database{}, false
	}
	name := dbtest.ScratchPostgres(t, "modhost")
	return database{driver: config.DBDriverPostgres, open: func(t *testing.T) *gorm.DB {
		return dbtest.PostgresAdmin(t, name)
	}}, true
}
