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
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

var shadowPublishCreatedAt = time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)

// publishFixture is a pending scan of one connection and a repository that
// holds them and records the publish.
type publishFixture struct {
	conn models.ShadowConnection
	scan models.ShadowScan
	// token is the scan token issued for scan; publish sends it.
	token     string
	repo      *repomocks.ShadowAgentRepositoryMock
	published *repositories.ShadowScanPublish
}

func newPublishFixture(provider string, cfg models.ShadowConnectionConfig, opts models.ShadowScanOptions) *publishFixture {
	f := &publishFixture{conn: models.ShadowConnection{
		ID: uuid.New(), OUID: shadowTestOU, Name: "repos", Provider: provider, Config: cfg,
	}}
	f.token = "scan-token-" + uuid.NewString()
	sum := sha256.Sum256([]byte(f.token))
	f.scan = models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanPending,
		ConnectionIDs: []string{f.conn.ID.String()}, Options: opts, CreatedAt: shadowPublishCreatedAt,
		ScanTokenSHA256: sum[:],
	}
	f.repo = shadowRepoWith(f.conn)
	f.repo.GetScanFunc = func(_ context.Context, ouID string, id uuid.UUID) (*models.ShadowScan, error) {
		if ouID != shadowTestOU || id != f.scan.ID {
			return nil, gorm.ErrRecordNotFound
		}
		s := f.scan
		return &s, nil
	}
	f.repo.PublishScanResultsFunc = func(_ context.Context, in repositories.ShadowScanPublish) (int, error) {
		f.published = &in
		return len(in.Apply.Findings), nil
	}
	f.repo.CountStoredFindingsFunc = func(context.Context, string) (int64, error) { return 0, nil }
	f.repo.ListOrgFindingsFunc = func(context.Context, string) ([]models.ShadowFinding, error) {
		return []models.ShadowFinding{}, nil
	}
	f.repo.ApplyCorrelationFunc = func(context.Context, string, map[uuid.UUID][]models.ShadowFindingRelation,
		map[uuid.UUID][]models.ShadowFindingSignal,
	) error {
		return nil
	}
	return f
}

// publish publishes req to the scan with its own scan token.
func (f *publishFixture) publish(ctx context.Context, req *models.PublishShadowScanRequest) (*models.PublishShadowScanResponse, error) {
	return f.publishWithToken(jwtassertion.ContextWithJWT(ctx, f.token), req)
}

// publishWithToken publishes req with whatever token ctx carries.
func (f *publishFixture) publishWithToken(
	ctx context.Context, req *models.PublishShadowScanRequest,
) (*models.PublishShadowScanResponse, error) {
	svc := newPublishSvc(f.repo)
	res, err := svc.PublishRunnerScan(ctx, shadowTestOU, f.scan.ID, req, publishBodySum(req))
	waitForPrunes(svc)
	return res, err
}

// waitForPrunes waits for the deletes of old scans svc started in the
// background.
func waitForPrunes(svc ShadowAgentService) {
	svc.(*shadowAgentService).prunes.Wait()
}

// publishBodySum is the SHA-256 of req sent as a request body.
func publishBodySum(req *models.PublishShadowScanRequest) []byte {
	body, err := json.Marshal(req)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(body)
	return sum[:]
}

func (f *publishFixture) upload(ctx context.Context, req *models.PublishShadowScanRequest) (*models.PublishShadowScanResponse, error) {
	svc := newPublishSvc(f.repo)
	res, err := svc.UploadRunnerScanResults(ctx, shadowTestOU, f.scan.ID, req)
	waitForPrunes(svc)
	return res, err
}

// newPublishSvc is a service with source code scans turned on. Publishing
// needs no token issuer.
func newPublishSvc(repo *repomocks.ShadowAgentRepositoryMock) ShadowAgentService {
	return newRunnerShadowSvc(repo, shadowRunner(nil))
}

func codeAgent(id, repo, code string) models.PublishShadowScanAgent {
	return models.PublishShadowScanAgent{
		ExternalID: id, Name: id, Repository: repo,
		Attributes: map[string]any{"reviewedBy": "rules"},
		Evidence:   []models.PublishShadowScanSignal{{Code: code, Source: "requirements.txt"}},
	}
}

func TestShadowPublishRunnerScan_GitHubSavesAgentsAndUnfinishedRepos(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub,
		models.ShadowConnectionConfig{Organization: "acme", Repositories: []string{"Agent-A", "b", "c"}},
		models.ShadowScanOptions{})
	agent := codeAgent("acme/agent-a:src/agent.py", "Agent-A", "github.d1_agent_dependency")
	agent.Attributes["repositoryUrl"] = "https://user:pw@github.com/acme/Agent-A?token=x"
	agent.Attributes["snippet"] = shadowPromptMark
	agent.Evidence[0].Observed = map[string]any{"frameworks": float64(2), "prompt": shadowPromptMark + strings.Repeat("x", 80)}
	rec := &recordingAuditor{}

	resp, err := f.publish(audit.WithRecorder(context.Background(), rec), &models.PublishShadowScanRequest{
		Complete:            true,
		ScannedRepositories: []string{"agent-a", " B ", "agent-a"},
		FailedRepositories:  []models.PublishShadowScanFailedRepository{{Name: "Other", Reason: "clone failed: token=SECRET"}},
		Agents:              []models.PublishShadowScanAgent{agent},
	})
	require.NoError(t, err)
	require.NotNil(t, f.published)

	ap := f.published.Apply
	assert.Equal(t, f.scan.ID, ap.ScanID)
	assert.Equal(t, f.conn.ID, ap.ConnectionID)
	assert.True(t, ap.ScanStartedAt.Equal(shadowPublishCreatedAt), "a pending scan started when it was created")
	assert.True(t, ap.Complete)
	assert.ElementsMatch(t, []string{"other", "c"}, ap.UnfinishedScopes,
		"the failed repository and the configured one the command did not scan")
	require.Len(t, ap.Findings, 1)
	fi := ap.Findings[0]
	assert.Equal(t, models.ShadowKindCodeAgent, fi.Finding.Kind)
	assert.Equal(t, models.ShadowProviderGitHub, fi.Finding.Provider)
	assert.Equal(t, "agent-a", fi.Finding.Scope, "GitHub scopes are lower-cased")
	assert.Equal(t, map[string]any{"reviewedBy": "rules", "repositoryUrl": "https://github.com/acme/Agent-A"},
		fi.Finding.Attributes, "allow-listed attributes, the URL without credentials")
	require.Len(t, fi.Signals, 1)
	assert.NotContains(t, fi.Signals[0].Observed, "prompt")
	assert.True(t, fi.Signals[0].DetectedAt.Equal(shadowPublishCreatedAt),
		"evidence is dated when the scan was created, so a later scan can remove it")
	assert.WithinDuration(t, time.Now().Add(-shadowScanTokenLife), f.published.TokenExpiredCreatedBy, time.Minute,
		"a scan older than the life of its token is refused")

	assert.Equal(t, models.ShadowScanPartial, f.published.Status)
	assert.Equal(t, "partial", f.published.Result.Outcome)
	assert.Equal(t, []string{"agent-a", "b"}, f.published.Result.ScannedRepositories)
	require.Len(t, f.published.Result.FailedRepositories, 1)
	assert.Equal(t, "other", f.published.Result.FailedRepositories[0].Name)
	assert.NotContains(t, f.published.Result.FailedRepositories[0].Message, "SECRET", "reasons are scrubbed")
	assert.Equal(t, &models.PublishShadowScanResponse{ScanID: f.scan.ID.String(), Status: models.ShadowScanPartial, FindingsCount: 1}, resp)

	require.Len(t, rec.events, 2, "intent and outcome")
	assert.Equal(t, audit.ActionShadowScanPublish, rec.events[0].Action)
	assert.Equal(t, audit.OutcomeUnknown, rec.events[0].Outcome)
	assert.Equal(t, audit.OutcomeSuccess, rec.events[1].Outcome)
	assert.Len(t, f.repo.ApplyCorrelationCalls(), 1, "agents are correlated after the publish")
}

