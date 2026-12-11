// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
)

func newTestStoredKey(artifactUUID uuid.UUID, ouID, hash string) *models.StoredAPIKey {
	now := time.Now().UTC()
	return &models.StoredAPIKey{
		UUID: uuid.New(), Name: "key-a", DisplayName: "key-a", ArtifactUUID: artifactUUID, OUID: ouID,
		APIKeyHash: hash, MaskedAPIKey: "****" + hash, Status: "active", Purpose: models.APIKeyPurposeUserManaged,
		CreatedAt: now, UpdatedAt: now,
	}
}

// Upserting a name the artifact already has replaces the key's value but keeps its row and UUID, and reports that
// UUID back on the key, so the caller announces the key under the UUID bulk sync lists.
func TestAPIKeyUpsertReportsTheStoredUUID(t *testing.T) {
	gdb := db.GetDB()
	ouID := "ou-" + uuid.NewString()[:8]
	artifactUUID := uuid.New()
	handle := "handle-" + artifactUUID.String()[:8]
	require.NoError(t, NewArtifactRepo(gdb).Create(gdb, &models.Artifact{
		UUID: artifactUUID, Handle: handle, Name: handle, Version: "v1.0", Kind: models.KindRestAPI, OUID: ouID,
	}))
	t.Cleanup(func() { gdb.Exec(`DELETE FROM artifacts WHERE uuid = ?`, artifactUUID) })
	repo := NewAPIKeyRepo(gdb)

	first := newTestStoredKey(artifactUUID, ouID, "hash-1")
	firstUUID := first.UUID
	require.NoError(t, repo.Upsert(first))
	assert.Equal(t, firstUUID, first.UUID, "a new row keeps the UUID it came with")

	second := newTestStoredKey(artifactUUID, ouID, "hash-2")
	require.NotEqual(t, firstUUID, second.UUID)
	require.NoError(t, repo.Upsert(second))
	assert.Equal(t, firstUUID, second.UUID, "the same name reports the stored row's UUID")

	keys, err := repo.ListByArtifact(context.Background(), artifactUUID.String())
	require.NoError(t, err)
	require.Len(t, keys, 1, "the same row is updated")
	assert.Equal(t, firstUUID, keys[0].UUID)
	assert.Equal(t, "hash-2", keys[0].APIKeyHash, "the value is replaced")
}
