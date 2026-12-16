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
package gwtest

import (
	"context"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Statements counts the SQL a session runs.
type Statements struct {
	mu   sync.Mutex
	sqls []string
}

// Count is how many statements the session has run.
func (s *Statements) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sqls)
}

// Savepoints is how many SAVEPOINT statements the session has run.
func (s *Statements) Savepoints() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, q := range s.sqls {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "SAVEPOINT") {
			n++
		}
	}
	return n
}

type recordingLogger struct {
	logger.Interface
	rec *Statements
}

func (l recordingLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	l.rec.mu.Lock()
	l.rec.sqls = append(l.rec.sqls, sql)
	l.rec.mu.Unlock()
}

// RecordStatements returns a session of db whose logger records every statement, so a test can assert that a writer
// opened no savepoint.
func RecordStatements(db *gorm.DB) (*gorm.DB, *Statements) {
	rec := &Statements{}
	return db.Session(&gorm.Session{Logger: recordingLogger{Interface: logger.Discard, rec: rec}}), rec
}
