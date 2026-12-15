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

package db_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// The cases run against the baseline schema on every database: see dbx_sqlite_test.go and dbx_postgres_test.go.

func newID() string { return uuid.Must(uuid.NewV7()).String() }

func seedOrg(t *testing.T, db *gorm.DB) string {
	t.Helper()
	return newID()
}

type outboxRow struct {
	ID          string `gorm:"primaryKey"`
	OrgID       string
	Body        string
	AvailableAt time.Time
}

func (outboxRow) TableName() string { return "event_outbox" }

func runInsertIfAbsentAndUpsert(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	row := outboxRow{ID: newID(), OrgID: org, Body: `{"n":1}`, AvailableAt: dbx.Now()}

	inserted, err := dbx.InsertIfAbsent(db, &row)
	require.NoError(t, err)
	assert.True(t, inserted)
	dup := row
	inserted, err = dbx.InsertIfAbsent(db, &dup)
	require.NoError(t, err)
	assert.False(t, inserted)

	// Inside a transaction the duplicate must not poison it (PostgreSQL aborts a transaction on a failed statement).
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		dup := row
		dup.Body = `{"n":2}`
		inserted, err := dbx.Upsert(tx, &dup, func(tx *gorm.DB) error {
			return tx.Model(&outboxRow{}).Where("id = ?", row.ID).Update("body", dup.Body).Error
		})
		require.NoError(t, err)
		assert.False(t, inserted)
		return tx.Model(&outboxRow{}).Where("id = ?", row.ID).Update("available_at", dbx.Now()).Error
	}))
	var got outboxRow
	require.NoError(t, db.Where("id = ?", row.ID).Take(&got).Error)
	assert.JSONEq(t, `{"n":2}`, got.Body)
}

func runConcurrentClaims(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	now := dbx.Now()
	const total = 40
	for i := 0; i < total; i++ {
		require.NoError(t, db.Create(&outboxRow{ID: newID(), OrgID: org, Body: "{}", AvailableAt: now.Add(-time.Second)}).Error)
	}
	// Not due yet: must never be claimed.
	require.NoError(t, db.Create(&outboxRow{ID: newID(), OrgID: org, Body: "{}", AvailableAt: now.Add(time.Hour)}).Error)

	var (
		mu    sync.Mutex
		seen  = map[string]int{}
		wg    sync.WaitGroup
		errCh = make(chan error, 5)
	)
	for w := 0; w < 5; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				got, err := dbx.ClaimRows(context.Background(), db, dbx.Claim{
					Table: "event_outbox", Key: []string{"id"}, Limit: 3, Now: now, Lease: time.Minute,
					Due: func(q *gorm.DB) *gorm.DB { return q.Where("available_at <= ?", now).Order("available_at, id") },
				})
				if err != nil {
					errCh <- err
					return
				}
				if len(got.Keys) == 0 {
					return
				}
				mu.Lock()
				for _, k := range got.Keys {
					seen[fmt.Sprint(k[0])]++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}
	assert.Len(t, seen, total, "every due row is claimed")
	for id, n := range seen {
		assert.Equal(t, 1, n, "row %s claimed once", id)
	}

	// Leases expire: a later claim takes the rows back.
	later := now.Add(2 * time.Minute)
	got, err := dbx.ClaimRows(context.Background(), db, dbx.Claim{
		Table: "event_outbox", Key: []string{"id"}, Limit: 100, Now: later, Lease: time.Minute,
		Due: func(q *gorm.DB) *gorm.DB { return q.Where("available_at <= ?", later) },
	})
	require.NoError(t, err)
	assert.Len(t, got.Keys, total)
}

