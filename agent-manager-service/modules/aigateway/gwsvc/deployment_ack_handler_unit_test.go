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
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

func recordingAckRepo() *gwrepomocks.DeploymentRepositoryMock {
	return &gwrepomocks.DeploymentRepositoryMock{
		ApplyAckFunc: func(context.Context, string, gwmodels.DeploymentAck, gwrepo.AfterLiveFunc) (bool, error) {
			return true, nil
		},
	}
}

func TestDeploymentAckHandlerRecordsAgentAcksUnderEitherResourceType(t *testing.T) {
	for _, resourceType := range []string{"agentproxy", "Agent"} {
		t.Run(resourceType, func(t *testing.T) {
			repo := recordingAckRepo()
			msg := `{"type":"deployment.ack","payload":{"deploymentId":"d-1","artifactId":"a-1","resourceType":"` +
				resourceType + `","action":"deploy","status":"success"}}`

			assert.True(t, NewDeploymentAckHandler(repo, nil, nil).HandleMessage("gw-1", []byte(msg)))

			calls := repo.ApplyAckCalls()
			require.Len(t, calls, 1)
			assert.Equal(t, "gw-1", calls[0].GatewayID)
			assert.Equal(t, gwmodels.DeploymentAck{
				DeploymentID: "d-1", ArtifactID: "a-1", ResourceType: resourceType,
				Action: gwmodels.DeploymentAckActionDeploy, Status: gwmodels.DeploymentAckStatusSuccess,
			}, calls[0].Ack)
		})
	}
}

// Undeploy events carry an empty deployment id, which the gateway echoes; the ack is applied on artifact and gateway.
func TestDeploymentAckHandlerAppliesAnUndeployAckWithNoDeploymentID(t *testing.T) {
	for _, resourceType := range []string{"llmprovider", "llmproxy", "mcpproxy", "Agent"} {
		t.Run(resourceType, func(t *testing.T) {
			repo := recordingAckRepo()
			msg := `{"type":"deployment.ack","payload":{"deploymentId":"","artifactId":"a-1","resourceType":"` +
				resourceType + `","action":"undeploy","status":"success"}}`

			assert.True(t, NewDeploymentAckHandler(repo, nil, nil).HandleMessage("gw-1", []byte(msg)))

			calls := repo.ApplyAckCalls()
			require.Len(t, calls, 1)
			assert.Empty(t, calls[0].Ack.DeploymentID)
			assert.Equal(t, "a-1", calls[0].Ack.ArtifactID)
			assert.Equal(t, gwmodels.DeploymentAckActionUndeploy, calls[0].Ack.Action)
		})
	}
}

func TestDeploymentAckHandlerSkipsUnsupportedResourceTypes(t *testing.T) {
	repo := recordingAckRepo()
	msg := `{"type":"deployment.ack","payload":{"deploymentId":"d-1","artifactId":"a-1","resourceType":"websubapi",` +
		`"action":"deploy","status":"success"}}`

	assert.True(t, NewDeploymentAckHandler(repo, nil, nil).HandleMessage("gw-1", []byte(msg)))
	assert.Empty(t, repo.ApplyAckCalls())
}

func TestAckAcceptsAPIResourceType(t *testing.T) {
	repo := recordingAckRepo()
	msg := `{"type":"deployment.ack","payload":{"deploymentId":"d-1","artifactId":"a-1","resourceType":"api",` +
		`"action":"deploy","status":"success"}}`

	assert.True(t, NewDeploymentAckHandler(repo, nil, nil).HandleMessage("gw-1", []byte(msg)))
	assert.Len(t, repo.ApplyAckCalls(), 1)
}

func TestDeploymentAckHandlerPassesItsAfterLiveHook(t *testing.T) {
	repo := recordingAckRepo()
	called := false
	afterLive := func(context.Context, *gorm.DB, gwmodels.Placement, uuid.UUID) error {
		called = true
		return nil
	}
	msg := `{"type":"deployment.ack","payload":{"deploymentId":"d-1","artifactId":"a-1","resourceType":"Agent",` +
		`"action":"deploy","status":"success"}}`

	assert.True(t, NewDeploymentAckHandler(repo, afterLive, nil).HandleMessage("gw-1", []byte(msg)))

	calls := repo.ApplyAckCalls()
	require.Len(t, calls, 1)
	require.NotNil(t, calls[0].AfterLive)
	require.NoError(t, calls[0].AfterLive(context.Background(), nil, gwmodels.Placement{}, uuid.Nil))
	assert.True(t, called)
}

// The gateway acknowledges Models and model endpoints as "model" and "modelendpoint"; an ack left unapplied would let
// the deployment time out as failed though the gateway serves it.
func TestAckAcceptsModelResourceTypes(t *testing.T) {
	for _, resourceType := range []string{"model", "modelendpoint"} {
		repo := recordingAckRepo()
		msg := `{"type":"deployment.ack","payload":{"deploymentId":"d-1","artifactId":"a-1","resourceType":"` +
			resourceType + `","action":"deploy","status":"success"}}`

		assert.True(t, NewDeploymentAckHandler(repo, nil, nil).HandleMessage("gw-1", []byte(msg)))
		assert.Len(t, repo.ApplyAckCalls(), 1, resourceType)
	}
}

// servingRepo is a deployment repository that records model.serving reports.
type servingRepo struct {
	*gwrepomocks.DeploymentRepositoryMock
	got []gwmodels.ModelServing
}

func (r *servingRepo) ApplyModelServing(_ context.Context, _ string, s gwmodels.ModelServing) (bool, error) {
	r.got = append(r.got, s)
	return true, nil
}

// A gateway's model.serving report reaches the repository, which records the endpoints a deployed Model is left off.
func TestDeploymentAckHandlerRecordsModelServing(t *testing.T) {
	repo := &servingRepo{DeploymentRepositoryMock: recordingAckRepo()}
	msg := `{"type":"model.serving","payload":{"artifactId":"a-1","handle":"sonnet",` +
		`"notServed":[{"endpoint":"partners","reason":"no transformer"}]}}`

	assert.True(t, NewDeploymentAckHandler(repo, nil, nil).HandleMessage("gw-1", []byte(msg)))
	require.Len(t, repo.got, 1)
	assert.Equal(t, "sonnet", repo.got[0].Handle)
	assert.Equal(t, []gwmodels.ModelNotServed{{Endpoint: "partners", Reason: "no transformer"}}, repo.got[0].NotServed)
	assert.Empty(t, repo.ApplyAckCalls())
}