func TestShadowPublishRunnerScan_AllRepositoriesLeavesOnlyFailedUnfinished(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub,
		models.ShadowConnectionConfig{Organization: "acme", AllRepositories: true, Repositories: []string{"stale"}},
		models.ShadowScanOptions{})
	_, err := f.publish(auditableCtx(t), &models.PublishShadowScanRequest{
		Complete: true, ScannedRepositories: []string{"a"},
	})
	require.NoError(t, err)
	assert.Empty(t, f.published.Apply.UnfinishedScopes)
	assert.True(t, f.published.Apply.Complete)
	assert.Equal(t, models.ShadowScanSucceeded, f.published.Status)
	assert.Equal(t, "ok", f.published.Result.Outcome)
	assert.Empty(t, f.published.Result.Message, "a connection of every repository lists none, so none was left out")
}

// A scan of fewer repositories than the connection lists stays succeeded,
// with a note on how many were left out; with a failure both are said.
func TestShadowPublishRunnerScan_ListedRepositoriesLeftOut(t *testing.T) {
	cfg := models.ShadowConnectionConfig{Organization: "acme", Repositories: []string{"a", "B", "acme/c", "b", " "}}
	for _, tc := range []struct {
		name    string
		req     models.PublishShadowScanRequest
		status  string
		outcome string
		message string
	}{
		{
			name: "two left out", req: models.PublishShadowScanRequest{Complete: true, ScannedRepositories: []string{"a"}},
			status: models.ShadowScanSucceeded, outcome: "ok",
			message: "2 of 3 listed repositories were not in this scan; their agents were kept",
		},
		{
			name: "one left out", req: models.PublishShadowScanRequest{Complete: true, ScannedRepositories: []string{"acme/A", "b"}},
			status: models.ShadowScanSucceeded, outcome: "ok",
			message: "1 of 3 listed repositories was not in this scan; its agents were kept",
		},
		{
			name: "none left out", req: models.PublishShadowScanRequest{Complete: true, ScannedRepositories: []string{"a", "b", "c"}},
			status: models.ShadowScanSucceeded, outcome: "ok",
		},
		{
			name: "a failed one is not left out",
			req: models.PublishShadowScanRequest{
				Complete: true, ScannedRepositories: []string{"a"},
				FailedRepositories: []models.PublishShadowScanFailedRepository{{Name: "c", Reason: "x"}},
			},
			status: models.ShadowScanPartial, outcome: "partial",
			message: "1 of 2 repositories could not be scanned; 1 of 3 listed repositories was not in this scan; " +
				"its agents were kept",
		},
		{
			name: "every scanned one failed",
			req: models.PublishShadowScanRequest{
				Complete:           true,
				FailedRepositories: []models.PublishShadowScanFailedRepository{{Name: "a", Reason: "x"}},
			},
			status: models.ShadowScanFailed, outcome: "failed",
			message: "1 repository could not be scanned; 2 of 3 listed repositories were not in this scan; " +
				"their agents were kept",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPublishFixture(models.ShadowProviderGitHub, cfg, models.ShadowScanOptions{})
			req := tc.req
			resp, err := f.publish(auditableCtx(t), &req)
			require.NoError(t, err)
			assert.Equal(t, tc.status, resp.Status)
			assert.Equal(t, tc.outcome, f.published.Result.Outcome)
			assert.Equal(t, tc.message, f.published.Result.Message)
		})
	}
}

func TestShadowPublishRunnerScan_IncompleteListing(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{AllRepositories: true},
		models.ShadowScanOptions{})
	resp, err := f.publish(auditableCtx(t), &models.PublishShadowScanRequest{Complete: false, ScannedRepositories: []string{"a"}})
	require.NoError(t, err)
	assert.False(t, f.published.Apply.Complete, "a command that could not list every repository marks nothing gone")
	assert.Equal(t, models.ShadowScanPartial, resp.Status, "an incomplete listing is not a success")
	assert.Equal(t, "partial", f.published.Result.Outcome)
	assert.Equal(t, "could not list every repository; no agents were marked gone", f.published.Result.Message)

	// With failed repositories too, both are said.
	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{AllRepositories: true},
		models.ShadowScanOptions{})
	_, err = f.publish(auditableCtx(t), &models.PublishShadowScanRequest{
		ScannedRepositories: []string{"a"},
		FailedRepositories:  []models.PublishShadowScanFailedRepository{{Name: "b", Reason: "x"}},
	})
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPartial, f.published.Status)
	assert.Equal(t, "1 of 2 repositories could not be scanned; could not list every repository; no agents were marked gone",
		f.published.Result.Message)
}

func TestShadowPublishRunnerScan_GitHubOrgPrefixIsTheSameRepository(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub,
		models.ShadowConnectionConfig{Organization: "Acme", Repositories: []string{"one", "two", "three"}},
		models.ShadowScanOptions{})
	_, err := f.publish(auditableCtx(t), &models.PublishShadowScanRequest{
		Complete:            true,
		ScannedRepositories: []string{"acme/One", "two"},
		FailedRepositories:  []models.PublishShadowScanFailedRepository{{Name: "ACME/three", Reason: "x"}},
		Agents:              []models.PublishShadowScanAgent{codeAgent("a", "Acme/One", "github.d1_agent_dependency")},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two"}, f.published.Result.ScannedRepositories)
	assert.Equal(t, []string{"three"}, f.published.Apply.UnfinishedScopes, "org/repo and repo are the same repository")
	require.Len(t, f.published.Apply.Findings, 1)
	assert.Equal(t, "one", f.published.Apply.Findings[0].Finding.Scope, "the finding scope matches the lists")
	assert.True(t, f.published.Apply.Complete)
}

func TestShadowPublishRunnerScan_EveryRepositoryFailed(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{AllRepositories: true},
		models.ShadowScanOptions{})
	resp, err := f.publish(auditableCtx(t), &models.PublishShadowScanRequest{
		Complete:           true,
		FailedRepositories: []models.PublishShadowScanFailedRepository{{Name: "a", Reason: "x"}, {Name: "b", Reason: "y"}},
	})
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, resp.Status)
	assert.Equal(t, "failed", f.published.Result.Outcome)
	assert.NotEqual(t, models.ShadowScanExpiredMessage, f.published.Result.Message)
}

