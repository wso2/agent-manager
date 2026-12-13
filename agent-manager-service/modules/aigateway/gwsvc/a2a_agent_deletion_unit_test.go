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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// undeployedAgentID decodes the artifact UUID an agent.undeployed event names.
func undeployedAgentID(t *testing.T, evt eventhub.Event) string {
	t.Helper()
	require.Equal(t, eventhub.EventType("agent.undeployed"), evt.EventType)
	return deletedAgentID(t, evt)
}

// deletedAgentID decodes the artifact UUID an agent.deleted event names.
func deletedAgentID(t *testing.T, evt eventhub.Event) string {
	t.Helper()
	var envelope struct {
		Payload struct {
			AgentID string `json:"proxyId"`
		} `json:"payload"`
	}
	require.NoError(t, json.Unmarshal([]byte(evt.EventData), &envelope))
	return envelope.Payload.AgentID
}

type agentArtifactDeletionFixture struct {
	svc          *AgentGatewayService
	hub          *recordingEventHub
	agent        uuid.UUID
	steps        []string
	deletedUUIDs []string
	// failDelete makes the artifact delete of that UUID fail with the error.
	failDelete map[string]error
	gateways   map[string]string
	envs       map[string]uuid.UUID
}

// env is the UUID standing in for an environment the test names by label.
func (f *agentArtifactDeletionFixture) env(label string) uuid.UUID {
	if _, ok := f.envs[label]; !ok {
		f.envs[label] = uuid.New()
	}
	return f.envs[label]
}

// gateway is the UUID standing in for a gateway the test names by label.
func (f *agentArtifactDeletionFixture) gateway(label string) string {
	if _, ok := f.gateways[label]; !ok {
		f.gateways[label] = uuid.NewString()
	}
	return f.gateways[label]
}

// newAgentArtifactDeletionFixture stores an Agent artifact of f.agent per environment UUID in artifacts, plus an
// artifact of another agent with the same project and name, which the lookup by agent must not pick up.
func newAgentArtifactDeletionFixture(t *testing.T, artifacts map[string]uuid.UUID, deployedTo map[uuid.UUID][]string) *agentArtifactDeletionFixture {
	t.Helper()
	f := &agentArtifactDeletionFixture{hub: &recordingEventHub{}, agent: uuid.New(), gateways: map[string]string{}, envs: map[string]uuid.UUID{}}
	f.hub.onPublish = func() { f.steps = append(f.steps, "broadcast") }

	other := uuid.New()
	stored := []*gwmodels.Artifact{{UUID: uuid.New(), Handle: agentEnvAPIArtifactHandle("proj", "agent", "env-dev"), Kind: gwmodels.KindAgent, AgentUUID: &other}}
	for env, id := range artifacts {
		handle := agentEnvAPIArtifactHandle("proj", "agent", f.env(env).String())
		stored = append(stored, &gwmodels.Artifact{UUID: id, Handle: handle, Kind: gwmodels.KindAgent, AgentUUID: &f.agent})
	}
	artifactRepo := &gwrepomocks.ArtifactRepositoryMock{
		ListByAgentFunc: func(_ context.Context, kinds []string, agent uuid.UUID, _ string) ([]*gwmodels.Artifact, error) {
			require.Equal(t, gwmodels.AgentArtifactKinds, kinds)
			var found []*gwmodels.Artifact
			for _, a := range stored {
				if *a.AgentUUID == agent {
					found = append(found, a)
				}
			}
			return found, nil
		},
		DeleteFunc: func(_ *gorm.DB, id string) error {
			if err := f.failDelete[id]; err != nil {
				return err
			}
			f.steps = append(f.steps, "delete-artifact")
			f.deletedUUIDs = append(f.deletedUUIDs, id)
			return nil
		},
	}
	sentTo := func(id uuid.UUID) []string {
		var sent []string
		for _, label := range deployedTo[id] {
			sent = append(sent, f.gateway(label))
		}
		return sent
	}
	deploymentRepo := &gwrepomocks.DeploymentRepositoryMock{
		DeleteEventGatewaysFunc: func(_ context.Context, _ string, id uuid.UUID) ([]string, error) {
			f.steps = append(f.steps, "collect")
			return sentTo(id), nil
		},
	}
	deploymentRepo.WithTxFunc = func(*gorm.DB) gwrepo.DeploymentRepository { return deploymentRepo }
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{}, nil
		},
	}
	byAgent := func(agent uuid.UUID) { assert.Equal(t, f.agent, agent, "the rows are found by the agent's id") }
	pubRepo := &gwrepomocks.PlatformAgentExposureRepositoryMock{
		DeleteForDeletedAgentFunc: func(_ context.Context, _ string, agent, _ uuid.UUID) error {
			byAgent(agent)
			f.steps = append(f.steps, "delete-exposure")
			return nil
		},
	}
	pubRepo.WithTxFunc = func(tx *gorm.DB) gwrepo.PlatformAgentExposureRepository {
		assert.Same(t, txSentinel, tx)
		return pubRepo
	}
	cardRepo := &gwrepomocks.A2AAgentCardRepositoryMock{
		DeleteForDeletedAgentFunc: func(_ context.Context, _ string, agent, _ uuid.UUID) error {
			byAgent(agent)
			f.steps = append(f.steps, "delete-card")
			return nil
		},
	}
	cardRepo.WithTxFunc = func(tx *gorm.DB) gwrepo.A2AAgentCardRepository {
		assert.Same(t, txSentinel, tx)
		return cardRepo
	}
	proxyRepo := &gwrepomocks.A2AProxyRepositoryMock{
		DeleteForDeletedAgentFunc: func(_ context.Context, _ string, agent, _ uuid.UUID) error {
			byAgent(agent)
			f.steps = append(f.steps, "delete-proxy")
			return nil
		},
	}
	proxyRepo.WithTxFunc = func(tx *gorm.DB) gwrepo.A2AProxyRepository {
		assert.Same(t, txSentinel, tx)
		return proxyRepo
	}
	publisher := withA2ACore(NewA2APublisher(sentinelTx, pubRepo, proxyRepo, cardRepo, artifactRepo, deploymentRepo,
		testLogger(), NewAgentExposurePublisher(sentinelTx, pubRepo, artifactRepo, deploymentRepo, gatewayRepo, nil, testLogger()), nil), f.hub)
	f.svc = NewAgentGatewayService(nil, &gwtest.Core{}, nil, nil, artifactRepo, nil, gatewayRepo, publisher, cardRepo, publisher.exposure, testLogger(), tierPermissions(), gwtest.NewSecrets())
	return f
}

