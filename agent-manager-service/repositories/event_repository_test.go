//go:build integration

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

package repositories

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestEventDestinationRejectsStaleWrites(t *testing.T) {
	for _, first := range []string{"rotation", "settings"} {
		t.Run(first+" wins", func(t *testing.T) {
			ctx := context.Background()
			repo := NewEventRepository(db.GetDB())
			d := &models.EventDestination{
				ID: uuid.New(), OUID: "ou-" + uuid.NewString(), Name: "webhook",
				Kind:            models.DestinationKindWebhook,
				Config:          json.RawMessage(`{"url":"https://old.example.com"}`),
				SecretEncrypted: []byte("old-secret"),
				Availability:    models.DestinationAvailableAll, Projects: []string{},
			}
			require.NoError(t, repo.CreateDestination(ctx, d))
			t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })
			current, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			stale, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			if first == "rotation" {
				current.SecretEncrypted = []byte("new-secret")
				stale.Config = json.RawMessage(`{"url":"https://new.example.com"}`)
			} else {
				current.Config = json.RawMessage(`{"url":"https://new.example.com"}`)
				current.Availability = models.DestinationAvailableOrg
				stale.SecretEncrypted = []byte("new-secret")
			}
			require.NoError(t, repo.UpdateDestination(ctx, current, nil))
			checked := false
			err = repo.UpdateDestination(ctx, stale, func([]models.EventSubscription) error { checked = true; return nil })
			require.ErrorIs(t, err, utils.ErrConflict)
			assert.False(t, checked, "stale input is rejected before availability checks")
			saved, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			assert.Equal(t, current.SecretEncrypted, saved.SecretEncrypted)
			assert.JSONEq(t, string(current.Config), string(saved.Config))
			assert.Equal(t, current.Availability, saved.Availability)
			assert.True(t, current.UpdatedAt.Equal(saved.UpdatedAt), "returned revision matches PostgreSQL precision")

			// An edit based on the latest value succeeds without reverting
			// the secret or settings written by the first request.
			saved.Description = "fresh edit"
			require.NoError(t, repo.UpdateDestination(ctx, saved, nil))
			fresh, err := repo.GetDestination(ctx, d.OUID, d.ID)
			require.NoError(t, err)
			assert.Equal(t, "fresh edit", fresh.Description)
			assert.Equal(t, current.SecretEncrypted, fresh.SecretEncrypted)
			assert.JSONEq(t, string(current.Config), string(fresh.Config))
		})
	}
}

func TestEventDeliveryClaimAndFinishedOutcomes(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB())
	d := &models.EventDestination{
		ID: uuid.New(), OUID: "ou-" + uuid.NewString(), Name: "webhook",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://example.com"}`),
		Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })
	queued := &models.EventDelivery{
		OUID: d.OUID, DestinationID: d.ID, SubscriptionIDs: []string{}, EventID: "evt-" + uuid.NewString(),
		EventType: "agent.deployed", Status: models.EventDeliveryPending,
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
	repo := NewEventRepository(gdb)
	d := &models.EventDestination{
		ID: uuid.New(), OUID: "ou-" + uuid.NewString(), Name: "webhook",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://example.com"}`),
		Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, d.OUID, d.ID); assert.NoError(t, err) })
	old := time.Now().Add(-7 * time.Hour)
	queue := func(status string, at time.Time, claimedUntil *time.Time) string {
		row := &models.EventDelivery{
			OUID: d.OUID, DestinationID: d.ID, SubscriptionIDs: []string{}, EventID: "evt-" + uuid.NewString(),
			EventType: "agent.deployed", Status: status, CreatedAt: at,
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

// TestCreateDestinationHoldsTheOrgLimitUnderConcurrency is the race the limit used to lose: with room for one more
// destination, concurrent creates must store exactly one.
func TestCreateDestinationHoldsTheOrgLimitUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB())
	ouID := "ou-" + uuid.NewString()
	newDestination := func(name string) *models.EventDestination {
		return &models.EventDestination{
			ID: uuid.New(), OUID: ouID, Name: name, Kind: models.DestinationKindWebhook,
			Config: json.RawMessage(`{"url":"https://example.com"}`), SecretEncrypted: []byte("secret"),
			Availability: models.DestinationAvailableAll, Projects: []string{},
		}
	}
	t.Cleanup(func() {
		assert.NoError(t, db.GetDB().Where("ou_id = ?", ouID).Delete(&models.EventDestination{}).Error)
	})
	for i := 0; i < MaxEventDestinationsPerOrg-1; i++ {
		require.NoError(t, repo.CreateDestination(ctx, newDestination(fmt.Sprintf("existing-%d", i))))
	}

	// Released together so the creates overlap rather than run one after another.
	const attempts = 40
	errs := make([]error, attempts)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = repo.CreateDestination(ctx, newDestination(fmt.Sprintf("racer-%d", i)))
		}(i)
	}
	close(start)
	wg.Wait()

	created := 0
	for _, err := range errs {
		if err == nil {
			created++
			continue
		}
		assert.ErrorIs(t, err, utils.ErrEventDestinationLimitReached)
	}
	assert.Equal(t, 1, created, "only the one free slot may be taken")
	stored, err := repo.ListDestinations(ctx, ouID)
	require.NoError(t, err)
	assert.Len(t, stored, MaxEventDestinationsPerOrg)
}