func TestShadowPublishRunnerScan_RejectsInvalidAgents(t *testing.T) {
	withAttrs := func(a models.PublishShadowScanAgent, attrs map[string]any) models.PublishShadowScanAgent {
		a.Attributes = attrs
		return a
	}
	good := codeAgent("acme/a:agent.py", "a", "github.d1_agent_dependency")
	noEvidence := good
	noEvidence.Evidence = nil
	noID := good
	noID.ExternalID = " "
	noRepo := good
	noRepo.Repository = ""
	unknownCode := codeAgent("x", "a", "github.d99_unknown")
	otherProvider := codeAgent("x", "a", "openai.agent_object")
	tooMuchEvidence := good
	tooMuchEvidence.Evidence = make([]models.PublishShadowScanSignal, maxShadowPublishEvidence+1)
	notScanned := codeAgent("acme/b:agent.py", "b", "github.d1_agent_dependency")

	cases := []struct {
		name string
		opts models.ShadowScanOptions
		req  models.PublishShadowScanRequest
	}{
		{"empty externalId", models.ShadowScanOptions{}, models.PublishShadowScanRequest{Agents: []models.PublishShadowScanAgent{noID}}},
		{"no evidence", models.ShadowScanOptions{}, models.PublishShadowScanRequest{Agents: []models.PublishShadowScanAgent{noEvidence}}},
		{"empty repository", models.ShadowScanOptions{}, models.PublishShadowScanRequest{Agents: []models.PublishShadowScanAgent{noRepo}}},
		{"repository not scanned", models.ShadowScanOptions{}, models.PublishShadowScanRequest{Agents: []models.PublishShadowScanAgent{notScanned}}},
		{"unknown evidence code", models.ShadowScanOptions{}, models.PublishShadowScanRequest{Agents: []models.PublishShadowScanAgent{unknownCode}}},
		{"another provider's code", models.ShadowScanOptions{}, models.PublishShadowScanRequest{Agents: []models.PublishShadowScanAgent{otherProvider}}},
		{"reviewedBy missing", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			Agents: []models.PublishShadowScanAgent{withAttrs(good, map[string]any{})},
		}},
		{"reviewedBy unknown", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			Agents: []models.PublishShadowScanAgent{withAttrs(good, map[string]any{"reviewedBy": "human"})},
		}},
		{"reviewedBy not text", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			Agents: []models.PublishShadowScanAgent{withAttrs(good, map[string]any{"reviewedBy": true})},
		}},
		{"AI review not chosen", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			Agents: []models.PublishShadowScanAgent{withAttrs(good, map[string]any{"reviewedBy": "ai_review"})},
		}},
		{"a valid agent does not save an invalid one", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			Agents: []models.PublishShadowScanAgent{good, noEvidence},
		}},
		{"repeated externalId", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			Agents: []models.PublishShadowScanAgent{good, good},
		}},
		{"too many agents", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			Agents: make([]models.PublishShadowScanAgent, maxShadowPublishAgents+1),
		}},
		{"too much evidence", models.ShadowScanOptions{}, models.PublishShadowScanRequest{Agents: []models.PublishShadowScanAgent{tooMuchEvidence}}},
		{"too many scanned repositories", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			ScannedRepositories: make([]string, maxShadowPublishRepositories+1),
		}},
		{"too many failed repositories", models.ShadowScanOptions{}, models.PublishShadowScanRequest{
			FailedRepositories: make([]models.PublishShadowScanFailedRepository, maxShadowPublishRepositories+1),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{AllRepositories: true}, tc.opts)
			f.repo.PublishScanResultsFunc = nil // reaching the repository panics
			if tc.req.ScannedRepositories == nil {
				tc.req.ScannedRepositories = []string{"a"} // so each case fails for its own reason
			}
			_, err := f.publish(auditableCtx(t), &tc.req)
			require.ErrorIs(t, err, utils.ErrInvalidInput)
			switch tc.name {
			case "repeated externalId":
				assert.Contains(t, err.Error(), `agent 1 ("acme/a:agent.py") repeats an externalId`)
			case "repository not scanned":
				assert.Contains(t, err.Error(), `agent 0 ("acme/b:agent.py") is in repository "b", which these results do not list as scanned`)
			}
		})
	}
}

func TestShadowPublishRunnerScan_AcceptsAIReviewWhenChosen(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{AllRepositories: true},
		models.ShadowScanOptions{AIReview: true})
	a := codeAgent("x", "a", "github.d7_tool_calling")
	b := codeAgent("y", "a", "github.d7_tool_calling")
	a.Attributes["reviewedBy"], b.Attributes["reviewedBy"] = "ai_review", "rules"
	_, err := f.publish(auditableCtx(t), &models.PublishShadowScanRequest{
		Complete: true, ScannedRepositories: []string{"a"}, Agents: []models.PublishShadowScanAgent{a, b},
	})
	require.NoError(t, err)
	assert.Len(t, f.published.Apply.Findings, 2)
}

func TestShadowPublishRunnerScan_NotFound(t *testing.T) {
	req := &models.PublishShadowScanRequest{Complete: true}

	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	_, err := newPublishSvc(f.repo).PublishRunnerScan(auditableCtx(t), "ou-other", f.scan.ID, req, publishBodySum(req))
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "another org's scan is not found")

	f.repo.GetScanFunc = func(context.Context, string, uuid.UUID) (*models.ShadowScan, error) {
		return nil, errors.New("db down")
	}
	_, err = f.publish(auditableCtx(t), req)
	require.Error(t, err)
	assert.NotErrorIs(t, err, utils.ErrShadowScanNotFound, "a real error is not masked as not found")

	f = newPublishFixture(models.ShadowProviderOpenAI, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	_, err = f.publish(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "a cloud platform has no source code scan")

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.scan.ConnectionIDs = []string{f.conn.ID.String(), uuid.NewString()}
	_, err = f.publish(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "a scan of several connections is not a source code scan")

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.scan.ConnectionIDs = []string{uuid.NewString()}
	_, err = f.publish(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowConnectionNotFound, "the connection was deleted")

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.PublishScanResultsFunc = func(context.Context, repositories.ShadowScanPublish) (int, error) {
		return 0, gorm.ErrRecordNotFound
	}
	_, err = f.publish(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "deleted while publishing")
}

// The check a publish makes before it takes an upload slot reads only the
// scan's token hash, and refuses as the publish does: a token of another
// scan, no token and a scan with no token hash are refused, and an unknown
// scan is not found.
func TestShadowCheckRunnerScanToken(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
		models.ShadowScanOptions{DirectUpload: true})
	other := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
		models.ShadowScanOptions{DirectUpload: true})
	stored := f.scan.ScanTokenSHA256
	var readErr error
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetScanTokenSHA256Func: func(_ context.Context, ouID string, id uuid.UUID) ([]byte, error) {
			if readErr != nil {
				return nil, readErr
			}
			if ouID != shadowTestOU || id != f.scan.ID {
				return nil, gorm.ErrRecordNotFound
			}
			return stored, nil
		},
	}
	svc := newPublishSvc(repo)
	check := func(token string, ouID string, id uuid.UUID) error {
		ctx := context.Background()
		if token != "" {
			ctx = jwtassertion.ContextWithJWT(ctx, token)
		}
		return svc.CheckRunnerScanToken(ctx, ouID, id)
	}

	require.NoError(t, check(f.token, shadowTestOU, f.scan.ID))
	require.ErrorIs(t, check(other.token, shadowTestOU, f.scan.ID), utils.ErrShadowScanTokenNotForScan,
		"another scan's token of the same org")
	require.ErrorIs(t, check("", shadowTestOU, f.scan.ID), utils.ErrShadowScanTokenNotForScan, "no token")
	require.ErrorIs(t, check(f.token, shadowTestOU, uuid.New()), utils.ErrShadowScanNotFound,
		"an unknown scan")
	require.ErrorIs(t, check(f.token, "ou-other", f.scan.ID), utils.ErrShadowScanNotFound,
		"the scan of another org")
	stored = nil
	require.ErrorIs(t, check(f.token, shadowTestOU, f.scan.ID), utils.ErrShadowScanTokenNotForScan,
		"a scan with no token hash")
	readErr = errors.New("the database is down")
	err := check(f.token, shadowTestOU, f.scan.ID)
	require.ErrorIs(t, err, readErr)
	assert.NotErrorIs(t, err, utils.ErrShadowScanTokenNotForScan)
	assert.Len(t, repo.GetScanCalls(), 0, "the whole scan is not read")
}

