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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// The agent:restart record a write produces names its cause and actor from the
// context the write runs with. These pin that the work which rolls an agent's
// pods outside the agent's own request puts them there.

func TestReconcileWorkloadInjection_NamesTheReconcilerAndCause(t *testing.T) {
	var got context.Context
	injector := &agentIdentityInjectorStub{
		ReconcileForEnvironmentFunc: func(ctx context.Context, _, _, _, _ string) error {
			got = ctx
			return nil
		},
	}
	binding := models.AgentThunderClient{
		OUID: "ou-1", ProjectName: "proj", AgentName: "myagent", EnvironmentName: "dev",
		ProvisioningType: models.AgentProvisioningTypeInternal, RequestedBy: "user-0",
	}

	reconcileWorkloadInjection(context.Background(), injector, binding, audit.CauseIdentityProvisioned, discardLogger())

	require.NotNil(t, got)
	cause, _ := audit.CauseFrom(got)
	assert.Equal(t, audit.CauseIdentityProvisioned, cause)
	e := audit.BuildEvent(got, audit.ActionAgentRestart, audit.WorkerActor(got))
	assert.Equal(t, audit.ActorSystem, e.ActorType)
	assert.Equal(t, systemActorAgentThunderReconciler, e.ActorID)
	assert.Equal(t, "user-0", e.OnBehalfOf, "the reconciler acts for the user who asked for the agent")
}

func TestReconcileIsolationRuntimeClass_NamesTheCause(t *testing.T) {
	var got context.Context
	oc := &clientmocks.OpenChoreoClientMock{
		ListEnvironmentsFunc: func(context.Context, string) ([]*models.EnvironmentResponse, error) {
			return []*models.EnvironmentResponse{{Name: "dev", IsolationTier: utils.IsolationTierGvisor}}, nil
		},
		EnsureReleaseBindingRuntimeClassFunc: func(ctx context.Context, _, _, _, _ string) error {
			got = ctx
			return nil
		},
	}
	svc := &agentManagerService{ocClient: oc, logger: discardLogger()}

	svc.reconcileIsolationRuntimeClass(context.Background(), "ou-1", "myagent",
		[]*models.DeploymentResponse{{Environment: "dev"}})

	require.NotNil(t, got)
	cause, _ := audit.CauseFrom(got)
	assert.Equal(t, audit.CauseRuntimeClassReconciled, cause,
		"a restart from a read of the agent's deployments must say why")
}
