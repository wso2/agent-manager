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

package backends

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/clickhouse"
)

// clickHouse reads traces from the span table the OTel collector's
// clickhouse exporter writes.
var clickHouse = Backend{
	Name:         "clickhouse",
	Key:          "clickhouse.url",
	Unencrypted:  clickHouseUnencrypted,
	Settings:     clickHouseSettings,
	Open:         clickHouseOpen,
	Cleaner:      clickHouseCleaner,
	Scorer:       clickHouseScorer,
	SchemaReader: clickHouseSchemaReader,
	Migrator:     clickHouseMigrator,
	Init:         clickHouseInit,
	Retention:    clickHouseRetention,
}

// clickHouseUnencrypted warns of an http URL, over which every login's
// password travels unencrypted.
func clickHouseUnencrypted(config func(string) string) string {
	if u, err := url.Parse(config("clickhouse.url")); err == nil && u.Scheme == "http" {
		return "the store's passwords are sent unencrypted; use https beyond the bundled ClickHouse"
	}
	return ""
}

// clickHouseLogins are users.xml's logins, each with its password's reader.
var clickHouseLogins = []obsinit.Login{
	{Name: "migrator", Dir: obsinit.MigrateDir},
	{Name: "reader", Dir: obsinit.ControllerDir},
	{Name: "cleaner", Dir: obsinit.ControllerDir},
	{Name: "scorer", Dir: obsinit.ControllerDir},
	{Name: "writer", Dir: obsinit.CollectorDir},
}

// clickHouseSetupFile is the SQL that creates the logins on your own ClickHouse.
const clickHouseSetupFile = "setup.sql"

// loginName is a login's name in ClickHouse, as users.xml has it.
func loginName(name string) string { return "amp_" + name }

// clickHouseInit is what init writes for ClickHouse: its logins' passwords,
// its users file (users.xml with their hashes and its grants on the
// configured database), the same logins as SQL for your own ClickHouse,
// observability-controller's and the schema step's settings, which name the
// reader, cleaner, scorer and migrator logins, and the collector's exporter
// to that database, which inserts as the writer login.
func clickHouseInit(config func(string) string) (obsinit.Store, error) {
	days, err := ttlDays(config("clickhouse.ttl_days"))
	if err != nil {
		return obsinit.Store{}, err
	}
	database := databaseOr(config("clickhouse.database"))
	if err := clickhouse.CheckDatabase(database); err != nil {
		return obsinit.Store{}, fmt.Errorf("observability: %w", err)
	}
	exporter, err := clickhouse.ExporterConfig(config("clickhouse.url"), database, obsinit.CollectorPasswordFile("writer"))
	if err != nil {
		return obsinit.Store{}, fmt.Errorf("observability: %w", err)
	}
	return obsinit.Store{
		Logins: clickHouseLogins,
		UsersFile: &obsinit.UsersFile{Name: "users.xml", Render: func(passwords map[string]string) ([]byte, error) {
			return clickhouse.UsersFile(database, passwords)
		}},
		SetupFile: &obsinit.UsersFile{Name: clickHouseSetupFile, Render: func(passwords map[string]string) ([]byte, error) {
			return clickhouse.SetupSQL(database, passwords)
		}},
		Exporter: &obsinit.Exporter{ID: "clickhouse", Config: exporter},
		Settings: map[string]map[string]string{
			obsinit.ControllerDir: {
				"clickhouse.url":          config("clickhouse.url"),
				"clickhouse.database":     database,
				"clickhouse.reader_user":  loginName("reader"),
				"clickhouse.cleaner_user": loginName("cleaner"),
				"clickhouse.scorer_user":  loginName("scorer"),
				"clickhouse.ttl_days":     strconv.Itoa(days),
			},
			obsinit.MigrateDir: {
				"clickhouse.url":           config("clickhouse.url"),
				"clickhouse.database":      database,
				"clickhouse.ttl_days":      strconv.Itoa(days),
				"clickhouse.migrator_user": loginName("migrator"),
			},
		},
	}, nil
}

// databaseOr is db, or ClickHouse's default database when db is "".
func databaseOr(db string) string {
	if db == "" {
		return clickhouse.DefaultDatabase
	}
	return db
}

// clickHouseSettings are the keys the ClickHouse backend reads.
var clickHouseSettings = []Setting{
	{Key: "clickhouse.url", Description: "ClickHouse HTTP URL the trace store is at: an http(s) URL with no login, query or fragment. Its certificate is verified for https; http sends the logins' passwords and spans unencrypted, so use it only on a private network."},
	{Key: "clickhouse.database", Default: clickhouse.DefaultDatabase, Description: "The database the span and score tables are in: letters, digits and underscores. The collector init configures writes to it, and the users file init writes grants on it."},
	{Key: "clickhouse.reader_user", Description: "The reader login, which observability-controller reads traces and scores as; required with url."},
	{Key: "clickhouse.reader_password", Description: "The reader login's password.", Secret: true},
	{Key: "clickhouse.cleaner_user", Description: "The login observability-controller deletes a deleted agent's spans and scores as; unset, they are kept until the TTL."},
	{Key: "clickhouse.cleaner_password", Description: "The cleaner login's password.", Secret: true},
	{Key: "clickhouse.scorer_user", Description: "The login observability-controller saves monitor runs' scores as; it may only insert into the score table. Required with url."},
	{Key: "clickhouse.scorer_password", Description: "The scorer login's password.", Secret: true},
	{Key: "clickhouse.migrator_user", Description: "The login that applies the schema; used only by `amp-observability migrate`."},
	{Key: "clickhouse.migrator_password", Description: "The migrator login's password.", Secret: true},
	{Key: "clickhouse.ttl_days", Default: strconv.Itoa(defaultTTLDays), Description: "Days ClickHouse keeps spans; applied by `amp-observability migrate`. A change applies only to spans and scores written or merged after the next migrate. Scores are kept as long, counted from their trace's start; observability-controller keeps ended runs and their totals 400 days, or as long if that is longer."},
}

