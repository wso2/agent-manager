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

package gwsvc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func (f *a2aFixture) storedArtifact(t *testing.T, artifact gwmodels.ArtifactRef) *gwmodels.Artifact {
	t.Helper()
	stored, err := gwrepo.NewArtifactRepo(db.GetDB(), gwtest.NewSecrets()).GetByUUID(artifact.ArtifactUUID.String(), artifact.OUID)
	require.NoError(t, err)
	return stored
}

func TestEnsureExposedArtifactKeepsAnAgentRow(t *testing.T) {
	f := newA2AFixture(t)
	gdb := db.GetDB()
	artifacts := gwrepo.NewArtifactRepo(gdb, gwtest.NewSecrets())

	t.Run("an A2A agent's Agent row stays", func(t *testing.T) {
		a2a, a2aKey := f.platformAgent(t)
		got, err := ensureExposedAgentEnvAPIArtifact(gdb, artifacts, a2aKey.OUID, a2aKey.AgentUUID.String(), a2aKey.ProjectName, a2aKey.AgentName,
			f.env.String(), a2aAgentShape)
		require.NoError(t, err)
		assert.Equal(t, a2a.ArtifactUUID, got.UUID)
		assert.Equal(t, gwmodels.KindAgent, f.storedArtifact(t, a2a).Kind)
	})
}