// A scan token publishes only to the scan it was issued for: a token of
// another scan of the same organization, no token, or a scan that stores no
// token hash (its results file is uploaded from the console) is refused before
// anything is saved.
func TestShadowPublishRunnerScan_TokenBoundToScan(t *testing.T) {
	req := &models.PublishShadowScanRequest{Complete: true}
	newFixture := func() *publishFixture {
		f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
			models.ShadowScanOptions{DirectUpload: true})
		f.repo.PublishScanResultsFunc = nil // reaching the save panics
		return f
	}

	f := newFixture()
	other := newFixture()
	_, err := f.publishWithToken(jwtassertion.ContextWithJWT(auditableCtx(t), other.token), req)
	require.ErrorIs(t, err, utils.ErrShadowScanTokenNotForScan, "another scan's token of the same org")

	f = newFixture()
	_, err = f.publishWithToken(jwtassertion.ContextWithJWT(auditableCtx(t), f.token+"x"), req)
	require.ErrorIs(t, err, utils.ErrShadowScanTokenNotForScan, "a different token")

	f = newFixture()
	_, err = f.publishWithToken(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanTokenNotForScan, "no token in the request")

	f = newFixture()
	f.scan.ScanTokenSHA256 = nil
	_, err = f.publish(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanTokenNotForScan, "a scan with no token hash")

	f = newFixture()
	f.scan.Status = models.ShadowScanFailed
	_, err = f.publishWithToken(jwtassertion.ContextWithJWT(auditableCtx(t), other.token), req)
	require.ErrorIs(t, err, utils.ErrShadowScanTokenNotForScan, "the token is checked before the scan's state")

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
		models.ShadowScanOptions{DirectUpload: true})
	_, err = f.publish(auditableCtx(t), req)
	require.NoError(t, err, "the scan's own token")
	require.NotNil(t, f.published)
}

// A scan command retries a publish whose answer was lost. The repeat, with
// the scan's own token and the same body, gets the saved status and agent
// count and writes nothing, whether the first publish had committed before it
// was read or committed while the repeat waited for the scan's lock. A
// different body, a publish after a console upload and a console upload to a
// published scan are still refused.
func TestShadowPublishRunnerScan_RepeatAfterPublish(t *testing.T) {
	req := &models.PublishShadowScanRequest{
		Complete: true, ScannedRepositories: []string{"a"},
		Agents: []models.PublishShadowScanAgent{codeAgent("acme/a:agent.py", "a", "github.d1_agent_dependency")},
	}
	other := &models.PublishShadowScanRequest{Complete: true, ScannedRepositories: []string{"a"}}
	published := func(status string, bodySum []byte) *publishFixture {
		f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
			models.ShadowScanOptions{})
		f.scan.Status, f.scan.FindingsCount, f.scan.PublishBodySHA256 = status, 3, bodySum
		f.scan.Results = []models.ShadowScanConnectionResult{{Outcome: "ok", Message: "1 of 2 repositories could not be scanned"}}
		f.repo.PublishScanResultsFunc = nil // reaching the save panics
		f.repo.ListOrgFindingsFunc = nil    // and so does correlating again
		return f
	}
	for _, status := range []string{models.ShadowScanSucceeded, models.ShadowScanPartial, models.ShadowScanFailed} {
		f := published(status, publishBodySum(req))
		rec := &recordingAuditor{}
		got, err := f.publish(audit.WithRecorder(context.Background(), rec), req)
		require.NoError(t, err, status)
		assert.Equal(t, &models.PublishShadowScanResponse{
			ScanID: f.scan.ID.String(), Status: status, FindingsCount: 3,
		}, got)
		assert.Empty(t, rec.events, "nothing is recorded for a repeat that saves nothing")

		_, err = f.publish(auditableCtx(t), other)
		require.ErrorIs(t, err, utils.ErrShadowScanNotPending, "a different body to a published scan")
		assert.Contains(t, err.Error(), "already published")

		_, err = f.upload(auditableCtx(t), req)
		require.ErrorIs(t, err, utils.ErrShadowScanNotPending, "a console upload to a published scan")
		assert.Contains(t, err.Error(), "already published")

		// A console upload stores no body hash, so no publish repeats it.
		f = published(status, nil)
		_, err = f.publish(auditableCtx(t), req)
		require.ErrorIs(t, err, utils.ErrShadowScanNotPending, "a publish after a console upload")
		assert.Contains(t, err.Error(), "already published")
	}

	// The first publish committed while the repeat waited for the lock.
	for name, tc := range map[string]struct {
		first   *models.PublishShadowScanRequest
		wantErr bool
	}{"same body": {req, false}, "different body": {other, true}} {
		f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
			models.ShadowScanOptions{})
		f.repo.PublishScanResultsFunc = func(context.Context, repositories.ShadowScanPublish) (int, error) {
			f.scan.Status, f.scan.FindingsCount = models.ShadowScanSucceeded, 4
			f.scan.PublishBodySHA256 = publishBodySum(tc.first)
			return 0, fmt.Errorf("%w: already published", utils.ErrShadowScanNotPending)
		}
		f.repo.ListOrgFindingsFunc = nil
		got, err := f.publish(auditableCtx(t), req)
		if tc.wantErr {
			require.ErrorIs(t, err, utils.ErrShadowScanNotPending, name)
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, &models.PublishShadowScanResponse{
			ScanID: f.scan.ID.String(), Status: models.ShadowScanSucceeded, FindingsCount: 4,
		}, got)
	}

	// A scan that ended with no results is still refused, before any save,
	// and when it ended while the publish waited for the lock.
	for _, msg := range []string{
		models.ShadowScanExpiredMessage, models.ShadowScanCancelledMessage,
		models.ShadowScanPlatformDeletedMessage, models.ShadowScanSupersededMessage,
	} {
		ended := []models.ShadowScanConnectionResult{{Outcome: "failed", Message: msg}}
		f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
		f.scan.Status, f.scan.Results = models.ShadowScanFailed, ended
		f.repo.PublishScanResultsFunc = nil
		_, err := f.publish(auditableCtx(t), req)
		require.Error(t, err, msg)
		require.True(t, errors.Is(err, utils.ErrShadowScanNotPending) || errors.Is(err, utils.ErrShadowScanSuperseded), msg)

		f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
		f.repo.PublishScanResultsFunc = func(_ context.Context, _ repositories.ShadowScanPublish) (int, error) {
			f.scan.Status, f.scan.Results = models.ShadowScanFailed, ended
			return 0, repositories.ShadowScanNotPendingError(&f.scan)
		}
		_, err = f.publish(auditableCtx(t), req)
		require.Error(t, err, msg)
		require.True(t, errors.Is(err, utils.ErrShadowScanNotPending) || errors.Is(err, utils.ErrShadowScanSuperseded), msg)
	}
}

// A publish stores the SHA-256 of its body with the results, a console
// upload stores none, and the save runs to its end when the sender has gone
// away, so the sender's retry finds the results saved.
func TestShadowPublishRunnerScan_StoresBodyHashAndOutlivesTheSender(t *testing.T) {
	req := &models.PublishShadowScanRequest{Complete: true, ScannedRepositories: []string{"a"}}
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
		models.ShadowScanOptions{})
	saveCtxErr := errors.New("not saved")
	f.repo.PublishScanResultsFunc = func(ctx context.Context, in repositories.ShadowScanPublish) (int, error) {
		f.published, saveCtxErr = &in, ctx.Err()
		return 0, nil
	}
	ctx, cancel := context.WithCancel(auditableCtx(t))
	cancel() // the sender went away
	_, err := f.publish(ctx, req)
	require.NoError(t, err)
	require.NoError(t, saveCtxErr, "the save is not cancelled with the request")
	assert.Equal(t, publishBodySum(req), f.published.BodySHA256)

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{Organization: "acme"},
		models.ShadowScanOptions{})
	_, err = f.upload(auditableCtx(t), req)
	require.NoError(t, err)
	assert.Nil(t, f.published.BodySHA256, "a console upload stores no body hash")
}