func runCompositeKeyClaim(t *testing.T, db *gorm.DB) {
	now := dbx.Now()
	// A queue keyed by two columns, as the AI Gateway's render queue is.
	ddl := `CREATE TABLE IF NOT EXISTS claim_pairs (
		a VARCHAR(36) NOT NULL, b VARCHAR(36) NOT NULL, next_attempt_at TIMESTAMP NOT NULL,
		claimed_by VARCHAR(64), claimed_until TIMESTAMP, PRIMARY KEY (a, b))`
	if db.Name() == "sqlserver" {
		// No IF NOT EXISTS there, and TIMESTAMP is a row version, not a time.
		ddl = `IF OBJECT_ID(N'claim_pairs', N'U') IS NULL CREATE TABLE claim_pairs (
		a NVARCHAR(36) NOT NULL, b NVARCHAR(36) NOT NULL, next_attempt_at DATETIMEOFFSET(6) NOT NULL,
		claimed_by NVARCHAR(64), claimed_until DATETIMEOFFSET(6), PRIMARY KEY (a, b))`
	}
	require.NoError(t, db.Exec(ddl).Error)
	require.NoError(t, db.Exec(`DELETE FROM claim_pairs`).Error)
	group := newID()
	for i := 0; i < 3; i++ {
		require.NoError(t, db.Exec(`INSERT INTO claim_pairs (a, b, next_attempt_at) VALUES (?, ?, ?)`, newID(), group, now).Error)
	}
	claim := dbx.Claim{
		Table: "claim_pairs", Key: []string{"a", "b"}, Limit: 2, Now: now, Lease: time.Minute,
		Due: func(q *gorm.DB) *gorm.DB { return q.Where("b = ? AND next_attempt_at <= ?", group, now) },
	}
	first, err := dbx.ClaimRows(context.Background(), db, claim)
	require.NoError(t, err)
	assert.Len(t, first.Keys, 2)
	second, err := dbx.ClaimRows(context.Background(), db, claim)
	require.NoError(t, err)
	assert.Len(t, second.Keys, 1, "only the unclaimed row is left")
}

func runLocks(t *testing.T, db *gorm.DB) {
	ctx, now := context.Background(), dbx.Now()
	ok, err := dbx.TryLock(ctx, db, "locks", "agent_identity.reconciler", "a", now, time.Minute)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = dbx.TryLock(ctx, db, "locks", "agent_identity.reconciler", "b", now, time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "held by a")
	ok, err = dbx.TryLock(ctx, db, "locks", "agent_identity.reconciler", "a", now.Add(30*time.Second), time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "the owner renews")
	ok, err = dbx.TryLock(ctx, db, "locks", "agent_identity.reconciler", "b", now.Add(5*time.Minute), time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "an expired lease is taken over")
	require.NoError(t, dbx.Unlock(ctx, db, "locks", "agent_identity.reconciler", "b"))
	ok, err = dbx.TryLock(ctx, db, "locks", "agent_identity.reconciler", "c", now, time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "free after unlock")

	_, err = dbx.TryLock(ctx, db, "locks", "no.such.lock", "a", now, time.Minute)
	assert.ErrorIs(t, err, dbx.ErrLockNotSeeded)
}

func runLockRowAndKeyset(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	now := dbx.Now()
	locked := newID()
	require.NoError(t, db.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'locked', 'P', ?, ?)",
		locked, seedOrg(t, db), now, now).Error)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return dbx.LockRow(tx, "projects", "id", "id = ?", locked)
	}))
	assert.ErrorIs(t, dbx.LockRow(db, "projects", "id", "id = ?", newID()), gorm.ErrRecordNotFound)

	for _, name := range []string{"a", "b", "c"} {
		require.NoError(t, db.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, ?, 'P', ?, ?)",
			newID(), org, name, now, now).Error)
	}
	var names []string
	q := dbx.After(db.Table("projects").Where("org_id = ?", org), []string{"org_id", "name"}, []any{org, "a"})
	require.NoError(t, q.Order("org_id, name").Pluck("name", &names).Error)
	assert.Equal(t, []string{"b", "c"}, names)
}

func insertProject(db *gorm.DB, org, name string) error {
	now := dbx.Now()
	return db.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, ?, 'P', ?, ?)",
		newID(), org, name, now, now).Error
}

func countProjects(t *testing.T, db *gorm.DB, org string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Table("projects").Where("org_id = ?", org).Count(&n).Error)
	return n
}

// A duplicate key inside a savepoint leaves the transaction usable once rolled back to it, and a released savepoint
// keeps its writes.
func runSavepoints(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	require.NoError(t, insertProject(db, org, "taken"))
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.SavePoint("sp_dup").Error)
		err := insertProject(tx, org, "taken")
		require.Error(t, err)
		require.NoError(t, dbx.RollbackToSavepoint(tx, "sp_dup"))

		require.NoError(t, tx.SavePoint("sp_keep").Error)
		require.NoError(t, insertProject(tx, org, "kept"))
		require.NoError(t, dbx.ReleaseSavepoint(tx, "sp_keep"))
		return insertProject(tx, org, "after")
	}))
	assert.Equal(t, int64(3), countProjects(t, db, org))
}

// Two reads in one snapshot see the same rows while another connection commits between them.
func runReadSnapshot(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	require.NoError(t, insertProject(db, org, "first"))
	require.NoError(t, dbx.ReadSnapshot(db, func(tx *gorm.DB) error {
		before := countProjects(t, tx, org)
		require.NoError(t, insertProject(db, org, "second"))
		assert.Equal(t, before, countProjects(t, tx, org), "the snapshot doesn't see a later commit")
		return nil
	}))
	assert.Equal(t, int64(2), countProjects(t, db, org))
}

