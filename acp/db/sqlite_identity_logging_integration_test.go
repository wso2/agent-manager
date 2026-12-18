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

//go:build integration

package db

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Exercise the production logger, including the internal event payload and issuer predicates.
func TestSQLLogsOmitIdentityParameters(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	gormDB := openTestSQLite(t).Debug()
	require.NoError(t, gormDB.Exec("CREATE TABLE identity_log_probe (issuer TEXT UNIQUE, claims TEXT)").Error)
	issuer := "https://tenant-identity.example.com"
	payload := `{"identity":{"claims":[{"claim":"sub","value":"private-agent-subject"}]}}`
	require.NoError(t, gormDB.Exec("INSERT INTO identity_log_probe (issuer, claims) VALUES (?, ?)", issuer, payload).Error)
	require.NoError(t, gormDB.Exec("UPDATE identity_log_probe SET claims = ? WHERE issuer = ?", payload, issuer).Error)
	require.Error(t, gormDB.Exec("INSERT INTO identity_log_probe (issuer, claims) VALUES (?, ?)", issuer, payload).Error)
	assert.Contains(t, logs.String(), "UPDATE identity_log_probe", "SQL remains diagnosable")
	assert.Contains(t, logs.String(), "UNIQUE constraint failed", "database errors remain visible")
	assert.NotContains(t, logs.String(), issuer)
	assert.NotContains(t, logs.String(), "private-agent-subject")
	assert.NotContains(t, logs.String(), payload)
}