func TestShadowPublishRunnerScan_Conflicts(t *testing.T) {
	req := &models.PublishShadowScanRequest{Complete: true}

	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.scan.Status = models.ShadowScanFailed
	f.scan.Results = []models.ShadowScanConnectionResult{{Outcome: "failed", Message: models.ShadowScanExpiredMessage}}
	f.repo.PublishScanResultsFunc = nil
	_, err := f.publish(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), models.ShadowScanExpiredMessage)

	for _, repoErr := range []error{
		utils.ErrShadowScanSuperseded,
		utils.ErrShadowScanTokenExpired,
		fmt.Errorf("%w: already published", utils.ErrShadowScanNotPending),
	} {
		f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
		f.repo.PublishScanResultsFunc = func(context.Context, repositories.ShadowScanPublish) (int, error) {
			return 0, repoErr
		}
		_, err = f.publish(auditableCtx(t), req)
		require.ErrorIs(t, err, repoErr)
	}
}

// The console upload saves exactly what the scan publisher saves, with no
// scan token time limit, and is recorded as the signed-in user's.
func TestShadowUploadRunnerScanResults_SavesLikeAPublish(t *testing.T) {
	cfg := models.ShadowConnectionConfig{Organization: "acme", Repositories: []string{"a", "b"}}
	req := &models.PublishShadowScanRequest{
		Complete:            true,
		ScannedRepositories: []string{"a"},
		FailedRepositories:  []models.PublishShadowScanFailedRepository{{Name: "B", Reason: "x"}},
		Agents:              []models.PublishShadowScanAgent{codeAgent("acme/a:agent.py", "a", "github.d1_agent_dependency")},
	}
	published := newPublishFixture(models.ShadowProviderGitHub, cfg, models.ShadowScanOptions{})
	want, err := published.publish(auditableCtx(t), req)
	require.NoError(t, err)

	f := newPublishFixture(models.ShadowProviderGitHub, cfg, models.ShadowScanOptions{})
	f.scan.ID = published.scan.ID
	f.scan.CreatedAt = time.Now().Add(-30 * 24 * time.Hour) // pending scans wait for their results
	rec := &recordingAuditor{}
	got, err := f.upload(audit.WithRecorder(context.Background(), rec), req)
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.True(t, f.published.TokenExpiredCreatedBy.IsZero(), "an upload is not limited by a scan token's life")
	assert.Equal(t, published.published.Apply.UnfinishedScopes, f.published.Apply.UnfinishedScopes)
	wantResult := published.published.Result
	wantResult.ConnectionID = f.conn.ID.String()
	assert.Equal(t, wantResult, f.published.Result)
	assert.Equal(t, published.published.Status, f.published.Status)
	assert.Len(t, f.published.Apply.Findings, 1)

	require.Len(t, rec.events, 2, "intent and outcome, fail-closed")
	assert.Equal(t, audit.ActionShadowScanPublish, rec.events[0].Action)
	assert.NotEqual(t, audit.ActorService, rec.events[0].ActorType, "the signed-in user, not a scan token")
	assert.NotEqual(t, audit.SurfacePublisher, rec.events[0].Surface)
	assert.Equal(t, audit.OutcomeSuccess, rec.events[1].Outcome)
}

func TestShadowUploadRunnerScanResults_Refusals(t *testing.T) {
	req := &models.PublishShadowScanRequest{Complete: true}

	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.PublishScanResultsFunc = nil // reaching the repository panics
	_, err := newPublishSvc(f.repo).UploadRunnerScanResults(auditableCtx(t), "ou-other", f.scan.ID, req)
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "another org's scan is not found")

	f = newPublishFixture(models.ShadowProviderOpenAI, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.PublishScanResultsFunc = nil
	_, err = f.upload(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "a cloud platform has no source code scan")

	for _, msg := range []string{
		models.ShadowScanCancelledMessage, models.ShadowScanExpiredMessage,
		models.ShadowScanPlatformDeletedMessage,
	} {
		f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
		f.scan.Status = models.ShadowScanFailed
		f.scan.Results = []models.ShadowScanConnectionResult{{Outcome: "failed", Message: msg}}
		f.repo.PublishScanResultsFunc = nil
		_, err = f.upload(auditableCtx(t), req)
		require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
		assert.Contains(t, err.Error(), msg)
	}

	// A scan a newer one superseded is refused as the newer-scan rule
	// refuses it, before any change.
	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.scan.Status = models.ShadowScanFailed
	f.scan.Results = []models.ShadowScanConnectionResult{{Outcome: "failed", Message: models.ShadowScanSupersededMessage}}
	f.repo.PublishScanResultsFunc = nil
	_, err = f.upload(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanSuperseded)

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.PublishScanResultsFunc = func(context.Context, repositories.ShadowScanPublish) (int, error) {
		return 0, utils.ErrShadowScanSuperseded
	}
	_, err = f.upload(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanSuperseded, "an older scan uploading after a newer one published")

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.PublishScanResultsFunc = nil
	_, err = f.upload(auditableCtx(t), &models.PublishShadowScanRequest{
		Agents: make([]models.PublishShadowScanAgent, maxShadowPublishAgents+1),
	})
	require.ErrorIs(t, err, utils.ErrInvalidInput, "the publish limits apply")

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.GetScanFunc = nil
	_, err = newShadowSvc(f.repo).UploadRunnerScanResults(auditableCtx(t), shadowTestOU, f.scan.ID, req)
	require.ErrorIs(t, err, ErrShadowScanPublishDisabled)

	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.PublishScanResultsFunc = nil
	_, err = f.upload(context.Background(), req)
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
}

func TestShadowCancelRunnerScan(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.CancelPendingScanFunc = func(_ context.Context, ouID string, id uuid.UUID, _ time.Time) (bool, error) {
		assert.Equal(t, shadowTestOU, ouID)
		assert.Equal(t, f.scan.ID, id)
		f.scan.Status = models.ShadowScanFailed
		f.scan.Results = []models.ShadowScanConnectionResult{{Outcome: "failed", Message: models.ShadowScanCancelledMessage}}
		return true, nil
	}
	got, err := newPublishSvc(f.repo).CancelRunnerScan(context.Background(), shadowTestOU, f.scan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	require.Len(t, f.repo.CancelPendingScanCalls(), 1)

	// Cancelled already, or published: refused before any change.
	f.repo.CancelPendingScanFunc = nil
	_, err = newPublishSvc(f.repo).CancelRunnerScan(context.Background(), shadowTestOU, f.scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), models.ShadowScanCancelledMessage)

	_, err = newPublishSvc(f.repo).CancelRunnerScan(context.Background(), "ou-other", f.scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "another org's scan is not found")

	// A scan that ended without results says why, not that it finished.
	f.scan.Results = []models.ShadowScanConnectionResult{{Outcome: "failed", Message: models.ShadowScanSupersededMessage}}
	_, err = newPublishSvc(f.repo).CancelRunnerScan(context.Background(), shadowTestOU, f.scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanSuperseded)
	f.scan.Results = []models.ShadowScanConnectionResult{{Outcome: "failed", Message: models.ShadowScanPlatformDeletedMessage}}
	_, err = newPublishSvc(f.repo).CancelRunnerScan(context.Background(), shadowTestOU, f.scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), models.ShadowScanPlatformDeletedMessage)

	// Its results arrived between the read and the cancel.
	f = newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.CancelPendingScanFunc = func(context.Context, string, uuid.UUID, time.Time) (bool, error) {
		f.scan.Status = models.ShadowScanSucceeded
		return false, nil
	}
	_, err = newPublishSvc(f.repo).CancelRunnerScan(context.Background(), shadowTestOU, f.scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), "already published")
}

