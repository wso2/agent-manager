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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const storedAgentsCapMessage = "This organization stores 50,000 discovered agents, the most it can. " +
	"Delete the agents it no longer needs in Unmanaged agents, or delete a source and its agents in Sources, " +
	"then upload again."

// maxStoredAgentsInTest sets SHADOW_AGENTS_MAX_STORED_AGENTS for one test.
func maxStoredAgentsInTest(t *testing.T, n int) {
	t.Helper()
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsMaxStoredAgents
	cfg.ShadowAgentsMaxStoredAgents = n
	t.Cleanup(func() { cfg.ShadowAgentsMaxStoredAgents = prev })
}

// storing makes the repository count stored agents for the test org only.
func storing(t *testing.T, n int64) func(context.Context, string) (int64, error) {
	t.Helper()
	return func(_ context.Context, ouID string) (int64, error) {
		assert.Equal(t, shadowTestOU, ouID, "the organization's own agents are counted")
		return n, nil
	}
}

func TestShadowUploadInventory_RefusedAtTheStoredAgentsCap(t *testing.T) {
	maxStoredAgentsInTest(t, 50000)
	c := inventoryConnection()

	repo := inventoryRepo(c)
	repo.CountStoredFindingsFunc = storing(t, 50000)
	repo.SaveUploadedScanFunc = nil // reaching the save panics
	rec := &recordingAuditor{}
	_, err := newShadowSvc(repo).UploadInventory(audit.WithRecorder(context.Background(), rec), shadowTestOU, c.ID,
		"agents.csv", []byte(inventoryCSV))
	require.ErrorIs(t, err, utils.ErrShadowStoredAgentsLimit)
	assert.Equal(t, storedAgentsCapMessage, err.Error())
	assert.Empty(t, rec.events, "nothing is recorded for an upload that saves nothing")

	repo = inventoryRepo(c)
	repo.CountStoredFindingsFunc = storing(t, 60000)
	repo.SaveUploadedScanFunc = nil
	_, err = newShadowSvc(repo).UploadInventory(auditableCtx(t), shadowTestOU, c.ID, "agents.csv", []byte(inventoryCSV))
	require.ErrorIs(t, err, utils.ErrShadowStoredAgentsLimit, "over the cap")

	// The cap is checked before the file is parsed: a file that cannot be
	// used is refused for the cap too.
	repo = inventoryRepo(c)
	repo.CountStoredFindingsFunc = storing(t, 50000)
	repo.SaveUploadedScanFunc = nil
	_, err = newShadowSvc(repo).UploadInventory(auditableCtx(t), shadowTestOU, c.ID, "agents.csv", []byte("not,a\n"))
	require.ErrorIs(t, err, utils.ErrShadowStoredAgentsLimit)

	// One below the cap the whole file is saved, even though it takes the
	// organization past the cap.
	repo = inventoryRepo(c)
	repo.CountStoredFindingsFunc = storing(t, 49999)
	res, err := newShadowSvc(repo).UploadInventory(auditableCtx(t), shadowTestOU, c.ID, "agents.csv",
		[]byte(inventoryCSV))
	require.NoError(t, err)
	assert.Equal(t, 2, res.AgentsSaved)
}

// The cap comes from the configuration.
func TestShadowUploadInventory_ConfiguredStoredAgentsCap(t *testing.T) {
	maxStoredAgentsInTest(t, 1234)
	c := inventoryConnection()
	repo := inventoryRepo(c)
	repo.CountStoredFindingsFunc = storing(t, 1234)
	repo.SaveUploadedScanFunc = nil
	_, err := newShadowSvc(repo).UploadInventory(auditableCtx(t), shadowTestOU, c.ID, "agents.csv", []byte(inventoryCSV))
	require.ErrorIs(t, err, utils.ErrShadowStoredAgentsLimit)
	assert.Contains(t, err.Error(), "stores 1,234 discovered agents")
}

