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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

func mappedKeyUUIDs(t *testing.T, evt eventhub.Event) []string {
	t.Helper()
	var dto struct {
		Payload models.ApplicationUpdatedEvent `json:"payload"`
	}
	require.NoError(t, json.Unmarshal([]byte(evt.EventData), &dto))
	uuids := make([]string, 0, len(dto.Payload.Mappings))
	for _, m := range dto.Payload.Mappings {
		uuids = append(uuids, m.APIKeyUUID)
	}
	return uuids
}

// appKeysOf backs the API key repository mock with a fixed environment→keys map.
func appKeysOf(byEnv map[uuid.UUID][]string) *repomocks.APIKeyRepositoryMock {
	return &repomocks.APIKeyRepositoryMock{
		ListByAgentEnvironmentFunc: func(_ context.Context, _, _, _ string, envUUID uuid.UUID) ([]models.StoredAPIKey, error) {
			keys := []models.StoredAPIKey{}
			for _, k := range byEnv[envUUID] {
				keys = append(keys, models.StoredAPIKey{UUID: uuid.MustParse(k)})
			}
			return keys, nil
		},
	}
}

// environments backs the OpenChoreo client mock with a fixed name→UUID map.
func environments(byName map[string]uuid.UUID) *clientmocks.OpenChoreoClientMock {
	return &clientmocks.OpenChoreoClientMock{
		ListEnvironmentsFunc: func(_ context.Context, _ string) ([]*models.EnvironmentResponse, error) {
			envs := []*models.EnvironmentResponse{}
			for name, id := range byName {
				envs = append(envs, &models.EnvironmentResponse{Name: name, UUID: id.String()})
			}
			return envs, nil
		},
	}
}

func TestAIApplicationService_EnsureAndBind(t *testing.T) {
	const ou, project, agent, env = "ou-1", "proj", "agent-a", "default"
	appUUID, envUUID := uuid.New(), uuid.New()
	gateways := &repomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(_ context.Context, _ string) ([]*models.Gateway, error) {
			return []*models.Gateway{{UUID: uuid.New()}}, nil
		},
	}
	existingApp := &repomocks.AIApplicationRepositoryMock{
		CreateFunc: func(_ context.Context, _ *gorm.DB, _ *models.AIApplication) (bool, error) { return false, nil },
		GetByAgentEnvFunc: func(_ context.Context, _, _, _, _ string) (*models.AIApplication, error) {
			return &models.AIApplication{UUID: appUUID, Handle: "h", Name: "n"}, nil
		},
	}

	t.Run("sends the UUID of every key the application owns", func(t *testing.T) {
		// The gateway replaces its whole list on each event, so omitting a key unlinks it.
		proxyKey, providerKey := uuid.NewString(), uuid.NewString()
		hub := &stubEventHub{}
		svc := NewAIApplicationService(existingApp, appKeysOf(map[uuid.UUID][]string{envUUID: {proxyKey, providerKey}}),
			gateways, NewGatewayEventsService(hub), environments(map[string]uuid.UUID{env: envUUID}), discardLogger())

		_, created, err := svc.EnsureAndBind(context.Background(), ou, project, agent, env, "h", "n")

		require.NoError(t, err)
		assert.False(t, created)
		require.Len(t, hub.published, 1)
		assert.ElementsMatch(t, []string{proxyKey, providerKey}, mappedKeyUUIDs(t, hub.published[0]))
	})

	t.Run("reports a newly created application when listing its keys fails", func(t *testing.T) {
		// The caller rolls back applications it created; losing the flag here would orphan the row.
		listErr := errors.New("list failed")
		newApp := &repomocks.AIApplicationRepositoryMock{
			CreateFunc: func(_ context.Context, _ *gorm.DB, app *models.AIApplication) (bool, error) {
				app.UUID = appUUID
				return true, nil
			},
		}
		keys := &repomocks.APIKeyRepositoryMock{
			ListByAgentEnvironmentFunc: func(_ context.Context, _, _, _ string, _ uuid.UUID) ([]models.StoredAPIKey, error) {
				return nil, listErr
			},
		}
		hub := &stubEventHub{}
		svc := NewAIApplicationService(newApp, keys, gateways, NewGatewayEventsService(hub),
			environments(map[string]uuid.UUID{env: envUUID}), discardLogger())

		_, created, err := svc.EnsureAndBind(context.Background(), ou, project, agent, env, "h", "n")

		require.ErrorIs(t, err, listErr)
		assert.True(t, created)
		assert.Empty(t, hub.published)
	})
}

