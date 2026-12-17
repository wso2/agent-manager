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
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
)

// The old scans of a finished scan's connections are deleted with the
// configured count kept, even when the request that finished it has gone.
func TestShadowPruneScans_KeepsTheConfiguredCount(t *testing.T) {
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsScansKeptPerSource
	t.Cleanup(func() { cfg.ShadowAgentsScansKeptPerSource = prev })
	cfg.ShadowAgentsScansKeptPerSource = 7
	repo := &repomocks.ShadowAgentRepositoryMock{
		PruneScansFunc: func(ctx context.Context, _ string, _ []uuid.UUID, _ int) (int64, error) {
			assert.NoError(t, ctx.Err(), "the delete runs even when the request has gone")
			deadline, ok := ctx.Deadline()
			assert.True(t, ok, "the delete is bounded")
			assert.WithinDuration(t, time.Now().Add(shadowPruneTimeout), deadline, 5*time.Second)
			return 3, nil
		},
	}
	conn := uuid.New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pruneShadowScans(ctx, repo, discardLogger(), shadowTestOU, []string{conn.String(), "not-a-connection"})
	require.Len(t, repo.PruneScansCalls(), 1)
	call := repo.PruneScansCalls()[0]
	assert.Equal(t, shadowTestOU, call.OuID)
	assert.Equal(t, []uuid.UUID{conn}, call.ConnectionIDs)
	assert.Equal(t, 7, call.Keep)

	pruneShadowScans(context.Background(), repo, discardLogger(), shadowTestOU, nil)
	assert.Len(t, repo.PruneScansCalls(), 1, "a scan of no connection deletes nothing")
}

// A cloud scan that finishes deletes the old scans of every connection it
// scanned.
func TestShadowScanner_FinishedScanPrunesItsConnections(t *testing.T) {
	c1, c2 := shadowTestConnection(t, "one"), shadowTestConnection(t, "two")
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		ConnectionIDs: []string{c1.ID.String(), c2.ID.String()},
	}
	h := newShadowScannerHarness(scan, c1, c2)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result { return agentResult("agent_1") },
	}}
	NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger()).RunOnce(context.Background())
	require.NotNil(t, h.finished)
	assert.Equal(t, [][]uuid.UUID{{c1.ID, c2.ID}}, h.pruned)
}

// A results publish deletes the source's old scans once the scan has
// finished, not while it waits for parts. A failed delete is only logged.
func TestShadowPublishRunnerScan_PrunesOnceTheScanFinishes(t *testing.T) {
	f := newPartsFixture()
	f.repo.PruneScansFunc = func(context.Context, string, []uuid.UUID, int) (int64, error) {
		return 0, errors.New("db down")
	}
	ctx := auditableCtx(t)
	resp, err := f.publish(ctx, resultsPart(1, 2, "run-1"))
	require.NoError(t, err)
	require.Equal(t, models.ShadowScanPending, resp.Status)
	assert.Empty(t, f.repo.PruneScansCalls(), "a scan waiting for parts has not finished")

	resp, err = f.publish(ctx, resultsPart(2, 2, "run-1"))
	require.NoError(t, err, "a failed delete never fails the publish")
	assert.Equal(t, models.ShadowScanPartial, resp.Status)
	require.Len(t, f.repo.PruneScansCalls(), 1)
	assert.Equal(t, []uuid.UUID{f.conn.ID}, f.repo.PruneScansCalls()[0].ConnectionIDs)
}

// An inventory upload deletes its source's old scans after it is saved. A
// failed delete is only logged.
func TestShadowUploadInventory_PrunesItsSource(t *testing.T) {
	c := inventoryConnection()
	repo := inventoryRepo(c)
	repo.PruneScansFunc = func(context.Context, string, []uuid.UUID, int) (int64, error) {
		return 0, errors.New("db down")
	}
	svc := newShadowSvc(repo)
	res, err := svc.UploadInventory(auditableCtx(t), shadowTestOU, c.ID, "a.csv", []byte(inventoryCSV))
	require.NoError(t, err, "a failed delete never fails the upload")
	waitForPrunes(svc)
	assert.Equal(t, 2, res.AgentsSaved)
	require.Len(t, repo.PruneScansCalls(), 1)
	assert.Equal(t, []uuid.UUID{c.ID}, repo.PruneScansCalls()[0].ConnectionIDs)
}

// The request that finished a scan does not wait for the delete of old
// scans: it runs in the background.
func TestShadowUploadInventory_DoesNotWaitForThePrune(t *testing.T) {
	c := inventoryConnection()
	repo := inventoryRepo(c)
	release := make(chan struct{})
	repo.PruneScansFunc = func(context.Context, string, []uuid.UUID, int) (int64, error) {
		<-release
		return 0, nil
	}
	svc := newShadowSvc(repo)
	ctx := auditableCtx(t)
	done := make(chan error, 1)
	go func() {
		_, err := svc.UploadInventory(ctx, shadowTestOU, c.ID, "a.csv", []byte(inventoryCSV))
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the upload waited for the delete of old scans")
	}
	close(release)
	waitForPrunes(svc)
	assert.Len(t, repo.PruneScansCalls(), 1)
}