// A publish, a part and a console upload of new results are refused at the
// cap before anything is recorded or saved.
func TestShadowPublishRunnerScan_RefusedAtTheStoredAgentsCap(t *testing.T) {
	maxStoredAgentsInTest(t, 50000)
	req := &models.PublishShadowScanRequest{
		Complete: true, ScannedRepositories: []string{"a"},
		Agents: []models.PublishShadowScanAgent{codeAgent("acme/a:agent.py", "a", "github.d1_agent_dependency")},
	}
	for name, send := range map[string]func(*publishFixture, context.Context) (*models.PublishShadowScanResponse, error){
		"publish": func(f *publishFixture, ctx context.Context) (*models.PublishShadowScanResponse, error) {
			return f.publish(ctx, req)
		},
		"part": func(f *publishFixture, ctx context.Context) (*models.PublishShadowScanResponse, error) {
			return f.publish(ctx, resultsPart(1, 2, "run-1"))
		},
		"upload": func(f *publishFixture, ctx context.Context) (*models.PublishShadowScanResponse, error) {
			return f.upload(ctx, req)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPartsFixture()
			f.repo.CountStoredFindingsFunc = storing(t, 50000)
			f.repo.PublishScanResultsFunc = nil // reaching the save panics
			rec := &recordingAuditor{}
			_, err := send(f, audit.WithRecorder(context.Background(), rec))
			require.ErrorIs(t, err, utils.ErrShadowStoredAgentsLimit)
			assert.Equal(t, storedAgentsCapMessage, err.Error())
			assert.Empty(t, rec.events, "nothing is recorded for results that save nothing")
			assert.Equal(t, models.ShadowScanPending, f.scan.Status, "the scan still waits for its results")
		})
	}
}

// A repeat of a publish or a part already saved writes nothing, so it still
// gets the scan's state at the cap.
func TestShadowPublishRunnerScan_RepeatAtTheStoredAgentsCap(t *testing.T) {
	maxStoredAgentsInTest(t, 50000)
	req := &models.PublishShadowScanRequest{
		Complete: true, ScannedRepositories: []string{"a"},
		Agents: []models.PublishShadowScanAgent{codeAgent("acme/a:agent.py", "a", "github.d1_agent_dependency")},
	}

	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
		models.ShadowScanOptions{})
	f.scan.Status, f.scan.FindingsCount, f.scan.PublishBodySHA256 = models.ShadowScanSucceeded, 1, publishBodySum(req)
	f.repo.CountStoredFindingsFunc = nil // counting panics: a repeat never counts
	f.repo.PublishScanResultsFunc = nil
	got, err := f.publish(auditableCtx(t), req)
	require.NoError(t, err)
	assert.Equal(t, &models.PublishShadowScanResponse{
		ScanID: f.scan.ID.String(), Status: models.ShadowScanSucceeded, FindingsCount: 1,
	}, got)

	f = newPartsFixture()
	_, err = f.publish(auditableCtx(t), resultsPart(1, 2, "run-1"))
	require.NoError(t, err, "below the cap")
	saves := len(f.repo.PublishScanResultsCalls())
	f.repo.CountStoredFindingsFunc = storing(t, 50000)
	resp, err := f.publish(auditableCtx(t), resultsPart(1, 2, "run-1"))
	require.NoError(t, err, "the same part again gets the scan's state")
	assert.Equal(t, models.ShadowScanPending, resp.Status)
	assert.Len(t, f.repo.PublishScanResultsCalls(), saves, "a repeat saves nothing")
	_, err = f.publish(auditableCtx(t), resultsPart(2, 2, "run-1"))
	require.ErrorIs(t, err, utils.ErrShadowStoredAgentsLimit, "a new part is refused")
}

// A platform scan lists the platforms' real agents, so it is never refused
// at the cap: it does not even count the stored agents.
func TestShadowScanner_NotLimitedByTheStoredAgentsCap(t *testing.T) {
	maxStoredAgentsInTest(t, 1)
	c := shadowTestConnection(t, "OpenAI prod")
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		ConnectionIDs: []string{c.ID.String()},
	}
	h := newShadowScannerHarness(scan, c)
	h.repo.CountStoredFindingsFunc = nil // counting panics
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: agentsConnector(3)}
	fastShadowScanner(h, connectors).RunOnce(context.Background())

	assert.Len(t, h.applied[c.ID.String()].Findings, 3)
	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanSucceeded, h.finished.Status)
	assert.Empty(t, h.repo.CountStoredFindingsCalls())
}

func TestWithThousands(t *testing.T) {
	for n, want := range map[int]string{1: "1", 999: "999", 1000: "1,000", 50000: "50,000", 1234567: "1,234,567"} {
		assert.Equal(t, want, withThousands(n))
	}
}
