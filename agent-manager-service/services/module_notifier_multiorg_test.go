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

package services

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// A channel name two organizations both use resolves, per notification, to the
// organization the notification names, and never to the other's destination.
func TestMultiOrg_ModuleNotifierResolvesChannelNamesInTheNotificationsOrg(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	a, b := dbtest.Org(t, gdb), dbtest.Org(t, gdb)
	repo := repositories.NewEventRepository(gdb, nil)
	add := func(org, name string) uuid.UUID {
		d := &models.EventDestination{
			ID: uuid.New(), OUID: org, Handle: name, Name: name, Kind: models.DestinationKindWebhook,
			Config: json.RawMessage(`{"url":"https://hooks.example.com"}`), Availability: models.DestinationAvailableOrg,
			Projects: []string{},
		}
		require.NoError(t, repo.CreateDestination(ctx, d))
		t.Cleanup(func() { _, _ = repo.DeleteDestination(ctx, org, d.ID) })
		return d.ID
	}
	finA, finB := add(a, "finance"), add(b, "finance")
	onlyB := add(b, "only-b")
	n := NewModuleNotifier(func(d *gorm.DB) repositories.EventRepository { return repositories.NewEventRepository(d, nil) }, repositories.NewEventOutboxRepository, gdb)

	queued := func(org, id string) *events.Event {
		var bodies []string
		require.NoError(t, gdb.Raw("SELECT body FROM event_outbox WHERE org_id = ?", org).Scan(&bodies).Error)
		for _, body := range bodies {
			var e events.Event
			require.NoError(t, json.Unmarshal([]byte(body), &e))
			if e.ID == id {
				return &e
			}
		}
		return nil
	}
	send := func(org, name string, channels ...string) string {
		id := "mo:" + uuid.NewString()
		require.NoError(t, n.Notify(ctx, nil, notifyv1.Notification{
			OrgID: org, OrgName: name, Channels: channels, Type: "mo.crossed", ID: id, Subject: "s",
		}))
		return id
	}

	idA := send(a, "org-a", "finance", "only-b")
	e := queued(a, idA)
	require.NotNil(t, e)
	assert.Equal(t, []string{finA.String()}, e.Destinations, "A's 'finance' is A's, and 'only-b' (B's) is ignored")
	assert.Nil(t, queued(b, idA), "nothing is queued under B")

	idB := send(b, "org-b", "finance", "only-b")
	e = queued(b, idB)
	require.NotNil(t, e)
	assert.ElementsMatch(t, []string{finB.String(), onlyB.String()}, e.Destinations)

	// Unusable reports per org.
	u, err := n.Unusable(ctx, a, "", []string{"finance", "only-b"})
	require.NoError(t, err)
	assert.Equal(t, []notifyv1.Unusable{{Handle: "only-b", Missing: true}}, u)

	// The dispatcher loads a direct event's destinations by the event's org: B's destination
	// id on an event of A resolves to nothing.
	got, err := repo.DestinationsByID(ctx, a, []uuid.UUID{finB, onlyB, finA})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, finA, got[0].ID)
	_, err = repo.GetDestination(ctx, a, finB)
	assert.Error(t, err, "A cannot read B's destination")
	list, _ := repo.ListDestinations(ctx, a)
	assert.Len(t, list, 1)

	// The same event id queued for each org's same-named channel is two deliveries.
	for _, org := range []string{a, b} {
		require.NoError(t, gdb.Exec("DELETE FROM event_outbox WHERE org_id = ?", org).Error)
	}
}