// Gateways do not fetch these links when they reconnect, so any they missed only reach them if pushed.
func TestAIApplicationService_PushToGateway(t *testing.T) {
	linkedApp, devUUID, prodUUID := uuid.New(), uuid.New(), uuid.New()
	proxyKey, providerKey := uuid.NewString(), uuid.NewString()
	apps := &repomocks.AIApplicationRepositoryMock{
		ListByOrgFunc: func(_ context.Context, _ string) ([]models.AIApplication, error) {
			return []models.AIApplication{
				{UUID: linkedApp, EnvironmentName: "dev"},
				{UUID: uuid.New(), EnvironmentName: "prod"},
				{UUID: uuid.New(), EnvironmentName: "deleted"},
			}, nil
		},
	}
	keys := appKeysOf(map[uuid.UUID][]string{devUUID: {proxyKey, providerKey}})
	hub := &stubEventHub{}
	svc := NewAIApplicationService(apps, keys, &repomocks.GatewayRepositoryMock{}, NewGatewayEventsService(hub),
		environments(map[string]uuid.UUID{"dev": devUUID, "prod": prodUUID}), discardLogger())

	require.NoError(t, svc.PushToGateway(context.Background(), "ou-1", "gw-1"))

	require.Len(t, hub.published, 1, "an application without keys has nothing to link")
	assert.Equal(t, "gw-1", hub.published[0].GatewayID)
	assert.Equal(t, linkedApp.String(), hub.published[0].EntityID)
	assert.ElementsMatch(t, []string{proxyKey, providerKey}, mappedKeyUUIDs(t, hub.published[0]))
}

// blockedEventHub never gets to publish, like a hub waiting for a lock.
type blockedEventHub struct{ stubEventHub }

func (*blockedEventHub) PublishEvent(ctx context.Context, _ string, _ eventhub.Event) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * time.Second):
		return errors.New("publishing ignored the caller's context")
	}
}

func TestAIApplicationService_PushToGatewayStopsPublishingWithItsContext(t *testing.T) {
	devUUID := uuid.New()
	apps := &repomocks.AIApplicationRepositoryMock{
		ListByOrgFunc: func(context.Context, string) ([]models.AIApplication, error) {
			return []models.AIApplication{{UUID: uuid.New(), EnvironmentName: "dev"}}, nil
		},
	}
	svc := NewAIApplicationService(apps, appKeysOf(map[uuid.UUID][]string{devUUID: {uuid.NewString()}}), &repomocks.GatewayRepositoryMock{},
		NewGatewayEventsService(&blockedEventHub{}), environments(map[string]uuid.UUID{"dev": devUUID}), discardLogger())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, svc.PushToGateway(ctx, "ou-1", "gw-1"), context.DeadlineExceeded)
}

// A save can publish a newer key list between the push reading the keys and sending them. The gateway keeps
// whichever list arrives last, so the push must end on the current one.
func TestAIApplicationService_PushToGatewayEndsOnTheCurrentKeys(t *testing.T) {
	devUUID, oldKey, newKey := uuid.New(), uuid.NewString(), uuid.NewString()
	stored := map[uuid.UUID][]string{devUUID: {oldKey}}
	apps := &repomocks.AIApplicationRepositoryMock{
		ListByOrgFunc: func(context.Context, string) ([]models.AIApplication, error) {
			return []models.AIApplication{{UUID: uuid.New(), EnvironmentName: "dev"}}, nil
		},
	}
	keys := appKeysOf(stored)
	list := keys.ListByAgentEnvironmentFunc
	keys.ListByAgentEnvironmentFunc = func(ctx context.Context, ou, project, agent string, env uuid.UUID) ([]models.StoredAPIKey, error) {
		result, err := list(ctx, ou, project, agent, env)
		stored[devUUID] = []string{oldKey, newKey} // saved right after the push first read the keys
		return result, err
	}
	hub := &stubEventHub{}
	svc := NewAIApplicationService(apps, keys, &repomocks.GatewayRepositoryMock{}, NewGatewayEventsService(hub),
		environments(map[string]uuid.UUID{"dev": devUUID}), discardLogger())

	require.NoError(t, svc.PushToGateway(context.Background(), "ou-1", "gw-1"))

	require.NotEmpty(t, hub.published)
	assert.ElementsMatch(t, []string{oldKey, newKey}, mappedKeyUUIDs(t, hub.published[len(hub.published)-1]))
}