// Promote, deploy and gateway routing create one artifact per environment, so delete must clear
// every one of them, including an environment the project's pipeline does not list.
func TestDeleteAgentAPIArtifactClearsEveryEnvironmentArtifact(t *testing.T) {
	devID, qaID := uuid.New(), uuid.New()
	f := newAgentArtifactDeletionFixture(t,
		map[string]uuid.UUID{"env-dev": devID, "env-qa": qaID},
		map[uuid.UUID][]string{devID: {"gw-dev"}, qaID: {"gw-qa"}})

	require.NoError(t, f.svc.deleteAgentAPIArtifact(context.Background(), "org-1", f.agent))

	assert.ElementsMatch(t, []string{devID.String(), qaID.String()}, f.deletedUUIDs, "the same-named agent's artifact stays")
	require.Len(t, f.hub.published, 2)
	got := map[string]string{}
	for _, evt := range f.hub.published {
		got[evt.GatewayID] = deletedAgentID(t, evt)
	}
	assert.Equal(t, map[string]string{f.gateway("gw-dev"): devID.String(), f.gateway("gw-qa"): qaID.String()}, got)
}

// Each environment's A2A rows go with its artifact, in its transaction; targets are read before the artifact
// delete cascades the deployment rows away, and the gateway is told last.
func TestDeleteAgentAPIArtifactBroadcastsLast(t *testing.T) {
	devID := uuid.New()
	f := newAgentArtifactDeletionFixture(t,
		map[string]uuid.UUID{"env-dev": devID},
		map[uuid.UUID][]string{devID: {"gw-dev"}})

	require.NoError(t, f.svc.deleteAgentAPIArtifact(context.Background(), "org-1", f.agent))

	assert.Equal(t, []string{"delete-exposure", "delete-proxy", "delete-card", "collect", "delete-artifact", "broadcast"}, f.steps)
}

// A listing failure leaves the artifacts and their gateway Agents behind, so the teardown must say so and retry.
func TestDeleteAgentAPIArtifactReportsAListFailure(t *testing.T) {
	devID := uuid.New()
	f := newAgentArtifactDeletionFixture(t, map[string]uuid.UUID{"env-dev": devID}, nil)
	repo, ok := f.svc.artifactRepo.(*gwrepomocks.ArtifactRepositoryMock)
	require.True(t, ok)
	boom := errors.New("db unavailable")
	repo.ListByAgentFunc = func(context.Context, []string, uuid.UUID, string) ([]*gwmodels.Artifact, error) {
		return nil, boom
	}

	err := f.svc.deleteAgentAPIArtifact(context.Background(), "org-1", f.agent)

	assert.ErrorIs(t, err, boom)
	assert.Empty(t, f.deletedUUIDs)
	assert.Empty(t, f.hub.published)
}

// One artifact that will not delete is reported, while the others are still removed and withdrawn.
func TestDeleteAgentAPIArtifactReportsADeleteFailureAfterTheRest(t *testing.T) {
	devID, qaID := uuid.New(), uuid.New()
	f := newAgentArtifactDeletionFixture(t, map[string]uuid.UUID{"env-dev": devID, "env-qa": qaID},
		map[uuid.UUID][]string{devID: {"gw-1"}, qaID: {"gw-1"}})
	boom := errors.New("db unavailable")
	f.failDelete = map[string]error{qaID.String(): boom}

	err := f.svc.deleteAgentAPIArtifact(context.Background(), "org-1", f.agent)

	assert.ErrorIs(t, err, boom)
	assert.Equal(t, []string{devID.String()}, f.deletedUUIDs)
	require.Len(t, f.hub.published, 1, "only the removed artifact is withdrawn; the other still exists")
	assert.Equal(t, devID.String(), deletedAgentID(t, f.hub.published[0]))
}
