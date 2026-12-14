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
package managed

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

func record(org uuid.UUID, kind, manager string, revision int64) *models.ManagedResource {
	return &models.ManagedResource{
		Kind: kind, ResourceID: uuid.New(), OrgID: org, Manager: manager,
		SourceLabel: "prod-eu", Revision: revision, UpdatedAt: dbx.Now(),
	}
}

func TestStoreRecordsOneOwnerPerRow(t *testing.T) {
	tx := db.GetDB()
	org := uuid.New()
	r := record(org, models.ManagedKindLLMProvider, "ai-gateway", 10)

	inserted, err := insertTx(context.Background(), tx, r)
	require.NoError(t, err)
	assert.True(t, inserted)
	again := *r
	again.Manager = "other"
	inserted, err = insertTx(context.Background(), tx, &again)
	require.NoError(t, err)
	assert.False(t, inserted, "a row has one owner")

	got, err := getTx(context.Background(), tx, r.Kind, r.ResourceID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "ai-gateway", got.Manager)
	assert.EqualValues(t, 10, got.Revision)

	missing, err := getTx(context.Background(), tx, r.Kind, uuid.New())
	require.NoError(t, err)
	assert.Nil(t, missing)
}

func TestStoreUpdatesAndDeletes(t *testing.T) {
	tx := db.GetDB()
	r := record(uuid.New(), models.ManagedKindMCPServer, "ai-gateway", 1)
	_, err := insertTx(context.Background(), tx, r)
	require.NoError(t, err)

	revision := time.Now().UnixMicro()
	require.NoError(t, updateTx(context.Background(), tx, r.Kind, r.ResourceID, revision, "prod-us"))
	got, err := getTx(context.Background(), tx, r.Kind, r.ResourceID)
	require.NoError(t, err)
	assert.Equal(t, revision, got.Revision, "a microsecond revision fits")
	assert.Equal(t, "prod-us", got.SourceLabel)

	require.NoError(t, deleteTx(context.Background(), tx, r.Kind, r.ResourceID))
	got, err = getTx(context.Background(), tx, r.Kind, r.ResourceID)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestStoreListsOneModulesRowsOfAKind(t *testing.T) {
	gdb := db.GetDB()
	org := uuid.New()
	mine := record(org, models.ManagedKindLLMProvider, "ai-gateway", 1)
	for _, r := range []*models.ManagedResource{
		mine,
		record(org, models.ManagedKindLLMProvider, "other", 1),
		record(org, models.ManagedKindMCPServer, "ai-gateway", 1),
		record(uuid.New(), models.ManagedKindLLMProvider, "ai-gateway", 1),
	} {
		_, err := insertTx(context.Background(), gdb, r)
		require.NoError(t, err)
	}
	rows, err := list(context.Background(), gdb, org, models.ManagedKindLLMProvider, "ai-gateway")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, mine.ResourceID, rows[0].ResourceID)
}
