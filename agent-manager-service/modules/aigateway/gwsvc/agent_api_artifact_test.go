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
	"context"
	"errors"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

var errRollback = errors.New("roll back the test transaction")

// lostInsertRace commits an artifact for a fresh handle and returns a repo whose first lookup
// misses it, as when a concurrent first enable inserts between the lookup and the insert.
func lostInsertRace(t *testing.T) (ouID, envID string, winner *gwmodels.Artifact, racing gwrepo.ArtifactRepository) {
	t.Helper()
	artifacts := gwrepo.NewArtifactRepo(db.GetDB(), gwtest.NewSecrets())
	ouID, envID = dbtest.Org(t, db.GetDB()), uuid.New().String()
	winner = &gwmodels.Artifact{
		UUID: uuid.New(), Handle: agentEnvAPIArtifactHandle("checkout", "weather", envID),
		Name: "weather-winner-" + envID[:8], Version: "v1.0", Kind: gwmodels.KindAgent, OUID: ouID,
	}
	require.NoError(t, artifacts.Create(db.GetDB(), winner))
	t.Cleanup(func() { _ = artifacts.Delete(db.GetDB(), winner.UUID.String()) })

	lookups := 0
	reads := artifacts
	mock := &gwrepomocks.ArtifactRepositoryMock{
		GetByHandleFunc: func(handle, ouID string) (*gwmodels.Artifact, error) {
			lookups++
			if lookups == 1 {
				return nil, gwerr.ErrArtifactNotFound
			}
			return reads.GetByHandle(handle, ouID)
		},
		CreateFunc: artifacts.Create,
	}
	mock.WithTxFunc = func(tx *gorm.DB) gwrepo.ArtifactRepository {
		reads = artifacts.WithTx(tx)
		return mock
	}
	return ouID, envID, winner, mock
}

// Inside a transaction the artifact is read through it, so one the transaction created is found, not inserted again.
func TestEnsureAgentEnvAPIArtifactReadsThroughTheCallersTransaction(t *testing.T) {
	artifacts := gwrepo.NewArtifactRepo(db.GetDB(), gwtest.NewSecrets())
	ouID, envID := dbtest.Org(t, db.GetDB()), uuid.New().String()

	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		created, err := ensureAgentEnvAPIArtifact(tx, artifacts, ouID, testArtifactAgent, "checkout", "weather", envID, gwmodels.KindAgent)
		require.NoError(t, err)
		again, err := ensureAgentEnvAPIArtifact(tx, artifacts, ouID, testArtifactAgent, "checkout", "weather", envID, gwmodels.KindAgent)
		require.NoError(t, err)
		assert.Equal(t, created.UUID, again.UUID)
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)
}

func TestEnsureAgentEnvAPIArtifactSurvivesLosingTheInsertRaceInsideATransaction(t *testing.T) {
	ouID, envID, winner, racing := lostInsertRace(t)

	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		got, err := ensureAgentEnvAPIArtifact(tx, racing, ouID, testArtifactAgent, "checkout", "weather", envID, gwmodels.KindAgent)
		require.NoError(t, err)
		assert.Equal(t, winner.UUID, got.UUID)
		require.NoError(t, tx.Exec("SELECT 1").Error, "the caller's transaction is still usable")
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)
}

func TestEnsureAgentEnvAPIArtifactReturnsTheWinnerOutsideATransaction(t *testing.T) {
	ouID, envID, winner, racing := lostInsertRace(t)

	got, err := ensureAgentEnvAPIArtifact(db.GetDB(), racing, ouID, testArtifactAgent, "checkout", "weather", envID, gwmodels.KindAgent)

	require.NoError(t, err)
	assert.Equal(t, winner.UUID, got.UUID)
}

func TestEnsureAgentEnvAPIArtifactCreatesKind(t *testing.T) {
	artifacts := gwrepo.NewArtifactRepo(db.GetDB(), gwtest.NewSecrets())
	ouID, envID := dbtest.Org(t, db.GetDB()), uuid.New().String()

	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		created, err := ensureAgentEnvAPIArtifact(tx, artifacts, ouID, testArtifactAgent, "checkout", "weather", envID, gwmodels.KindRestAPI)
		require.NoError(t, err)
		assert.Equal(t, gwmodels.KindRestAPI, created.Kind)

		_, err = ensureAgentEnvAPIArtifact(tx, artifacts, ouID, testArtifactAgent, "checkout", "weather", envID, gwmodels.KindAgent)
		assert.Error(t, err, "an existing artifact of another kind is not switched")
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)
}

func TestEnsureAgentEnvAPIArtifactRefusesTheWinnerOfAnotherKindInTheInsertRace(t *testing.T) {
	ouID, envID, _, racing := lostInsertRace(t)

	_, err := ensureAgentEnvAPIArtifact(db.GetDB(), racing, ouID, testArtifactAgent, "checkout", "weather", envID, gwmodels.KindRestAPI)

	assert.Error(t, err)
}

// testArtifactAgent is the agent the artifacts the tests ensure belong to.
const testArtifactAgent = "0198c0de-0000-7000-8000-0000000000a1"

// A new artifact records its agent, and ListByAgent finds that agent's artifacts of the agent kinds alone.
func TestListByAgentFindsOnlyThatAgentsArtifacts(t *testing.T) {
	artifacts := gwrepo.NewArtifactRepo(db.GetDB(), gwtest.NewSecrets())
	ouID := dbtest.Org(t, db.GetDB())
	agent, sameName := uuid.New(), uuid.New()
	create := func(agentID uuid.UUID, kind string) *gwmodels.Artifact {
		a, err := ensureAgentEnvAPIArtifact(db.GetDB(), artifacts, ouID, agentID.String(), "checkout", "weather-"+agentID.String()[:8],
			uuid.New().String(), kind)
		require.NoError(t, err)
		require.Equal(t, agentID, *a.AgentUUID)
		t.Cleanup(func() { _ = artifacts.Delete(db.GetDB(), a.UUID.String()) })
		return a
	}
	dev, qa := create(agent, gwmodels.KindAgent), create(agent, gwmodels.KindRestAPI)
	create(agent, gwmodels.KindWebSubAPI)
	create(sameName, gwmodels.KindAgent)

	got, err := artifacts.ListByAgent(context.Background(), gwmodels.AgentArtifactKinds, agent, ouID)

	require.NoError(t, err)
	gotUUIDs := make([]uuid.UUID, 0, len(got))
	for _, a := range got {
		gotUUIDs = append(gotUUIDs, a.UUID)
	}
	assert.ElementsMatch(t, []uuid.UUID{dev.UUID, qa.UUID}, gotUUIDs)
}
