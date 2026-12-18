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

// Package planedb is the observability plane's own database, PostgreSQL or
// SQLite, which only observability-controller opens. Its tables are
// rendered from schema/ by make schema, as a module's are, and applied when
// it is opened.
package planedb

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

//go:embed migrations
var migrations embed.FS

// The databases the plane's own database may be.
const (
	SQLite   = "sqlite"
	Postgres = "postgres"
)

const (
	// migrationsTable records the applied migrations, in the core's layout.
	migrationsTable = "schema_migrations"
	// component names the plane's migrations in migrationsTable; coreComponent names Agent Manager's.
	component     = "observability-plane"
	coreComponent = "core"
	// statementEnd ends every statement in a rendered migration.
	statementEnd = ";\n"
	// migrateLock is the PostgreSQL advisory lock that makes copies starting together migrate in turn.
	migrateLock = 7216041893
	// busyTimeout is how long a SQLite writer waits for the write lock.
	busyTimeout = 5 * time.Second
	// slowQuery is how long a statement may take before it is logged.
	slowQuery = time.Second
)

// urlSettings are the only settings a PostgreSQL URL may carry: the rest would change the login, the host or the
// database checked here, or reach the server as startup settings.
var urlSettings = []string{"sslmode", "sslrootcert", "sslcert", "sslkey", "connect_timeout", "application_name"}