// While source code scans are turned off, publishing is refused before the
// scan is read or anything is saved.
func TestShadowPublishRunnerScan_TurnedOff(t *testing.T) {
	require.ErrorIs(t, ErrShadowScanPublishDisabled, utils.ErrNotFound)
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.GetScanFunc = nil // reaching the repository panics
	f.repo.PublishScanResultsFunc = nil
	req := &models.PublishShadowScanRequest{Complete: true, Agents: []models.PublishShadowScanAgent{
		codeAgent("a", "repo-a", "github.d1_agent_dependency"),
	}}

	for name, svc := range map[string]ShadowAgentService{
		"turned off": newRunnerShadowSvc(f.repo, NewShadowScanRunner(config.Config{}, discardLogger())),
		"zero value": newShadowSvc(f.repo),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.PublishRunnerScan(auditableCtx(t), shadowTestOU, f.scan.ID, req, publishBodySum(req))
			require.ErrorIs(t, err, ErrShadowScanPublishDisabled)
			assert.Nil(t, f.published, "nothing is saved")
		})
	}
}

func TestShadowPublishRunnerScan_RefusesWithoutAuditTrail(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.PublishScanResultsFunc = nil // reaching the repository panics
	_, err := f.publish(context.Background(), &models.PublishShadowScanRequest{Complete: true})
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable)
}

func TestShadowPublishRunnerScan_CorrelationFailureIsNotFatal(t *testing.T) {
	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{}, models.ShadowScanOptions{})
	f.repo.ListOrgFindingsFunc = func(context.Context, string) ([]models.ShadowFinding, error) {
		return nil, errors.New("db down")
	}
	_, err := f.publish(auditableCtx(t), &models.PublishShadowScanRequest{Complete: true})
	require.NoError(t, err)
}

func TestToShadowApply_NormalisesGitHubScopes(t *testing.T) {
	out := &sa.Result{Findings: []*sa.Finding{{
		Kind: models.ShadowKindCodeAgent, ExternalID: "x", Scope: "  My-Repo ",
		Signals: []sa.Signal{{Code: "github.d2_agent_import"}},
	}}}
	scan := &models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU}
	now := time.Now().UTC()
	gh := toShadowApply(scan, &models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderGitHub},
		out, now, now, true, slog.New(slog.DiscardHandler))
	require.Len(t, gh.Findings, 1)
	assert.Equal(t, "my-repo", gh.Findings[0].Finding.Scope)

	out.Findings[0].Scope = "ACME/My-Repo"
	withOrg := &models.ShadowConnection{
		ID: uuid.New(), Provider: models.ShadowProviderGitHub, Config: models.ShadowConnectionConfig{Organization: "acme"},
	}
	gh = toShadowApply(scan, withOrg, out, now, now, true, slog.New(slog.DiscardHandler))
	assert.Equal(t, "my-repo", gh.Findings[0].Finding.Scope, "the connection's org prefix is dropped")
	out.Findings[0].Scope = "other/My-Repo"
	gh = toShadowApply(scan, withOrg, out, now, now, true, slog.New(slog.DiscardHandler))
	assert.Equal(t, "other/my-repo", gh.Findings[0].Finding.Scope, "another owner is kept")
}

// Attributes a scan command publishes arrive decoded from JSON; lists and
// objects are stored in the same typed forms the cloud connectors store.
func TestShadowPublishRunnerScan_StoresListAndMapAttributes(t *testing.T) {
	body := `{"complete":true,"scannedRepositories":["a"],"agents":[{
		"externalId":"x","name":"agent","repository":"a",
		"attributes":{
			"reviewedBy":"rules",
			"tools":[{"type":"function","name":"search","schema":{"secret":"` + shadowPromptMark + `"}},{"type":"mcp"}],
			"mcpServers":[{"label":"files","origin":"https://user:pw@mcp.example.com/sse?token=x"}],
			"skills":["triage","summarise"],
			"labels":{"team":"ops","env":"dev"},
			"protocolType":["A2A",3],
			"framework":["not","a","string"]
		},
		"evidence":[{"code":"github.d4_mcp_client_code","source":"agent.py"}]}]}`
	var req models.PublishShadowScanRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))

	f := newPublishFixture(models.ShadowProviderGitHub, models.ShadowConnectionConfig{AllRepositories: true},
		models.ShadowScanOptions{})
	_, err := f.publish(auditableCtx(t), &req)
	require.NoError(t, err)
	require.Len(t, f.published.Apply.Findings, 1)
	attrs := f.published.Apply.Findings[0].Finding.Attributes

	assert.Equal(t, []sa.ToolRef{{Type: "function", Name: "search"}, {Type: "mcp"}}, attrs["tools"],
		"type and name only")
	assert.Equal(t, []sa.MCPServerRef{{Label: "files", Origin: "https://mcp.example.com"}}, attrs["mcpServers"],
		"the origin only")
	assert.Equal(t, []string{"triage", "summarise"}, attrs["skills"])
	assert.Equal(t, map[string]string{"team": "ops", "env": "dev"}, attrs["labels"])
	assert.NotContains(t, attrs, "protocolType", "a list that is not all strings is dropped")
	assert.NotContains(t, attrs, "framework", "a list is dropped where the platforms store a string")
	assert.Equal(t, "rules", attrs["reviewedBy"])

	stored, err := json.Marshal(attrs)
	require.NoError(t, err)
	assert.NotContains(t, string(stored), shadowPromptMark)
	assert.NotContains(t, string(stored), "token=x")
}

