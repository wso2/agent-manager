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

package dbx_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// SQLite bounds statements by cancelling their context, so there is no limit to set or clear.
func TestStatementBoundsOnSQLite(t *testing.T) {
	g, err := gorm.Open(sqlitedialect.Open("file:"+filepath.Join(t.TempDir(), "amp.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
		cancel, err := dbx.BoundStatements(tx, time.Now().Add(time.Second))
		require.NoError(t, err)
		assert.True(t, cancel)
		return dbx.UnboundStatements(tx)
	}))
}