// defaultTTLDays is how long ClickHouse keeps spans when clickhouse.ttl_days is unset.
const defaultTTLDays = 30

// errNoReader refuses a ClickHouse URL without the reader login, which
// ClickHouse would otherwise take as its default user.
var errNoReader = errors.New("observability: clickhouse.url is set but clickhouse.reader_user is not (" + EnvName("clickhouse.reader_user") + ")")

// clickHouseOpen is the ClickHouse store, read as the reader login.
func clickHouseOpen(config func(string) string) (store.TraceStore, error) {
	cfg := clickhouse.Config{
		URL: config("clickhouse.url"), Database: config("clickhouse.database"),
		User: config("clickhouse.reader_user"), Password: config("clickhouse.reader_password"),
	}
	if cfg.User == "" {
		return nil, errNoReader
	}
	s, err := clickhouse.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	return s, nil
}

// errHalfCleaner refuses a cleaner login without its password, or a password
// without its login, which would fail only at the first span delete.
var errHalfCleaner = errors.New("observability: set both clickhouse.cleaner_user and clickhouse.cleaner_password, or neither (" +
	EnvName("clickhouse.cleaner_user") + ", " + EnvName("clickhouse.cleaner_password") + ")")

// clickHouseCleaner is the ClickHouse store as the cleaner login, or nil
// when that login isn't configured.
func clickHouseCleaner(config func(string) string) (store.Cleaner, error) {
	user, password := config("clickhouse.cleaner_user"), config("clickhouse.cleaner_password")
	switch {
	case user == "" && password == "":
		return nil, nil //nolint:nilnil // no cleaner login: spans stay until the TTL
	case user == "" || password == "":
		return nil, errHalfCleaner
	}
	s, err := clickhouse.New(clickhouse.Config{
		URL: config("clickhouse.url"), Database: config("clickhouse.database"), User: user, Password: password,
	})
	if err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	return s, nil
}

// errNoScorer refuses to start scoring without the scorer login, the only
// login that may insert scores.
var errNoScorer = errors.New("observability: clickhouse.scorer_user is not set (" + EnvName("clickhouse.scorer_user") + "); observability-controller saves scores as that login")

// errNoScorerPassword refuses a scorer login without its password, which
// would fail only at the first save of a run's scores.
var errNoScorerPassword = errors.New("observability: set clickhouse.scorer_password with clickhouse.scorer_user (" +
	EnvName("clickhouse.scorer_password") + ", " + EnvName("clickhouse.scorer_user") + ")")

// clickHouseScorer is the ClickHouse score store as the scorer login.
func clickHouseScorer(config func(string) string) (store.ScoreStore, error) {
	user, password := config("clickhouse.scorer_user"), config("clickhouse.scorer_password")
	switch {
	case user == "":
		return nil, errNoScorer
	case password == "":
		return nil, errNoScorerPassword
	}
	s, err := clickhouse.New(clickhouse.Config{
		URL: config("clickhouse.url"), Database: config("clickhouse.database"), User: user, Password: password,
	})
	if err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	return s, nil
}

// clickHouseSchemaReader is the ClickHouse schema as the reader login, which
// may read what was applied.
func clickHouseSchemaReader(config func(string) string) (store.Schema, error) {
	cfg := clickhouse.SchemaConfig{
		URL: config("clickhouse.url"), Database: config("clickhouse.database"),
		User: config("clickhouse.reader_user"), Password: config("clickhouse.reader_password"),
	}
	if cfg.User == "" {
		return nil, errNoReader
	}
	s, err := clickhouse.NewSchema(cfg, clickhouse.Migrations())
	if err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	return s, nil
}

// errNoMigrator refuses to migrate without the migrator login, which
// ClickHouse would otherwise take as its default user.
var errNoMigrator = errors.New("observability: clickhouse.migrator_user is not set (" + EnvName("clickhouse.migrator_user") + ")")

// clickHouseMigrator is the ClickHouse schema, applied as the migrator login.
func clickHouseMigrator(config func(string) string) (store.Schema, error) {
	days, err := ttlDays(config("clickhouse.ttl_days"))
	if err != nil {
		return nil, err
	}
	cfg := clickhouse.SchemaConfig{
		URL: config("clickhouse.url"), Database: config("clickhouse.database"),
		User: config("clickhouse.migrator_user"), Password: config("clickhouse.migrator_password"),
		TTLDays: days,
	}
	if cfg.User == "" {
		return nil, errNoMigrator
	}
	s, err := clickhouse.NewSchema(cfg, clickhouse.Migrations())
	if err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	return s, nil
}

// clickHouseRetention is how long ClickHouse keeps spans: clickhouse.ttl_days.
func clickHouseRetention(config func(string) string) (time.Duration, error) {
	days, err := ttlDays(config("clickhouse.ttl_days"))
	return time.Duration(days) * 24 * time.Hour, err
}

// ttlDays is the configured span retention in days.
func ttlDays(v string) (int, error) {
	if v == "" {
		return defaultTTLDays, nil
	}
	days, err := strconv.Atoi(v)
	if err != nil || days <= 0 {
		return 0, fmt.Errorf("observability: clickhouse.ttl_days must be a positive number of days, not %q (%s)", v, EnvName("clickhouse.ttl_days"))
	}
	return days, nil
}
