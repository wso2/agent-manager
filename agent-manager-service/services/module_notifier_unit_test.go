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
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

// queuedOutbox keeps the events a notifier queues; the rest of the outbox is not used.
type queuedOutbox struct {
	events.Outbox
	put []events.Event
	err error
}

func (o *queuedOutbox) Put(_ context.Context, e events.Event) error {
	o.put = append(o.put, e)
	return o.err
}

// notifierOver is a notifier whose organization has the given channels, or fails to list them.
func notifierOver(channels []models.EventDestination, listErr error) (notifyv1.Notifier, *queuedOutbox) {
	out := &queuedOutbox{}
	repo := &repomocks.EventRepositoryMock{
		ListDestinationsFunc: func(context.Context, string) ([]models.EventDestination, error) {
			return channels, listErr
		},
	}
	return NewModuleNotifier(func(*gorm.DB) repositories.EventRepository { return repo },
		func(*gorm.DB) events.Outbox { return out }, nil), out
}

// channel is a destination whose name differs from its handle, so a lookup by name finds nothing.
func channel(handle, availability string, projects ...string) models.EventDestination {
	return models.EventDestination{
		ID: uuid.New(), OUID: "ou-1", Handle: handle, Name: "Channel " + handle, Availability: availability, Projects: projects,
	}
}

// A notification goes to the channels it names that its project may use, and to nobody else.
func TestModuleNotifier_SendsOnlyToTheChannelsItMayUse(t *testing.T) {
	ctx := context.Background()
	finance := channel("finance-slack", models.DestinationAvailableOrg)
	shop := channel("shop-only", models.DestinationAvailableProjects, "online-shop")
	odd := channel("odd", "no-such-availability")
	n, out := notifierOver([]models.EventDestination{finance, shop, odd}, nil)
	send := func(project string, channels ...string) error {
		return n.Notify(ctx, nil, notifyv1.Notification{OrgID: "ou-1", Channels: channels, Type: "ai-gateway.budget.threshold_crossed", ID: "e1", Project: project})
	}

	require.NoError(t, send(""))
	require.NoError(t, send("", "missing", "odd"))
	require.NoError(t, send("", "shop-only"))
	assert.Empty(t, out.put, "no channel, no usable one, or one of another project: nothing is queued")

	require.NoError(t, send("", "finance-slack", "shop-only", "missing"))
	require.NoError(t, send("online-shop", "shop-only"))
	require.Len(t, out.put, 2)
	assert.Equal(t, []string{finance.ID.String()}, out.put[0].Destinations)
	assert.Equal(t, []string{shop.ID.String()}, out.put[1].Destinations)
}

// What the event is about decides its scope, and its handle, subject and data are carried.
func TestModuleNotifier_TheEventKeepsWhatItIsAbout(t *testing.T) {
	ctx := context.Background()
	n, out := notifierOver([]models.EventDestination{channel("finance-slack", models.DestinationAvailableAll)}, nil)
	base := notifyv1.Notification{
		OrgID: "ou-1", OrgName: "acme", Channels: []string{"finance-slack"}, Type: "ai-gateway.budget.threshold_crossed",
		Subject: "support-llm-monthly", Data: map[string]any{"message": "Spend at 80%"},
	}
	for _, in := range []notifyv1.Notification{
		func() notifyv1.Notification { b := base; b.ID = "org"; return b }(),
		func() notifyv1.Notification { b := base; b.ID, b.Project = "project", "payments"; return b }(),
		func() notifyv1.Notification {
			b := base
			b.ID, b.Project, b.Agent = "agent", "payments", "refund-bot"
			return b
		}(),
	} {
		require.NoError(t, n.Notify(ctx, nil, in))
	}

	require.Len(t, out.put, 3)
	assert.Equal(t, events.ScopeOrg, out.put[0].Scope)
	assert.Equal(t, events.ScopeProject, out.put[1].Scope)
	assert.Equal(t, "payments", out.put[1].Project)
	assert.Equal(t, events.ScopeAgent, out.put[2].Scope)
	assert.Equal(t, "refund-bot", out.put[2].Agent)
	for _, e := range out.put {
		assert.Equal(t, "acme", e.OrgHandle)
		assert.Equal(t, "support-llm-monthly", e.Subject)
		assert.Equal(t, map[string]any{"message": "Spend at 80%"}, e.Data)
	}
}

// A failure to list the channels or to queue the event is the caller's to handle.
func TestModuleNotifier_FailuresAreReturned(t *testing.T) {
	ctx := context.Background()
	in := notifyv1.Notification{OrgID: "ou-1", Channels: []string{"finance-slack"}, Type: "t", ID: "e1"}

	listing := errors.New("database unavailable")
	n, _ := notifierOver(nil, listing)
	err := n.Notify(ctx, nil, in)
	assert.ErrorIs(t, err, listing)
	assert.ErrorContains(t, err, "notification channels")
	_, err = n.Unusable(ctx, "ou-1", "", []string{"finance-slack"})
	assert.ErrorIs(t, err, listing)
	assert.ErrorContains(t, err, "notification channels")

	n, out := notifierOver([]models.EventDestination{channel("finance-slack", models.DestinationAvailableAll)}, nil)
	queuing := errors.New("outbox unavailable")
	out.err = queuing
	err = n.Notify(ctx, nil, in)
	assert.ErrorIs(t, err, queuing)
	assert.ErrorContains(t, err, "queue")
}

// Unusable names the channels a module has to refuse, and says why.
func TestModuleNotifier_UnusableNamesWhatToRefuse(t *testing.T) {
	ctx := context.Background()
	n, _ := notifierOver([]models.EventDestination{
		channel("finance-slack", models.DestinationAvailableOrg),
		channel("shop-only", models.DestinationAvailableProjects, "online-shop"),
	}, nil)

	none, err := n.Unusable(ctx, "ou-1", "", nil)
	require.NoError(t, err)
	assert.Empty(t, none)

	got, err := n.Unusable(ctx, "ou-1", "payments", []string{"finance-slack", "shop-only", "missing"})
	require.NoError(t, err)
	assert.Equal(t, []notifyv1.Unusable{{Handle: "shop-only"}, {Handle: "missing", Missing: true}}, got)

	byName, err := n.Unusable(ctx, "ou-1", "", []string{"Channel finance-slack"})
	require.NoError(t, err)
	assert.Equal(t, []notifyv1.Unusable{{Handle: "Channel finance-slack", Missing: true}}, byName, "a name is not a handle")
}
