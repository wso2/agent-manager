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

package dbx

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// WithoutSQLValues keeps diagnostics without logging SQL text or bound values.
// GORM's Scan recorder interpolates values before Trace, bypassing ParamsFilter.
func WithoutSQLValues(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{Logger: valueSafeLogger{Interface: db.Logger}})
}

type valueSafeLogger struct{ logger.Interface }

func (l valueSafeLogger) LogMode(level logger.LogLevel) logger.Interface {
	return valueSafeLogger{Interface: l.Interface.LogMode(level)}
}

func (valueSafeLogger) ParamsFilter(_ context.Context, query string, _ ...any) (string, []any) {
	return query, nil
}

func (l valueSafeLogger) Trace(ctx context.Context, start time.Time, fc func() (string, int64), err error) {
	l.Interface.Trace(ctx, start, func() (string, int64) {
		sql, rows := fc()
		operation := "SQL"
		if fields := strings.Fields(sql); len(fields) > 0 {
			switch word := strings.ToUpper(fields[0]); word {
			case "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "ALTER", "DROP", "SAVEPOINT", "RELEASE", "BEGIN", "COMMIT", "ROLLBACK":
				operation = word
			}
		}
		return operation + " [statement omitted]", rows
	}, err)
}
