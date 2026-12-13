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

package aihub

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// A portal without a webhook secret deletes cleanly: no secret is not an error.
func TestDeletePortalSecretsWithoutASecret(t *testing.T) {
	db := webhookSecretsDB(t)
	s := &webhookSecretService{db: func() *gorm.DB { return db }, now: time.Now, log: slog.New(slog.DiscardHandler)}
	require.NoError(t, portalWebhookSecrets{s}.deletePortalSecrets(context.Background(), uuid.NewString(), uuid.NewString()))
}

// A deleted portal takes only the secrets created with its id as their reference: not one that merely has
// the portal's handle as its id, and not another portal's.
func TestDeletePortalSecretsRemovesOnlyThePortals(t *testing.T) {
	db := webhookSecretsDB(t)
	s := &webhookSecretService{db: func() *gorm.DB { return db }, now: time.Now, log: slog.New(slog.DiscardHandler)}
	org, portalID, otherPortal := uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC()
	insert := func(handle string, ref any) {
		require.NoError(t, db.Exec(`INSERT INTO mod_ai_hub_webhook_secrets (`+webhookSecretColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			uuid.NewString(), org, handle, handle, webhookSecretTypePortal, ref, 1, nil, now, now).Error)
	}
	insert("partners", portalID)
	insert("partners-events", portalID)
	insert("plan-sync", nil)
	insert("acme", otherPortal)

	require.NoError(t, portalWebhookSecrets{s}.deletePortalSecrets(context.Background(), org, ""),
		"no portal id deletes nothing")
	require.NoError(t, portalWebhookSecrets{s}.deletePortalSecrets(context.Background(), org, portalID))

	left, err := s.list(context.Background(), org, "")
	require.NoError(t, err)
	handles := make([]string, 0, len(left))
	for _, l := range left {
		handles = append(handles, l.Handle)
	}
	assert.Equal(t, []string{"acme", "plan-sync"}, handles)
}

// A portal's secret is removed by its id while it still carries the portal's id: one re-created under the
// same handle since the list was read is a different secret, and is left alone.
func TestDeleteOwnedLeavesASecretRecreatedUnderTheSameHandle(t *testing.T) {
	db := webhookSecretsDB(t)
	s := &webhookSecretService{db: func() *gorm.DB { return db }, now: time.Now, log: slog.New(slog.DiscardHandler)}
	org, portalID, otherPortal := uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC()
	listedID, replacementID := uuid.NewString(), uuid.NewString()
	require.NoError(t, db.Exec(`INSERT INTO mod_ai_hub_webhook_secrets (`+webhookSecretColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		replacementID, org, "partners", "partners", webhookSecretTypePortal, otherPortal, 1, nil, now, now).Error)

	err := s.deleteOwned(context.Background(), org, listedID, portalID)
	require.ErrorIs(t, err, errWebhookSecretNotFound, "the listed secret is gone")
	err = s.deleteOwned(context.Background(), org, replacementID, portalID)
	require.ErrorIs(t, err, errWebhookSecretNotFound, "the replacement carries another reference")

	left, err := s.list(context.Background(), org, "")
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, replacementID, left[0].ID)
}
