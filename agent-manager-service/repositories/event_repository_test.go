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

package repositories

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestEventDestinationMetadataAndEditsSurviveUnreadableCredential(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	repo := NewEventRepository(gdb, testSecrets(t))
	d := &models.EventDestination{
		ID: uuid.New(), OUID: newOrg(t), Handle: "webhook", Name: "webhook",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://hooks.example.com"}`),
		Secret: "original", Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })
	require.NotNil(t, d.SecretID)
	id := *d.SecretID
	require.NoError(t, gdb.Model(&models.Secret{}).Where("id = ?", id).Update("ciphertext", []byte("invalid")).Error)

	list, err := repo.ListDestinations(ctx, d.OUID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Empty(t, list[0].Secret)

	edit, err := repo.GetDestination(ctx, d.OUID, d.ID)
	require.NoError(t, err)
	assert.Empty(t, edit.Secret)
	require.Error(t, repo.LoadDestinationSecret(ctx, edit))
	edit.Name = "renamed"
	require.NoError(t, repo.UpdateDestination(ctx, edit, nil))
	assert.Equal(t, &id, edit.SecretID)
	require.Error(t, repo.LoadDestinationSecret(ctx, edit))

	edit.Secret = "replacement"
	require.NoError(t, repo.UpdateDestination(ctx, edit, nil))
	fresh, err := repo.GetDestination(ctx, d.OUID, d.ID)
	require.NoError(t, err)
	assert.Empty(t, fresh.Secret)
	require.NoError(t, repo.LoadDestinationSecret(ctx, fresh))
	assert.Equal(t, "replacement", fresh.Secret)
}

func TestEventDestinationSecretIsNotPairedWithOlderSettings(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB(), testSecrets(t))
	d := &models.EventDestination{
		ID: uuid.New(), OUID: newOrg(t), Handle: "webhook", Name: "webhook",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://old.example.com"}`),
		Secret: "old-signing-secret", Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })

	// A delivery reads the settings, then an update commits new settings and a new secret before it reads the secret.
	delivery, err := repo.GetDestination(ctx, d.OUID, d.ID)
	require.NoError(t, err)
	edit, err := repo.GetDestination(ctx, d.OUID, d.ID)
	require.NoError(t, err)
	edit.Config = json.RawMessage(`{"url":"https://new.example.com"}`)
	edit.Secret = "new-signing-secret"
	require.NoError(t, repo.UpdateDestination(ctx, edit, nil))

	require.ErrorIs(t, repo.LoadDestinationSecret(ctx, delivery), ErrEventDestinationChanged)
	assert.Empty(t, delivery.Secret, "the new secret must not be handed out with the old settings")

	fresh, err := repo.GetDestination(ctx, d.OUID, d.ID)
	require.NoError(t, err)
	require.NoError(t, repo.LoadDestinationSecret(ctx, fresh))
	assert.Equal(t, "new-signing-secret", fresh.Secret)
	assert.JSONEq(t, `{"url":"https://new.example.com"}`, string(fresh.Config))
}

func TestEventDestinationRejectsStaleWrites(t *testing.T) {
	for _, first := range []string{"rotation", "settings"} {
		t.Run(first+" wins", func(t *testing.T) {
			ctx := context.Background()
			repo := NewEventRepository(db.GetDB(), testSecrets(t))
			d := &models.EventDestination{
				ID: uuid.New(), OUID: newOrg(t), Handle: "webhook", Name: "webhook",
				Kind:         models.DestinationKindWebhook,
				Config:       json.RawMessage(`{"url":"https://old.example.com"}`),
				Secret:       "old-secret",
				Availability: models.DestinationAvailableAll, Projects: []string{},
			}
			require.NoError(t, repo.CreateDestination(ctx, d))
			t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })
			current, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			stale, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			wantSecret := "old-secret"
			if first == "rotation" {
				wantSecret = "new-secret"
				current.Secret = wantSecret
				stale.Config = json.RawMessage(`{"url":"https://new.example.com"}`)
			} else {
				current.Config = json.RawMessage(`{"url":"https://new.example.com"}`)
				current.Availability = models.DestinationAvailableOrg
				stale.Secret = "new-secret"
			}
			require.NoError(t, repo.UpdateDestination(ctx, current, nil))
			checked := false
			err = repo.UpdateDestination(ctx, stale, func([]models.EventSubscription) error { checked = true; return nil })
			require.ErrorIs(t, err, httpx.ErrConflict)
			assert.False(t, checked, "stale input is rejected before availability checks")
			saved, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			require.NoError(t, repo.LoadDestinationSecret(ctx, saved))
			assert.Equal(t, wantSecret, saved.Secret)
			assert.JSONEq(t, string(current.Config), string(saved.Config))
			assert.Equal(t, current.Availability, saved.Availability)
			assert.True(t, current.UpdatedAt.Equal(saved.UpdatedAt), "returned revision matches the stored one")

			// An edit based on the latest value succeeds without reverting
			// the secret or settings written by the first request.
			saved.Secret = ""
			saved.Description = "fresh edit"
			require.NoError(t, repo.UpdateDestination(ctx, saved, nil))
			fresh, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			assert.Equal(t, "fresh edit", fresh.Description)
			require.NoError(t, repo.LoadDestinationSecret(ctx, fresh))
			assert.Equal(t, wantSecret, fresh.Secret)
			assert.JSONEq(t, string(current.Config), string(fresh.Config))
		})
	}
}