// migrationsDDL creates migrationsTable on either database.
const migrationsDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
    component VARCHAR(63) NOT NULL,
    version VARCHAR(255) NOT NULL,
    checksum VARCHAR(64) NOT NULL,
    applied_at TIMESTAMP NOT NULL,
    PRIMARY KEY (component, version)
)`

// Config says where the database is.
type Config struct {
	// URL is a PostgreSQL database, postgres://host[:port]/name with no login and only urlSettings in its query; empty means the SQLite file.
	URL string
	// User and Password are the PostgreSQL login.
	User     string
	Password string
	// File is the SQLite database file, used when URL is empty.
	File string
}

// Driver is the database the config names.
func (c Config) Driver() string {
	if c.URL == "" {
		return SQLite
	}
	return Postgres
}

// dsn is the connection string; errors never hold the password.
func (c Config) dsn() (string, error) {
	if c.Driver() == SQLite {
		if c.File == "" {
			return "", errors.New("no SQLite file is set")
		}
		q := url.Values{}
		q.Add("_pragma", "foreign_keys(1)")
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeout.Milliseconds()))
		// Every transaction starts with the write lock, so one that reads and then writes never fails to upgrade.
		q.Set("_txlock", "immediate")
		// Times as text that sorts in time order.
		q.Set("_time_format", "sqlite")
		return "file:" + c.File + "?" + q.Encode(), nil
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" || u.User != nil ||
		strings.Trim(u.Path, "/") == "" || u.Fragment != "" {
		return "", errors.New("the database URL must be postgres://host[:port]/name, with no login")
	}
	for key := range u.Query() {
		if !slices.Contains(urlSettings, key) {
			return "", fmt.Errorf("the database URL may carry only these settings: %s", strings.Join(urlSettings, ", "))
		}
	}
	if c.User == "" {
		return "", errors.New("the database user is not set")
	}
	u.User = url.UserPassword(c.User, c.Password)
	return u.String(), nil
}

// Open connects to the database and applies the migrations it doesn't have yet.
func Open(ctx context.Context, c Config, log *slog.Logger) (*gorm.DB, error) {
	dsn, err := c.dsn()
	if err != nil {
		return nil, err
	}
	var dialector gorm.Dialector
	if c.Driver() == SQLite {
		if err := os.MkdirAll(filepath.Dir(c.File), 0o700); err != nil {
			return nil, fmt.Errorf("creating the SQLite file's folder: %w", err)
		}
		dialector = sqlitedialect.Open(dsn)
	} else {
		dialector = postgres.Open(dsn)
	}
	settings := &gorm.Config{
		// The statement's shape and timing, never its values: they hold sources and the sealed judge key.
		Logger: logger.New(logWriter{log}, logger.Config{
			SlowThreshold: slowQuery, IgnoreRecordNotFoundError: true, ParameterizedQueries: true, LogLevel: logger.Warn,
		}),
		NowFunc: dbx.Now,
	}
	db, err := gorm.Open(dialector, settings)
	// Setting a new SQLite file's journal mode doesn't wait for another copy that is opening the file, so it is tried again.
	for deadline := time.Now().Add(busyTimeout); err != nil && c.Driver() == SQLite && strings.Contains(err.Error(), "SQLITE_BUSY") && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		db, err = gorm.Open(dialector, settings)
	}
	if err != nil {
		return nil, errors.New("opening the database failed: " + redact(err, c.Password))
	}
	if _, err := Migrate(ctx, db); err != nil {
		Close(db)
		return nil, err
	}
	return db, nil
}

// Close closes db's connections.
func Close(db *gorm.DB) {
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

// redact is err's text without the password.
func redact(err error, password string) string {
	if password == "" {
		return err.Error()
	}
	return strings.ReplaceAll(strings.ReplaceAll(err.Error(), url.QueryEscape(password), "***"), password, "***")
}

// logWriter sends GORM's warnings to log.
type logWriter struct{ log *slog.Logger }

func (w logWriter) Printf(format string, args ...any) {
	w.log.Warn("observability-controller: database: " + fmt.Sprintf(format, args...))
}

// migration is one rendered migration file.
type migration struct {
	version    string
	statements []string
	checksum   string
}

// files are the migrations for driver, in version order.
func files(driver string) ([]migration, error) {
	entries, err := fs.ReadDir(migrations, path.Join("migrations", driver))
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		body, err := fs.ReadFile(migrations, path.Join("migrations", driver, e.Name()))
		if err != nil {
			return nil, err
		}
		stmts := statements(string(body))
		sum := sha256.Sum256([]byte(strings.Join(stmts, statementEnd)))
		out = append(out, migration{version: strings.TrimSuffix(e.Name(), ".sql"), statements: stmts, checksum: hex.EncodeToString(sum[:])})
	}
	slices.SortFunc(out, func(a, b migration) int { return strings.Compare(a.version, b.version) })
	return out, nil
}

// statements splits a rendered migration, dropping comment lines.
func statements(body string) []string {
	var out []string
	for chunk := range strings.SplitSeq(strings.ReplaceAll(body, "\r\n", "\n"), statementEnd) {
		var lines []string
		for line := range strings.SplitSeq(chunk, "\n") {
			if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "--") {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			out = append(out, strings.Join(lines, "\n"))
		}
	}
	return out
}

// Migrate applies the migrations db doesn't have, in order and in one transaction, and returns how many it applied.
// Copies that start together apply them once. It refuses Agent Manager's own database, a recorded migration that
// changed, and a database newer than this build.
func Migrate(ctx context.Context, db *gorm.DB) (int, error) {
	driver := db.Name()
	all, err := files(driver)
	if err != nil {
		return 0, fmt.Errorf("reading the %s migrations: %w", driver, err)
	}
	applied := 0
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if driver == Postgres {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", migrateLock).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec(migrationsDDL).Error; err != nil {
			return fmt.Errorf("creating %s: %w", migrationsTable, err)
		}
		var rows []struct {
			Component string
			Version   string
			Checksum  string
		}
		if err := tx.Raw("SELECT component, version, checksum FROM " + migrationsTable).Scan(&rows).Error; err != nil {
			return fmt.Errorf("reading %s: %w", migrationsTable, err)
		}
		recorded := map[string]string{}
		for _, r := range rows {
			if r.Component == coreComponent {
				return errors.New("this is Agent Manager's database: give observability-controller a database of its own")
			}
			if r.Component == component {
				recorded[r.Version] = r.Checksum
			}
		}
		for _, m := range all {
			sum, ok := recorded[m.version]
			delete(recorded, m.version)
			switch {
			case ok && sum != m.checksum:
				return fmt.Errorf("migration %s changed after it was applied: reset this development database", m.version)
			case ok:
				continue
			}
			for _, stmt := range m.statements {
				if err := tx.Exec(stmt).Error; err != nil {
					return fmt.Errorf("migration %s: %w", m.version, err)
				}
			}
			if err := tx.Exec("INSERT INTO "+migrationsTable+" (component, version, checksum, applied_at) VALUES (?, ?, ?, ?)",
				component, m.version, m.checksum, dbx.Now()).Error; err != nil {
				return fmt.Errorf("recording migration %s: %w", m.version, err)
			}
			applied++
		}
		for version := range recorded {
			return fmt.Errorf("migration %s is applied but not part of this build: the database is newer than this build", version)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("migrating the observability plane's database: %w", err)
	}
	return applied, nil
}