func TestCreateSubscriptionEnforcesLimitPerOwner(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	repo := NewEventRepository(gdb)
	d := &models.EventDestination{
		ID: uuid.New(), OUID: "ou-" + uuid.NewString(), Name: "webhook",
		Kind: models.DestinationKindWebhook, Config: json.RawMessage(`{"url":"https://example.com"}`),
		Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() {
		assert.NoError(t, gdb.Where("ou_id = ?", d.OUID).Delete(&models.EventSubscription{}).Error)
		_, err := repo.DeleteDestination(ctx, d.OUID, d.ID)
		assert.NoError(t, err)
	})

	targets := map[string]EventTarget{
		"org":     {OUID: d.OUID, Scope: models.EventScopeOrg},
		"project": {OUID: d.OUID, Scope: models.EventScopeProject, ProjectName: "payments"},
		"agent":   {OUID: d.OUID, Scope: models.EventScopeAgent, ProjectName: "payments", AgentName: "refunds"},
	}
	for name, target := range targets {
		t.Run(name, func(t *testing.T) {
			newSubscription := func(index int) *models.EventSubscription {
				return &models.EventSubscription{
					ID: uuid.New(), OUID: target.OUID, Scope: target.Scope,
					ProjectName: target.ProjectName, AgentName: target.AgentName,
					Name: fmt.Sprintf("subscription-%d", index), DestinationID: d.ID,
					EventTypes: []string{"*"}, Environments: []string{}, Enabled: index%2 == 0,
				}
			}
			for i := range maxEventSubscriptionsPerOwner {
				require.NoError(t, repo.CreateSubscription(ctx, newSubscription(i), nil))
			}
			extra := newSubscription(maxEventSubscriptionsPerOwner)
			require.ErrorIs(t, repo.CreateSubscription(ctx, extra, nil), utils.ErrInvalidInput)

			subscriptions, err := repo.ListSubscriptions(ctx, target)
			require.NoError(t, err)
			require.Len(t, subscriptions, maxEventSubscriptionsPerOwner)
			deleted, err := repo.DeleteSubscription(ctx, target, subscriptions[0].ID)
			require.NoError(t, err)
			require.True(t, deleted)
			require.NoError(t, repo.CreateSubscription(ctx, extra, nil))
		})
	}
}

func testDestination(ouID string, projects ...string) *models.EventDestination {
	d := &models.EventDestination{
		ID: uuid.New(), OUID: ouID, Name: "d-" + uuid.NewString(), Kind: models.DestinationKindWebhook,
		Config: json.RawMessage(`{"url":"https://example.com"}`), Availability: models.DestinationAvailableAll, Projects: []string{},
	}
	if len(projects) > 0 {
		d.Availability, d.Projects = models.DestinationAvailableProjects, projects
	}
	return d
}

func TestReserveDestinationTestLimits(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB())

	t.Run("per destination", func(t *testing.T) {
		ou, dest := "ou-"+uuid.NewString(), uuid.New()
		for range MaxDestinationTestsPerMinute {
			id, err := repo.ReserveDestinationTest(ctx, ou, dest)
			require.NoError(t, err)
			_, err = repo.ReserveDestinationTest(ctx, ou, dest)
			require.ErrorIs(t, err, utils.ErrEventDestinationTestLimit, "one test at a time")
			require.NoError(t, repo.FinishDestinationTest(ctx, id))
		}
		_, err := repo.ReserveDestinationTest(ctx, ou, dest)
		require.ErrorIs(t, err, utils.ErrEventDestinationTestLimit)
		_, err = repo.ReserveDestinationTest(ctx, ou, uuid.New())
		assert.NoError(t, err, "another destination has its own limit")

		require.NoError(t, db.GetDB().Exec(
			"UPDATE event_destination_tests SET started_at = started_at - INTERVAL '2 minutes' WHERE ou_id = ?", ou).Error)
		_, err = repo.ReserveDestinationTest(ctx, ou, dest)
		assert.NoError(t, err, "the limit is per minute")
	})

	t.Run("per organization", func(t *testing.T) {
		ou := "ou-" + uuid.NewString()
		for range MaxOrgTestsPerMinute {
			id, err := repo.ReserveDestinationTest(ctx, ou, uuid.New())
			require.NoError(t, err)
			require.NoError(t, repo.FinishDestinationTest(ctx, id))
		}
		_, err := repo.ReserveDestinationTest(ctx, ou, uuid.New())
		assert.ErrorIs(t, err, utils.ErrEventDestinationTestLimit)
		_, err = repo.ReserveDestinationTest(ctx, "ou-"+uuid.NewString(), uuid.New())
		assert.NoError(t, err, "another organization has its own limit")
	})

	t.Run("concurrent", func(t *testing.T) {
		ou := "ou-" + uuid.NewString()
		results := make(chan error, 2*maxRunningTestsPerOrg)
		for range cap(results) {
			go func() {
				_, err := repo.ReserveDestinationTest(ctx, ou, uuid.New())
				results <- err
			}()
		}
		reserved := 0
		for range cap(results) {
			if err := <-results; err == nil {
				reserved++
			} else {
				assert.ErrorIs(t, err, utils.ErrEventDestinationTestLimit)
			}
		}
		assert.Equal(t, maxRunningTestsPerOrg, reserved)
	})
}