func TestShadowPublishAttributeValue_DropsMalformedShapes(t *testing.T) {
	cases := map[string]struct {
		key string
		raw string
	}{
		"a tool that is not an object":     {"tools", `["search"]`},
		"a tool name that is not text":     {"tools", `[{"type":"function","name":7}]`},
		"an MCP server that is not object": {"mcpServers", `[["files"]]`},
		"an MCP origin that is not text":   {"mcpServers", `[{"label":"files","origin":true}]`},
		"a label value that is not text":   {"labels", `{"team":"ops","count":2}`},
		"a list with an object in it":      {"skills", `["triage",{"x":1}]`},
		"a list where a string belongs":    {"framework", `["langgraph"]`},
		"an object where a string belongs": {"model", `{"name":"gpt"}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var v any
			require.NoError(t, json.Unmarshal([]byte(tc.raw), &v))
			_, ok := shadowPublishAttributeValue(tc.key, v)
			assert.False(t, ok)
		})
	}
	v, ok := shadowPublishAttributeValue("toolCount", float64(2))
	assert.True(t, ok, "scalars pass through to the sanitiser")
	assert.InDelta(t, 2.0, v, 0)
}

// newPartsFixture is a pending scan of a GitHub connection of every
// repository whose repository keeps the parts it receives, as the database
// does: a publish is checked against them with
// repositories.ShadowScanPartCheck, and the last part finishes the scan.
func newPartsFixture() *publishFixture {
	f := newPublishFixture(models.ShadowProviderGitHub,
		models.ShadowConnectionConfig{Organization: "acme", AllRepositories: true}, models.ShadowScanOptions{})
	parts := map[int]models.ShadowScanPart{}
	prevPart := func(n int) *models.ShadowScanPart {
		if p, ok := parts[n]; ok {
			return &p
		}
		return nil
	}
	f.repo.GetScanPartFunc = func(_ context.Context, _ string, _ uuid.UUID, n int) (*models.ShadowScanPart, error) {
		if p := prevPart(n); p != nil {
			return p, nil
		}
		return nil, gorm.ErrRecordNotFound
	}
	f.repo.PublishScanResultsFunc = func(_ context.Context, in repositories.ShadowScanPublish) (int, error) {
		f.published = &in
		var prev *models.ShadowScanPart
		if in.Part != nil {
			prev = prevPart(in.Part.Part)
		}
		if repeat, err := repositories.ShadowScanPartCheck(&f.scan, prev, in.Part); err != nil || repeat {
			return 0, err
		}
		if err := repositories.ShadowScanNotPendingError(&f.scan); err != nil {
			return 0, err
		}
		n := len(in.Apply.Findings)
		if in.Part == nil {
			f.scan.Status, f.scan.FindingsCount = in.Status, n
			return n, nil
		}
		p := in.Part
		parts[p.Part] = models.ShadowScanPart{Part: p.Part, BodySHA256: p.BodySHA256, FindingsCount: n}
		total, id := p.Parts, p.ResultsID
		f.scan.PartsTotal, f.scan.ResultsID, f.scan.CoverageSHA256 = &total, &id, p.CoverageSHA256
		f.scan.PartsReceived, f.scan.FindingsCount = len(parts), f.scan.FindingsCount+n
		if len(parts) == p.Parts {
			f.scan.Status = in.Status
		}
		return n, nil
	}
	return f
}

// resultsPart is part n of parts of the run id, with one agent of its own.
func resultsPart(n, parts int, id string) *models.PublishShadowScanRequest {
	return &models.PublishShadowScanRequest{
		Complete: true, ScannedRepositories: []string{"a", "b"},
		FailedRepositories: []models.PublishShadowScanFailedRepository{{Name: "c", Reason: "clone failed"}},
		Agents: []models.PublishShadowScanAgent{
			codeAgent(fmt.Sprintf("acme/a:agent%d.py", n), "a", "github.d1_agent_dependency"),
		},
		Part: &n, Parts: &parts, ResultsID: &id,
	}
}

func shadowIntPtr(n int) *int { return &n }

func TestShadowPublishRunnerScan_PartsFinishOnTheLastPart(t *testing.T) {
	f := newPartsFixture()
	ctx := auditableCtx(t)
	pending := func(resp *models.PublishShadowScanResponse, received int) {
		t.Helper()
		assert.Equal(t, models.ShadowScanPending, resp.Status, "the scan waits for its missing parts")
		assert.Equal(t, shadowIntPtr(received), resp.PartsReceived)
		assert.Equal(t, shadowIntPtr(3), resp.PartsTotal)
		assert.Equal(t, received, resp.FindingsCount, "the agents of the parts received so far")
		assert.Empty(t, f.repo.ApplyCorrelationCalls(), "agents are correlated once the scan finishes")
	}

	// The parts arrive in any order.
	rec := &recordingAuditor{}
	resp, err := f.publish(audit.WithRecorder(ctx, rec), resultsPart(3, 3, "run-1"))
	require.NoError(t, err)
	pending(resp, 1)
	require.NotNil(t, f.published.Part)
	assert.Equal(t, 3, f.published.Part.Part)
	assert.Equal(t, 3, f.published.Part.Parts)
	assert.Equal(t, "run-1", f.published.Part.ResultsID)
	assert.Len(t, f.published.Part.CoverageSHA256, sha256.Size)
	decoded, err := json.Marshal(resultsPart(3, 3, "run-1"))
	require.NoError(t, err)
	decodedSum := sha256.Sum256(decoded)
	assert.Equal(t, decodedSum[:], f.published.Part.BodySHA256, "a part's hash is of its decoded results")
	assert.Nil(t, f.published.BodySHA256, "a part's hash is kept with the part, not the scan")
	assert.True(t, f.published.Apply.Complete, "the repository marks agents gone when the last part is in")
	assert.Equal(t, []string{"c"}, f.published.Apply.UnfinishedScopes)
	require.Len(t, rec.events, 2, "each part is recorded fail-closed")
	assert.EqualValues(t, 3, rec.events[0].Details["part"])
	assert.EqualValues(t, 3, rec.events[0].Details["parts"])

	resp, err = f.publish(ctx, resultsPart(1, 3, "run-1"))
	require.NoError(t, err)
	pending(resp, 2)

	resp, err = f.publish(ctx, resultsPart(2, 3, "run-1"))
	require.NoError(t, err)
	assert.Equal(t, &models.PublishShadowScanResponse{
		ScanID: f.scan.ID.String(), Status: models.ShadowScanPartial, FindingsCount: 3,
		PartsReceived: shadowIntPtr(3), PartsTotal: shadowIntPtr(3),
	}, resp, "the last part finishes the scan")
	assert.Len(t, f.repo.ApplyCorrelationCalls(), 1)

	// A repeat of a part, once the scan has finished, gets its state.
	saves := len(f.repo.PublishScanResultsCalls())
	resp, err = f.publish(ctx, resultsPart(1, 3, "run-1"))
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPartial, resp.Status)
	assert.Len(t, f.repo.PublishScanResultsCalls(), saves, "a repeat saves nothing")
}

func TestShadowPublishRunnerScan_PartRepeats(t *testing.T) {
	for name, send := range map[string]func(*publishFixture, context.Context, *models.PublishShadowScanRequest) (
		*models.PublishShadowScanResponse, error){
		"publish": (*publishFixture).publish,
		"upload":  (*publishFixture).upload,
	} {
		t.Run(name, func(t *testing.T) {
			f := newPartsFixture()
			_, err := send(f, auditableCtx(t), resultsPart(1, 2, "run-1"))
			require.NoError(t, err)
			saves := len(f.repo.PublishScanResultsCalls())

			rec := &recordingAuditor{}
			resp, err := send(f, audit.WithRecorder(context.Background(), rec), resultsPart(1, 2, "run-1"))
			require.NoError(t, err, "the same part again gets the scan's state")
			assert.Equal(t, models.ShadowScanPending, resp.Status)
			assert.Equal(t, shadowIntPtr(1), resp.PartsReceived)
			assert.Len(t, f.repo.PublishScanResultsCalls(), saves, "a repeat saves nothing")
			assert.Empty(t, rec.events, "and records nothing")

			other := resultsPart(1, 2, "run-1")
			other.Agents[0].Name = "renamed"
			_, err = send(f, auditableCtx(t), other)
			require.ErrorIs(t, err, utils.ErrShadowScanPartConflict)
			assert.Equal(t, "Part 1 of this scan was already uploaded with different results.", err.Error())
			assert.Len(t, f.repo.PublishScanResultsCalls(), saves)
		})
	}
}

func TestShadowPublishRunnerScan_PartMismatches(t *testing.T) {
	cases := map[string]struct {
		req  func() *models.PublishShadowScanRequest
		want string
	}{
		"another run": {
			func() *models.PublishShadowScanRequest { return resultsPart(2, 2, "run-2") },
			"These results are from another run of this scan",
		},
		"another number of parts": {
			func() *models.PublishShadowScanRequest { return resultsPart(2, 3, "run-1") },
			"These results say a different number of parts",
		},
		"other repositories": {func() *models.PublishShadowScanRequest {
			r := resultsPart(2, 2, "run-1")
			r.ScannedRepositories = []string{"a"}
			return r
		}, "These results list different repositories"},
		"another complete": {func() *models.PublishShadowScanRequest {
			r := resultsPart(2, 2, "run-1")
			r.Complete = false
			return r
		}, "These results list different repositories"},
		"results in one body": {func() *models.PublishShadowScanRequest {
			r := resultsPart(2, 2, "run-1")
			r.Part, r.Parts, r.ResultsID = nil, nil, nil
			return r
		}, "These results are from another run of this scan"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newPartsFixture()
			_, err := f.publish(auditableCtx(t), resultsPart(1, 2, "run-1"))
			require.NoError(t, err)
			saves := len(f.repo.PublishScanResultsCalls())
			_, err = f.publish(auditableCtx(t), tc.req())
			require.ErrorIs(t, err, utils.ErrShadowScanPartMismatch)
			assert.Contains(t, err.Error(), tc.want)
			assert.Len(t, f.repo.PublishScanResultsCalls(), saves, "nothing is saved")
			assert.Equal(t, models.ShadowScanPending, f.scan.Status)
		})
	}

	// The same coverage in another order, with other names' case, matches.
	f := newPartsFixture()
	_, err := f.publish(auditableCtx(t), resultsPart(1, 2, "run-1"))
	require.NoError(t, err)
	second := resultsPart(2, 2, "run-1")
	second.ScannedRepositories = []string{"B", "acme/a"}
	resp, err := f.publish(auditableCtx(t), second)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPartial, resp.Status)
}

func TestShadowPublishRunnerScan_PartToAnEndedScan(t *testing.T) {
	f := newPartsFixture()
	f.scan.Status = models.ShadowScanFailed
	f.scan.Results = []models.ShadowScanConnectionResult{{Message: models.ShadowScanCancelledMessage}}
	f.repo.PublishScanResultsFunc = nil
	_, err := f.publish(auditableCtx(t), resultsPart(1, 2, "run-1"))
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending, "a cancelled scan takes no part")

	// A new part to a scan finished with its results in one body.
	f = newPartsFixture()
	f.scan.Status = models.ShadowScanSucceeded
	f.repo.PublishScanResultsFunc = nil
	_, err = f.publish(auditableCtx(t), resultsPart(1, 2, "run-1"))
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
}

func TestShadowPublishRunnerScan_RefusesInvalidPartFields(t *testing.T) {
	cases := map[string]func(*models.PublishShadowScanRequest){
		"part alone":       func(r *models.PublishShadowScanRequest) { r.Parts, r.ResultsID = nil, nil },
		"no resultsId":     func(r *models.PublishShadowScanRequest) { r.ResultsID = nil },
		"no parts":         func(r *models.PublishShadowScanRequest) { r.Parts = nil },
		"part 0":           func(r *models.PublishShadowScanRequest) { r.Part = shadowIntPtr(0) },
		"part past parts":  func(r *models.PublishShadowScanRequest) { r.Part = shadowIntPtr(3) },
		"9 parts":          func(r *models.PublishShadowScanRequest) { r.Parts = shadowIntPtr(9) },
		"0 parts":          func(r *models.PublishShadowScanRequest) { r.Part, r.Parts = shadowIntPtr(0), shadowIntPtr(0) },
		"empty resultsId":  func(r *models.PublishShadowScanRequest) { id := ""; r.ResultsID = &id },
		"resultsId of 65":  func(r *models.PublishShadowScanRequest) { id := strings.Repeat("a", 65); r.ResultsID = &id },
		"resultsId with /": func(r *models.PublishShadowScanRequest) { id := "run/1"; r.ResultsID = &id },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newPartsFixture()
			f.repo.PublishScanResultsFunc = nil
			req := resultsPart(2, 2, "run-1")
			change(req)
			_, err := f.publish(auditableCtx(t), req)
			require.ErrorIs(t, err, utils.ErrInvalidInput)
			assert.NotNil(t, utils.IsValidationError(err), "the message is plain, for the user")
		})
	}
	f := newPartsFixture()
	req := resultsPart(8, 8, strings.Repeat("A-z_9", 12)+"abcd")
	_, err := f.publish(auditableCtx(t), req)
	require.NoError(t, err, "part 8 of 8, with a resultsId of 64")
}

// Results in one body are saved as before: no part, and only a scan
// command's publish keeps its hash.
func TestShadowPublishRunnerScan_ResultsInOneBodyHaveNoPart(t *testing.T) {
	req := &models.PublishShadowScanRequest{Complete: true, ScannedRepositories: []string{"a"}}
	f := newPartsFixture()
	resp, err := f.upload(auditableCtx(t), req)
	require.NoError(t, err)
	assert.Nil(t, f.published.Part)
	assert.Nil(t, f.published.BodySHA256, "a console upload keeps no hash")
	assert.Nil(t, resp.PartsReceived)
	assert.Nil(t, resp.PartsTotal)
	assert.Equal(t, models.ShadowScanSucceeded, resp.Status)

	f = newPartsFixture()
	_, err = f.publish(auditableCtx(t), req)
	require.NoError(t, err)
	assert.Nil(t, f.published.Part)
	assert.Equal(t, publishBodySum(req), f.published.BodySHA256)
}

// The same part file sent by the scan command (Python's json.dumps, with
// ", " and ": " between values) and uploaded again from the console
// (compact JSON, keys in another order) is a repeat: a part's hash is of its
// decoded results, not of the bytes sent.
func TestShadowPublishRunnerScan_PartRepeatWhateverItsFormatting(t *testing.T) {
	agent := `{"externalId": "acme/a:agent.py", "name": "agent", "repository": "a", ` +
		`"attributes": {"reviewedBy": "rules", "framework": "langgraph"}, ` +
		`"evidence": [{"code": "github.d1_agent_dependency", "source": "requirements.txt", "observed": {"n": 1}}]}`
	pretty := `{"complete": true, "scannedRepositories": ["a", "b"], "failedRepositories": [], ` +
		`"agents": [` + agent + `], "part": 1, "parts": 2, "resultsId": "run-1"}`
	compact := `{"resultsId":"run-1","part":1,"parts":2,"agents":[{"name":"agent","externalId":"acme/a:agent.py",` +
		`"repository":"a","evidence":[{"source":"requirements.txt","code":"github.d1_agent_dependency",` +
		`"observed":{"n":1}}],"attributes":{"framework":"langgraph","reviewedBy":"rules"}}],` +
		`"failedRepositories":[],"scannedRepositories":["a","b"],"complete":true}`
	changed := strings.Replace(compact, `"name":"agent"`, `"name":"renamed"`, 1)
	decode := func(body string) (*models.PublishShadowScanRequest, []byte) {
		req, sum, err := DecodeShadowScanPublish(strings.NewReader(body))
		require.NoError(t, err)
		return req, sum[:]
	}

	f := newPartsFixture()
	req, sum := decode(pretty)
	_, err := newPublishSvc(f.repo).PublishRunnerScan(jwtassertion.ContextWithJWT(auditableCtx(t), f.token),
		shadowTestOU, f.scan.ID, req, sum)
	require.NoError(t, err)
	saves := len(f.repo.PublishScanResultsCalls())

	req, _ = decode(compact)
	resp, err := f.upload(auditableCtx(t), req)
	require.NoError(t, err, "the same part from the console is a repeat")
	assert.Equal(t, models.ShadowScanPending, resp.Status)
	assert.Equal(t, shadowIntPtr(1), resp.PartsReceived)
	assert.Len(t, f.repo.PublishScanResultsCalls(), saves, "a repeat saves nothing")

	req, _ = decode(changed)
	_, err = f.upload(auditableCtx(t), req)
	require.ErrorIs(t, err, utils.ErrShadowScanPartConflict, "a changed agent is another part")
	assert.Len(t, f.repo.PublishScanResultsCalls(), saves)
}
