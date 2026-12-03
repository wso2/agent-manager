//go:build integration

// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package dbmigrations

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigration061AddsInventoryFormat(t *testing.T) {
	g := scratchDatabase(t)
	require.NoError(t, migrateTo(g, 60))
	id := uuid.New()
	exec(t, g, `INSERT INTO shadow_connections (id, ou_id, name, provider) VALUES (?, 'org-061', 'HR agents', 'custom')`, id)

	require.NoError(t, migrateTo(g, 61))
	var column string
	require.NoError(t, g.Raw(`SELECT data_type || '|' || is_nullable || '|' || COALESCE(column_default, '')
		FROM information_schema.columns WHERE table_schema = 'public'
		AND table_name = 'shadow_connections' AND column_name = 'inventory_format'`).Scan(&column).Error)
	assert.Equal(t, "text|YES|", column)

	// A source created before the column has no format, so it still takes any.
	var unset int64
	require.NoError(t, g.Raw(`SELECT COUNT(*) FROM shadow_connections WHERE id = ? AND inventory_format IS NULL`,
		id).Scan(&unset).Error)
	assert.EqualValues(t, 1, unset)

	require.NoError(t, migration061.Migrate(g), "running the migration again must succeed")
}
