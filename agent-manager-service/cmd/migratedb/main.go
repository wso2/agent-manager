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

// Command migratedb creates the tables of a SQLite database for the
// integration tests, which need them before any test binary starts. amp serve
// does the same on start; PostgreSQL is created from schema.sql instead.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	dbmigrations "github.com/wso2/agent-manager/agent-manager-service/db_migrations"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/all" // the modules amp ships
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "migratedb:", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.Load(""); err != nil {
		return err
	}
	driver := config.GetConfig().Database.Driver
	if driver != config.DBDriverSQLite {
		return fmt.Errorf("only SQLite is migrated here; the %s database is created from schema.sql", driver)
	}
	if err := dbmigrations.Migrate(); err != nil {
		return err
	}
	_, err := modhost.New(db.GetDB(), driver, slog.Default()).Migrate(context.Background())
	return err
}