func TestDestinationProjectIDs(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	d := testDestination(ou, "payments", "claims")
	d.ProjectIDs = map[string]string{"claims": "id-claims"}
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, ou, d.ID); assert.NoError(t, err) })
	missing := func() bool {
		list, err := repo.DestinationsMissingProjectIDs(ctx)
		require.NoError(t, err)
		return slices.ContainsFunc(list, func(m models.EventDestination) bool { return m.ID == d.ID })
	}

	assert.True(t, missing())
	require.NoError(t, repo.RecordProjectID(ctx, d.ID, "payments", "id-payments"))
	require.NoError(t, repo.RecordProjectID(ctx, d.ID, "claims", "id-other"))
	require.NoError(t, repo.RecordProjectID(ctx, d.ID, "unlisted", "id-unlisted"))
	assert.False(t, missing())
	stored, err := repo.GetDestination(ctx, ou, d.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"payments": "id-payments", "claims": "id-claims"}, stored.ProjectIDs)

	require.NoError(t, repo.RemoveProjectFromDestinations(ctx, ou, "claims"))
	stored, err = repo.GetDestination(ctx, ou, d.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"payments"}, stored.Projects)
	assert.Equal(t, map[string]string{"payments": "id-payments"}, stored.ProjectIDs)
}

func TestClearExpiredSecrets(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	d := testDestination(ou)
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() { _, err := repo.DeleteDestination(ctx, ou, d.ID); assert.NoError(t, err) })
	expires := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	d.PreviousSecretEncrypted, d.PreviousSecretExpiresAt = []byte("previous"), &expires
	require.NoError(t, repo.UpdateDestination(ctx, d, nil))

	_, err := repo.ClearExpiredSecrets(ctx, expires.Add(-time.Second))
	require.NoError(t, err)
	stored, err := repo.GetDestination(ctx, ou, d.ID)
	require.NoError(t, err)
	assert.Equal(t, []byte("previous"), stored.PreviousSecretEncrypted, "still in its overlap")

	_, err = repo.ClearExpiredSecrets(ctx, time.Now())
	require.NoError(t, err)
	stored, err = repo.GetDestination(ctx, ou, d.ID)
	require.NoError(t, err)
	assert.Empty(t, stored.PreviousSecretEncrypted)
	assert.Nil(t, stored.PreviousSecretExpiresAt)
}

func TestListDeliveriesCountIsBounded(t *testing.T) {
	ctx := context.Background()
	repo := NewEventRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	d := testDestination(ou)
	require.NoError(t, repo.CreateDestination(ctx, d))
	t.Cleanup(func() {
		assert.NoError(t, db.GetDB().Exec("DELETE FROM event_deliveries WHERE ou_id = ?", ou).Error)
		_, err := repo.DeleteDestination(ctx, ou, d.ID)
		assert.NoError(t, err)
	})
	insert := func(from, to int) {
		require.NoError(t, db.GetDB().Exec(`
			INSERT INTO event_deliveries (id, ou_id, destination_id, event_id, event_type, event_scope, subscription_ids, status)
			SELECT gen_random_uuid(), ?, ?, 'evt_' || n, 'agent.deployed', 'agent', '[]', 'delivered'
			FROM generate_series(?::int, ?::int) n`, ou, d.ID, from, to).Error)
	}
	list := func() (int, int64) {
		rows, total, err := repo.ListDeliveries(ctx, DeliveryFilter{OUID: ou, Limit: 10})
		require.NoError(t, err)
		return len(rows), total
	}
	insert(1, 30)
	rows, total := list()
	assert.Equal(t, 10, rows)
	assert.Equal(t, int64(30), total)
	insert(31, MaxListedDeliveries+5)
	_, total = list()
	assert.Equal(t, int64(MaxListedDeliveries), total)
}
