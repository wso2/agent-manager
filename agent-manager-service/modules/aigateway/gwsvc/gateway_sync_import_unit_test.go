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
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// The gateway already holds what it created, so its startup sync never lists an import.
func TestListGatewayDeploymentsSkipsImports(t *testing.T) {
	deployedAt := gwmodels.NewPerformedAt(time.Now())
	amp := syncRow(gwmodels.KindLLMProvider, "amp", gwmodels.GatewaySyncStateDeployed, uuid.NewString(), deployedAt)
	imported := syncRow(gwmodels.KindLLMProvider, "imported", gwmodels.GatewaySyncStateDeployed, uuid.NewString(), deployedAt)
	imported.Imported = true
	repo := &gwrepomocks.DeploymentRepositoryMock{
		ListForGatewaySyncFunc: func(context.Context, string, string) ([]gwmodels.GatewaySyncRow, error) {
			return []gwmodels.GatewaySyncRow{imported, amp}, nil
		},
	}

	got, err := newGatewayInternalServiceWithDeployments(repo).ListGatewayDeployments(context.Background(), "ou-1", "gw-1")

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, amp.ArtifactUUID.String(), got[0].ArtifactID)
	assert.Equal(t, amp.DeploymentID, got[0].DeploymentID)
}

// The batch fetch never returns an import's content, even when the gateway names its deployment.
func TestFetchDeploymentBatchSkipsImports(t *testing.T) {
	content := func(handle string, imported bool) gwmodels.GatewayDeploymentContent {
		return gwmodels.GatewayDeploymentContent{
			ArtifactRef:  gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: uuid.New(), Kind: gwmodels.KindMCPMapping, Handle: handle},
			DeploymentID: uuid.New(),
			Content:      []byte("spec:\n  name: " + handle + "\n"),
			Imported:     imported,
		}
	}
	amp, imported := content("amp", false), content("imported", true)
	repo := &gwrepomocks.DeploymentRepositoryMock{
		ListContentForGatewayFunc: func(context.Context, string, string, []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error) {
			return []gwmodels.GatewayDeploymentContent{imported, amp}, nil
		},
	}

	got, err := newGatewayInternalServiceWithDeployments(repo).FetchDeploymentBatch(context.Background(), "ou-1", "gw-1",
		[]string{imported.DeploymentID.String(), amp.DeploymentID.String()})

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, amp.DeploymentID.String(), got[0].DeploymentID)
	assert.Equal(t, amp.Content, got[0].Content)
}