// A save for the same agent can commit keys between the check and the delete, and would then find its application gone.
func TestAIApplicationService_DeleteIfUnused(t *testing.T) {
	const ou, project, agent, env = "ou-1", "proj", "agent-a", "default"
	envUUID, key := uuid.New(), uuid.NewString()

	tests := []struct {
		name        string
		before      []string // keys stored when the application is checked
		after       []string // keys stored once it is deleted
		wantDeletes int
		wantCreates int
	}{
		{name: "keeps an application that has keys", before: []string{key}, after: []string{key}},
		{name: "deletes an application without keys", wantDeletes: 1},
		{name: "recreates it when a save added keys meanwhile", after: []string{key}, wantDeletes: 1, wantCreates: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stored := map[uuid.UUID][]string{envUUID: tt.before}
			apps := &repomocks.AIApplicationRepositoryMock{
				GetByAgentEnvFunc: func(context.Context, string, string, string, string) (*models.AIApplication, error) {
					return &models.AIApplication{UUID: uuid.New(), Handle: "h", Name: "n"}, nil
				},
				DeleteByAgentEnvFunc: func(context.Context, *gorm.DB, string, string, string, string) error {
					stored[envUUID] = tt.after
					return nil
				},
				CreateFunc: func(_ context.Context, _ *gorm.DB, app *models.AIApplication) (bool, error) {
					assert.Equal(t, "h", app.Handle)
					assert.Equal(t, "n", app.Name)
					return true, nil
				},
			}
			gateways := &repomocks.GatewayRepositoryMock{
				GetByOrganizationIDFunc: func(context.Context, string) ([]*models.Gateway, error) {
					return []*models.Gateway{{UUID: uuid.New()}}, nil
				},
			}
			hub := &stubEventHub{}
			svc := NewAIApplicationService(apps, appKeysOf(stored), gateways, NewGatewayEventsService(hub),
				environments(map[string]uuid.UUID{env: envUUID}), discardLogger())

			require.NoError(t, svc.DeleteIfUnused(context.Background(), ou, project, agent, env, envUUID))

			assert.Len(t, apps.DeleteByAgentEnvCalls(), tt.wantDeletes)
			assert.Len(t, apps.CreateCalls(), tt.wantCreates)
			if tt.wantCreates > 0 {
				require.NotEmpty(t, hub.published)
				assert.Equal(t, tt.after, mappedKeyUUIDs(t, hub.published[len(hub.published)-1]))
			}
		})
	}
}

// Another configuration of the agent can start using the application before this one is rolled back.
func TestRollbackProxies_KeepsAnApplicationStillInUse(t *testing.T) {
	envUUID := uuid.New()
	apps := &repomocks.AIApplicationRepositoryMock{}
	svc := &agentConfigurationService{
		logger: discardLogger(),
		aiApplicationService: NewAIApplicationService(apps, appKeysOf(map[uuid.UUID][]string{envUUID: {uuid.NewString()}}),
			&repomocks.GatewayRepositoryMock{}, nil, environments(nil), discardLogger()),
	}

	// The repository mock panics if the application is looked up or deleted.
	svc.rollbackProxies(context.Background(), []rollbackResource{{
		createdNewApp: true, appAgentID: "agent-a", appProjectName: "proj", appEnvName: "default", appEnvUUID: envUUID,
	}}, "ou-1")

	assert.Empty(t, apps.DeleteByAgentEnvCalls())
}

// countingEventHub counts events published from another goroutine.
type countingEventHub struct {
	stubEventHub
	published atomic.Int32
}

func (h *countingEventHub) PublishEvent(context.Context, string, eventhub.Event) error {
	h.published.Add(1)
	return nil
}

// A gateway drops links to API keys it hasn't stored yet and doesn't say when it has stored them.
func TestAIApplicationService_SchedulePush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		devUUID := uuid.New()
		apps := &repomocks.AIApplicationRepositoryMock{
			ListByOrgFunc: func(context.Context, string) ([]models.AIApplication, error) {
				return []models.AIApplication{{UUID: uuid.New(), EnvironmentName: "dev"}}, nil
			},
		}
		hub := &countingEventHub{}
		svc := NewAIApplicationService(apps, appKeysOf(map[uuid.UUID][]string{devUUID: {uuid.NewString()}}),
			&repomocks.GatewayRepositoryMock{}, NewGatewayEventsService(hub),
			environments(map[string]uuid.UUID{"dev": devUUID}), discardLogger())
		publishedAfter := func(d time.Duration) int32 {
			time.Sleep(d)
			synctest.Wait()
			return hub.published.Load()
		}

		ctx, cancel := context.WithCancel(context.Background())
		svc.SchedulePush(ctx, "ou-1", "gw-1")
		cancel() // the request that triggers the push ends long before it runs
		assert.Zero(t, publishedAfter(3*time.Second), "the gateway is still storing its keys")

		svc.SchedulePush(context.Background(), "ou-1", "gw-1")
		assert.Zero(t, publishedAfter(3*time.Second), "a newer key sync replaces the scheduled push")
		assert.EqualValues(t, 1, publishedAfter(2*time.Second))
		assert.EqualValues(t, 2, publishedAfter(25*time.Second), "a slow sync is covered by a second push")
		assert.EqualValues(t, 2, publishedAfter(time.Hour))
		svc.pushMu.Lock()
		defer svc.pushMu.Unlock()
		assert.Empty(t, svc.pushes, "finished pushes are forgotten")
	})
}