// Two transactions update the same two rows in opposite order, so one is chosen as the deadlock victim; RetryTx runs
// it again and both finish. Inside the victim, rolling back to a savepoint fails on SQL Server, which ends the whole
// transaction, and says so with ErrTxEnded.
func runDeadlockRetries(t *testing.T, db *gorm.DB) {
	if db.Name() == "sqlite" {
		t.Skip("SQLite runs one writer at a time, so it never deadlocks")
	}
	a, b := "deadlock-"+newID(), "deadlock-"+newID()
	for _, name := range []string{a, b} {
		require.NoError(t, db.Exec("INSERT INTO locks (name) VALUES (?)", name).Error)
	}
	var (
		barrier  sync.WaitGroup
		mu       sync.Mutex
		attempts int
		ended    []error
	)
	barrier.Add(2)
	run := func(first, second, owner string) error {
		once := sync.Once{}
		return dbx.RetryTx(context.Background(), db, func(tx *gorm.DB) error {
			mu.Lock()
			attempts++
			mu.Unlock()
			if err := tx.Exec("UPDATE locks SET owner = ? WHERE name = ?", owner, first).Error; err != nil {
				return err
			}
			once.Do(func() { barrier.Done(); barrier.Wait() })
			if err := tx.SavePoint("sp_second").Error; err != nil {
				return err
			}
			err := tx.Exec("UPDATE locks SET owner = ? WHERE name = ?", owner, second).Error
			if err != nil {
				rbErr := dbx.RollbackToSavepoint(tx, "sp_second")
				mu.Lock()
				ended = append(ended, rbErr)
				mu.Unlock()
			}
			return err
		})
	}
	errs := make(chan error, 2)
	go func() { errs <- run(a, b, "one") }()
	go func() { errs <- run(b, a, "two") }()
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	assert.Greater(t, attempts, 2, "one transaction was the deadlock victim and ran again")
	require.Len(t, ended, 1)
	if db.Name() == "sqlserver" {
		assert.ErrorIs(t, ended[0], dbx.ErrTxEnded)
	} else {
		assert.NoError(t, ended[0])
	}
	var owners []string
	require.NoError(t, db.Table("locks").Where("name IN ?", []string{a, b}).Order("name").Pluck("owner", &owners).Error)
	require.Len(t, owners, 2)
	assert.Equal(t, owners[0], owners[1], "the transaction that finished last wrote both rows")
}

// A search pattern from LikePattern matches its text literally on every database: SQL Server's LIKE also treats [ as
// the start of a character class.
func runLikePatternMatchesLiterally(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	names := []string{"a[b]c", "a_bc", "a%bc", `a\bc`, "abc"}
	for _, n := range names {
		require.NoError(t, insertProject(db, org, n))
	}
	for _, n := range names[:4] {
		var got []string
		require.NoError(t, db.Table("projects").Where("org_id = ? AND LOWER(name) LIKE LOWER(?) "+dbx.LikeEscape, org, dbx.LikePattern(n)).
			Pluck("name", &got).Error)
		assert.Equal(t, []string{n}, got, n)
	}
}

// A time written as dbx.Now() reads back Equal, whatever zone the database hands it back in, and orders as written.
func runTimeRoundTrip(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	written := dbx.Now()
	id := newID()
	require.NoError(t, db.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'timed', 'P', ?, ?)",
		id, org, written, written.Add(time.Microsecond)).Error)
	var got struct{ CreatedAt, UpdatedAt time.Time }
	require.NoError(t, db.Table("projects").Select("created_at, updated_at").Where("id = ?", id).Scan(&got).Error)
	assert.True(t, got.CreatedAt.Equal(written), "wrote %s, read %s", written, got.CreatedAt)
	var n int64
	require.NoError(t, db.Table("projects").Where("id = ? AND created_at < ? AND updated_at > ?", id, written.Add(time.Microsecond), written).
		Count(&n).Error)
	assert.Equal(t, int64(1), n, "compares as written")

	// A time finer than the column (Linux clocks tick in nanoseconds) never reads back later than it was: SQL Server
	// would round 999 ns up to the next microsecond, so a later event dated the same instant would look older.
	fine := written.Add(time.Second + 999*time.Nanosecond)
	fineID := newID()
	require.NoError(t, db.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'fine', 'P', ?, ?)",
		fineID, org, fine, fine).Error)
	require.NoError(t, db.Table("projects").Select("created_at, updated_at").Where("id = ?", fineID).Scan(&got).Error)
	assert.False(t, got.CreatedAt.After(fine), "wrote %s, read %s", fine, got.CreatedAt)
	require.NoError(t, db.Table("projects").Where("id = ? AND created_at <= ?", fineID, fine).Count(&n).Error)
	assert.Equal(t, int64(1), n, "not later than the time it came from")
}