func TestEventDeliveryClaimAndFinishedOutcomes(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB(), testSecrets(t))
	d := &models.EventDestination{
		ID: uuid.New(), OUID: newOrg(t), Handle: "webhook", Name: "webhook",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://example.com"}`),
		Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })
	queued := &models.EventDelivery{
		OUID: d.OUID, DestinationID: d.ID, SubscriptionIDs: []string{}, EventID: "evt-" + uuid.NewString(),
		EventType: "agent.updated", Status: models.EventDeliveryPending,
	}
	require.NoError(t, repo.RecordQueuedDelivery(ctx, queued))
	delivery, err := repo.GetDelivery(ctx, d.ID, queued.EventID)
	require.NoError(t, err)

	claimed, err := repo.ClaimDelivery(ctx, delivery.ID, time.Minute)
	require.NoError(t, err)
	assert.True(t, claimed)
	claimed, err = repo.ClaimDelivery(ctx, delivery.ID, time.Minute)
	require.NoError(t, err)
	assert.False(t, claimed, "a second worker cannot claim a delivery being sent")

	// A failed attempt releases the claim for the next retry.
	failed := *delivery
	failed.ID, failed.Attempts, failed.LastError = uuid.Nil, 1, "down"
	require.NoError(t, repo.RecordDelivery(ctx, &failed))
	claimed, err = repo.ClaimDelivery(ctx, delivery.ID, time.Minute)
	require.NoError(t, err)
	assert.True(t, claimed)

	done := *delivery
	done.ID, done.Status, done.Attempts = uuid.Nil, models.EventDeliveryDelivered, 2
	require.NoError(t, repo.RecordDelivery(ctx, &done))
	claimed, err = repo.ClaimDelivery(ctx, delivery.ID, time.Minute)
	require.NoError(t, err)
	assert.False(t, claimed, "a finished delivery is not claimed")

	// A late worker cannot turn it back into pending.
	late := *delivery
	late.ID, late.Status, late.Attempts, late.LastError = uuid.Nil, models.EventDeliveryPending, 3, "timeout"
	require.NoError(t, repo.RecordDelivery(ctx, &late))
	saved, err := repo.GetDelivery(ctx, d.ID, queued.EventID)
	require.NoError(t, err)
	assert.Equal(t, models.EventDeliveryDelivered, saved.Status)
	assert.Equal(t, 2, saved.Attempts)
}

func TestEventDeliveryFailStaleDeliveries(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	repo := NewEventRepository(gdb, testSecrets(t))
	d := &models.EventDestination{
		ID: uuid.New(), OUID: newOrg(t), Handle: "webhook", Name: "webhook",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://example.com"}`),
		Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })
	old := time.Now().Add(-7 * time.Hour)
	queue := func(status string, at time.Time, claimedUntil *time.Time) string {
		row := &models.EventDelivery{
			OUID: d.OUID, DestinationID: d.ID, SubscriptionIDs: []string{}, EventID: "evt-" + uuid.NewString(),
			EventType: "agent.updated", Status: status, CreatedAt: at,
		}
		require.NoError(t, repo.RecordQueuedDelivery(ctx, row))
		require.NoError(t, gdb.Model(&models.EventDelivery{}).Where("event_id = ?", row.EventID).
			Updates(map[string]any{"updated_at": at, "claimed_until": claimedUntil}).Error)
		return row.EventID
	}
	inFuture := time.Now().Add(time.Minute)
	lost := queue(models.EventDeliveryPending, old, nil)
	fresh := queue(models.EventDeliveryPending, time.Now(), nil)
	sending := queue(models.EventDeliveryPending, old, &inFuture)
	delivered := queue(models.EventDeliveryDelivered, old, nil)

	n, err := repo.FailStaleDeliveries(ctx, time.Now().Add(-6*time.Hour), "job lost")
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	for id, want := range map[string]string{
		lost: models.EventDeliveryFailed, fresh: models.EventDeliveryPending,
		sending: models.EventDeliveryPending, delivered: models.EventDeliveryDelivered,
	} {
		saved, err := repo.GetDelivery(ctx, d.ID, id)
		require.NoError(t, err)
		assert.Equal(t, want, saved.Status, id)
		if want == models.EventDeliveryFailed {
			assert.Equal(t, "job lost", saved.LastError)
		}
	}
}

// Two creates can each pass the handle and name checks, then one insert meets the other's row. The refusal
// names the key that insert hit, not always the name.
func TestEventDestinationRefusedInsertNamesTheKeyItHit(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	repo := NewEventRepository(gdb, testSecrets(t)).(*eventRepository)
	ou := newOrg(t)
	first := &models.EventDestination{
		ID: uuid.New(), OUID: ou, Handle: "ops", Name: "Ops",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://hooks.example.com"}`),
		Secret: "s", Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, first))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, ou, first.ID); assert.NoError(t, err) })

	insert := func(handle, name string) *models.EventDestination {
		now := dbx.Now()
		d := &models.EventDestination{
			ID: uuid.New(), OUID: ou, Handle: handle, Name: name,
			Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://hooks.example.com"}`),
			Availability: models.DestinationAvailableAll, CreatedAt: now, UpdatedAt: now,
		}
		require.True(t, dberr.IsDuplicateKey(gdb.Create(d).Error), "the database refuses the insert")
		return d
	}
	assert.ErrorIs(t, repo.destinationConflict(ctx, insert("ops", "Other")), utils.ErrEventDestinationHandleTaken,
		"the handle is taken, the name is free")
	assert.ErrorIs(t, repo.destinationConflict(ctx, insert("other", "Ops")), utils.ErrEventDestinationNameTaken,
		"the name is taken, the handle is free")
}