// Text at its column's full size in characters, not ASCII, stores and compares exactly.
func runUnicodeAtFullSize(t *testing.T, db *gorm.DB) {
	org := seedOrg(t, db)
	display := strings.Repeat("漢", 255) // display_name holds 255 characters
	now := dbx.Now()
	require.NoError(t, db.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'wide', ?, ?, ?)",
		newID(), org, display, now, now).Error)
	var got []string
	require.NoError(t, db.Table("projects").Where("org_id = ? AND display_name = ?", org, display).Pluck("display_name", &got).Error)
	assert.Equal(t, []string{display}, got)
	var other int64
	require.NoError(t, db.Table("projects").Where("org_id = ? AND display_name = ?", org, strings.Repeat("漢", 254)+"字").Count(&other).Error)
	assert.Zero(t, other)
	// Characters outside the Basic Multilingual Plane take two UTF-16 units each on SQL Server.
	emoji := strings.Repeat("😀", 255)
	require.NoError(t, db.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'emoji', ?, ?, ?)",
		newID(), org, emoji, now, now).Error)
	got = nil
	require.NoError(t, db.Table("projects").Where("org_id = ? AND name = 'emoji'", org).Pluck("display_name", &got).Error)
	assert.Equal(t, []string{emoji}, got)
}

type rawOutboxRow struct {
	ID          string `gorm:"primaryKey"`
	OrgID       string
	Body        json.RawMessage `gorm:"serializer:json"`
	AvailableAt time.Time
}

func (rawOutboxRow) TableName() string { return "event_outbox" }

// JSON held as json.RawMessage (bytes in Go) stores as JSON text: SQL Server would otherwise take the bytes as
// binary and convert them to text as UTF-16.
func runRawJSONStoresAsText(t *testing.T, db *gorm.DB) {
	row := rawOutboxRow{ID: newID(), OrgID: seedOrg(t, db), Body: json.RawMessage(`{"name":"ok","n":[1,2]}`), AvailableAt: dbx.Now()}
	require.NoError(t, db.Create(&row).Error)
	require.NoError(t, db.Exec("UPDATE event_outbox SET body = ? WHERE id = ?", json.RawMessage(`{"name":"raw"}`), row.ID).Error)
	var got rawOutboxRow
	require.NoError(t, db.First(&got, "id = ?", row.ID).Error)
	assert.JSONEq(t, `{"name":"raw"}`, string(got.Body))
	// Any JSON value is valid, scalars included, as a nil Go value marshals to null.
	for _, scalar := range []string{`null`, `"text"`, `42`} {
		require.NoError(t, db.Exec("UPDATE event_outbox SET body = ? WHERE id = ?", json.RawMessage(scalar), row.ID).Error, scalar)
	}
}

// A statement bounded by BoundStatements that waits for another transaction's lock fails once its time is up, and
// leaves its transaction usable after rolling back to a savepoint, as a module hook's statements need.
func runBoundStatementGivesUpOnALock(t *testing.T, db *gorm.DB) {
	if db.Name() == "sqlite" {
		t.Skip("SQLite runs one writer at a time; the writer gate bounds the wait")
	}
	name := "bound-" + newID()
	require.NoError(t, db.Exec("INSERT INTO locks (name) VALUES (?)", name).Error)
	holding, release := make(chan struct{}), make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("UPDATE locks SET owner = 'holder' WHERE name = ?", name).Error; err != nil {
				return err
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.SavePoint("sp_bound").Error)
		_, err := dbx.BoundStatements(tx, time.Now().Add(300*time.Millisecond))
		require.NoError(t, err)
		start := time.Now()
		err = tx.Exec("UPDATE locks SET owner = 'waiter' WHERE name = ?", name).Error
		assert.Error(t, err, "the wait for the lock is bounded")
		assert.Less(t, time.Since(start), 5*time.Second)
		require.NoError(t, dbx.RollbackToSavepoint(tx, "sp_bound"))
		require.NoError(t, dbx.UnboundStatements(tx))
		return insertProject(tx, seedOrg(t, db), "after-bound")
	}))
	close(release)
	require.NoError(t, <-held)
}
