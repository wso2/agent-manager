// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func pendingCard(source models.A2AAgentCardSource) models.A2AAgentCard {
	return models.A2AAgentCard{
		ID:              uuid.New(),
		OUID:            "org-1",
		ProjectName:     "checkout",
		AgentName:       "trip-planner",
		EnvironmentName: "dev",
		Source:          source,
		Status:          models.A2AAgentCardStatusPending,
		UpdatedAt:       time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC),
	}
}

type cardReconcilerHarness struct {
	svc      *a2aCardReconcilerService
	repo     *repomocks.A2AAgentCardRepositoryMock
	fetcher  *fakeA2ACardFetcher
	ocClient *clientmocks.OpenChoreoClientMock
	proxies  *repomocks.A2AProxyRepositoryMock
	gateways *repomocks.GatewayRepositoryMock
}

// newCardReconcilerHarness wires a reconciler whose fetch succeeds with validTestCard and whose environment's
// ingress gateway serves at vhost (empty: no gateway is mapped).
func newCardReconcilerHarness(vhost string) *cardReconcilerHarness {
	repo := &repomocks.A2AAgentCardRepositoryMock{
		MarkFetchedFunc: func(context.Context, models.A2AAgentCard, json.RawMessage, string, string, string) error { return nil },
		MarkAttemptFailedFunc: func(context.Context, models.A2AAgentCard, string, string, time.Time) error {
			return nil
		},
		MarkFailedFunc: func(context.Context, models.A2AAgentCard, string, string) error { return nil },
	}
	fetcher := &fakeA2ACardFetcher{
		FetchFunc: func(context.Context, string, bool) (json.RawMessage, error) {
			return json.RawMessage(validTestCard), nil
		},
	}
	oc := &clientmocks.OpenChoreoClientMock{
		GetReleaseBindingRolloutFunc: func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
			return client.ReleaseBindingRollout{ReleaseName: "trip-planner-r1", Serving: true, Deployed: true}, nil
		},
	}
	proxies := &repomocks.A2AProxyRepositoryMock{
		GetByEnvUUIDFunc: func(context.Context, string, string, string, uuid.UUID) (*models.A2AProxy, error) {
			return nil, repositories.ErrA2AProxyNotFound
		},
	}
	gateways := &repomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(repositories.GatewayFilterOptions) ([]*models.Gateway, error) {
			if vhost == "" {
				return nil, nil
			}
			return []*models.Gateway{{UUID: uuid.New(), Vhost: vhost}}, nil
		},
	}
	return &cardReconcilerHarness{
		repo: repo, fetcher: fetcher, ocClient: oc, proxies: proxies, gateways: gateways,
		svc: NewA2ACardReconcilerService(repo, proxies, gateways, fetcher, oc, testLogger()).(*a2aCardReconcilerService),
	}
}

func TestPlatformCardFetchedThroughGateway(t *testing.T) {
	h := newCardReconcilerHarness("http://dev-org.gw.example/")
	row := pendingCard(models.A2AAgentCardSourcePlatform)

	h.svc.fetchOne(context.Background(), row)

	require.Len(t, h.fetcher.calls, 1)
	assert.Equal(t, "http://dev-org.gw.example/trip-planner/.well-known/agent-card.json", h.fetcher.calls[0].URL)
	assert.False(t, h.fetcher.calls[0].Guarded, "platform URLs are platform-derived")

	marked := h.repo.MarkFetchedCalls()
	require.Len(t, marked, 1)
	assert.Equal(t, row, marked[0].Read)
	assert.JSONEq(t, validTestCard, string(marked[0].Card))
	wantHash, err := a2aCardHash(json.RawMessage(validTestCard))
	require.NoError(t, err)
	assert.Equal(t, wantHash, marked[0].CardHash)
	assert.Equal(t, h.fetcher.calls[0].URL, marked[0].FetchedURL)
	assert.Equal(t, "trip-planner-r1", marked[0].ReleaseName, "the drift check compares against it")
}

type testOrgMarkKey struct{}

// setTestBackgroundOrgContext installs a hook that records on the context the org it was asked for.
func setTestBackgroundOrgContext(t *testing.T) {
	t.Helper()
	SetBackgroundOrgContext(func(ctx context.Context, ouID string) context.Context {
		return context.WithValue(ctx, testOrgMarkKey{}, ouID)
	})
	t.Cleanup(func() { SetBackgroundOrgContext(nil) })
}

func TestCardReconcilerNamesTheCardsOrgToTheDeployment(t *testing.T) {
	setTestBackgroundOrgContext(t)
	h := newCardReconcilerHarness("http://dev-org.gw.example/")

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	calls := h.ocClient.GetReleaseBindingRolloutCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, "org-1", calls[0].Ctx.Value(testOrgMarkKey{}), "the rollout lookup runs in the card's org context")
	require.Len(t, h.repo.MarkFetchedCalls(), 1)
}

func TestCardReconcilerChecksReplacementInTheCardsOrgContext(t *testing.T) {
	setTestBackgroundOrgContext(t)
	h := newCardReconcilerHarness("")
	h.ocClient.GetReleaseBindingRolloutFunc = nil // external rows never ask OpenChoreo
	agentUUID := uuid.New()
	h.ocClient.GetComponentFunc = func(context.Context, string, string, string) (*models.AgentResponse, error) {
		return &models.AgentResponse{UUID: agentUUID.String()}, nil
	}
	row := pendingCard(models.A2AAgentCardSourceExternal)
	row.SourceURL = "https://agent.example/.well-known/agent-card.json"
	row.AgentUUID = &agentUUID

	h.svc.fetchOne(context.Background(), row)

	calls := h.ocClient.GetComponentCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, "org-1", calls[0].Ctx.Value(testOrgMarkKey{}))
}

func TestCardReconcilerKeepsItsContextWhenTheHookReturnsNil(t *testing.T) {
	SetBackgroundOrgContext(func(context.Context, string) context.Context { return nil })
	t.Cleanup(func() { SetBackgroundOrgContext(nil) })
	h := newCardReconcilerHarness("http://dev-org.gw.example/")

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	calls := h.ocClient.GetReleaseBindingRolloutCalls()
	require.Len(t, calls, 1)
	assert.NotNil(t, calls[0].Ctx)
	require.Len(t, h.repo.MarkFetchedCalls(), 1)
}

// Without a hook, the open-source default, the reconciler's calls name no org, as before.
func TestCardReconcilerLeavesTheContextAloneWithoutAHook(t *testing.T) {
	h := newCardReconcilerHarness("http://dev-org.gw.example/")

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	calls := h.ocClient.GetReleaseBindingRolloutCalls()
	require.Len(t, calls, 1)
	_, named := orgctx.GetResolvedOrg(calls[0].Ctx)
	assert.False(t, named)
}

// Mid-rollout the old pods still answer, so a fetch then would store the old release's card.
func TestCardReconcilerWaitsForTheRolloutToFinish(t *testing.T) {
	h := newCardReconcilerHarness("http://dev-org.gw.example/trip-planner/")
	h.ocClient.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
		return client.ReleaseBindingRollout{ReleaseName: "trip-planner-r2", Deployed: true}, nil
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	assert.Empty(t, h.fetcher.calls)
	assert.Empty(t, h.repo.MarkFetchedCalls())
	failed := h.repo.MarkAttemptFailedCalls()
	require.Len(t, failed, 1)
	assert.Contains(t, failed[0].LastErr, "rolling out")
}

func TestCardReconcilerFetchesAnExternalCardGuarded(t *testing.T) {
	h := newCardReconcilerHarness("")
	h.ocClient.GetReleaseBindingRolloutFunc = nil // external rows never ask OpenChoreo
	row := pendingCard(models.A2AAgentCardSourceExternal)
	row.SourceURL = "https://agent.example/.well-known/agent-card.json"

	h.svc.fetchOne(context.Background(), row)

	require.Len(t, h.fetcher.calls, 1)
	assert.Equal(t, row.SourceURL, h.fetcher.calls[0].URL)
	assert.True(t, h.fetcher.calls[0].Guarded)
	assert.Nil(t, h.fetcher.calls[0].Header)
	require.Len(t, h.repo.MarkFetchedCalls(), 1)
}

func TestCardReconcilerRetriesWhenNoEndpointIsReady(t *testing.T) {
	h := newCardReconcilerHarness("")
	before := time.Now()

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	assert.Empty(t, h.fetcher.calls)
	retries := h.repo.MarkAttemptFailedCalls()
	require.Len(t, retries, 1)
	assert.WithinDuration(t, before.Add(5*time.Second), retries[0].NextAttemptAt, time.Second)
}

func TestCardReconcilerSkipsTheReplacementCheckOnAFailedAttempt(t *testing.T) {
	h := newCardReconcilerHarness("")
	row := pendingCard(models.A2AAgentCardSourcePlatform)
	agentUUID := uuid.New()
	row.AgentUUID = &agentUUID
	h.ocClient.GetComponentFunc = func(context.Context, string, string, string) (*models.AgentResponse, error) {
		return &models.AgentResponse{UUID: agentUUID.String()}, nil
	}

	h.svc.fetchOne(context.Background(), row)

	assert.Len(t, h.repo.MarkAttemptFailedCalls(), 1)
	assert.Empty(t, h.ocClient.GetComponentCalls())
}

func TestCardReconcilerDropsAReplacedAgentsUndeployedCardAsReplaced(t *testing.T) {
	h := newCardReconcilerHarness("http://dev-org.gw.example/trip-planner/")
	h.ocClient.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
		return client.ReleaseBindingRollout{}, nil
	}
	h.ocClient.GetComponentFunc = func(context.Context, string, string, string) (*models.AgentResponse, error) {
		return nil, utils.ErrNotFound
	}
	h.repo.DeleteIfUnchangedFunc = func(context.Context, models.A2AAgentCard) error { return nil }
	var logs strings.Builder
	h.svc.logger = slog.New(slog.NewTextHandler(&logs, nil))
	row := pendingCard(models.A2AAgentCardSourcePlatform)
	agentUUID := uuid.New()
	row.AgentUUID = &agentUUID

	h.svc.fetchOne(context.Background(), row)

	assert.Len(t, h.repo.DeleteIfUnchangedCalls(), 1)
	assert.Contains(t, logs.String(), "deleted or replaced")
	assert.NotContains(t, logs.String(), "not deployed in this environment")
}

func TestCardReconcilerBacksOffExponentially(t *testing.T) {
	assert.Equal(t, 5*time.Second, a2aCardRetryIn(0))
	assert.Equal(t, 10*time.Second, a2aCardRetryIn(1))
	assert.Equal(t, 20*time.Second, a2aCardRetryIn(2))
	assert.Equal(t, 40*time.Second, a2aCardRetryIn(3))
	assert.Equal(t, time.Minute, a2aCardRetryIn(4))
	assert.Equal(t, time.Minute, a2aCardRetryIn(13))
	assert.Equal(t, time.Minute, a2aCardRetryIn(1000), "no overflow")
}

func TestCardReconcilerGivesUpPastTheBudget(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
		return nil, newA2APublicError("agent card request returned HTTP 503", nil)
	}
	row := pendingCard(models.A2AAgentCardSourcePlatform)
	row.AttemptCount = a2aCardAttemptBudget - 1

	h.svc.fetchOne(context.Background(), row)

	failed := h.repo.MarkFailedCalls()
	require.Len(t, failed, 1)
	assert.Contains(t, failed[0].LastErr, "503")
	assert.Empty(t, h.repo.MarkAttemptFailedCalls())
}

func TestCardReconcilerPlatformFailuresNameTheURL(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
		return nil, newA2APublicError("agent card request returned HTTP 404", nil)
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	retries := h.repo.MarkAttemptFailedCalls()
	require.Len(t, retries, 1)
	assert.Contains(t, retries[0].LastErr, "http://gw.example/a/trip-planner/.well-known/agent-card.json")
}

func TestCardReconcilerTreatsSupersededAsBenign(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.repo.MarkFetchedFunc = func(context.Context, models.A2AAgentCard, json.RawMessage, string, string, string) error {
		return repositories.ErrA2AAgentCardSuperseded
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	assert.Empty(t, h.repo.MarkAttemptFailedCalls(), "a superseded outcome is not a failure")
	assert.Empty(t, h.repo.MarkFailedCalls())
}

func TestCardReconcilerRunOnceDrainsTheDueBatch(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.repo.ClaimDueFunc = func(_ context.Context, _ time.Time, limit int) ([]models.A2AAgentCard, error) {
		assert.Equal(t, a2aCardBatch, limit)
		return []models.A2AAgentCard{pendingCard(models.A2AAgentCardSourcePlatform), pendingCard(models.A2AAgentCardSourcePlatform)}, nil
	}

	h.svc.RunOnce(context.Background())

	assert.Len(t, h.repo.MarkFetchedCalls(), 2)
}

func TestA2ACardHashIgnoresKeyOrderAndWhitespace(t *testing.T) {
	a, err := a2aCardHash(json.RawMessage(`{"name":"n","skills":[],"n":12345678901234567890}`))
	require.NoError(t, err)
	b, err := a2aCardHash(json.RawMessage("{ \"n\": 12345678901234567890,\n \"skills\": [], \"name\": \"n\" }"))
	require.NoError(t, err)
	c, err := a2aCardHash(json.RawMessage(`{"name":"m","skills":[],"n":12345678901234567890}`))
	require.NoError(t, err)

	assert.Equal(t, a, b)
	assert.NotEqual(t, a, c)
	assert.Len(t, a, 64)
}

// A card the store rejects (e.g. JSONB refusing \u0000) must charge an attempt, not loop pending.
func TestCardReconcilerChargesAnAttemptWhenTheCardCannotBeStored(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.repo.MarkFetchedFunc = func(context.Context, models.A2AAgentCard, json.RawMessage, string, string, string) error {
		return errors.New("ERROR: unsupported Unicode escape sequence (SQLSTATE 22P05)")
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	retries := h.repo.MarkAttemptFailedCalls()
	require.Len(t, retries, 1)
	assert.Equal(t, a2aCardInternalError, retries[0].LastErr)
}

func TestCardReconcilerFailsTheRowWhenTheLastCardCannotBeStored(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.repo.MarkFetchedFunc = func(context.Context, models.A2AAgentCard, json.RawMessage, string, string, string) error {
		return errors.New("SQLSTATE 22003")
	}
	row := pendingCard(models.A2AAgentCardSourcePlatform)
	row.AttemptCount = a2aCardAttemptBudget - 1

	h.svc.fetchOne(context.Background(), row)

	require.Len(t, h.repo.MarkFailedCalls(), 1)
}

func TestCardReconcilerReportsAnUnstorableCard(t *testing.T) {
	tests := []struct {
		name string
		code string
	}{
		{name: "unsupported unicode escape", code: "22P05"},
		{name: "invalid byte sequence", code: "22021"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newCardReconcilerHarness("http://gw.example/a")
			h.repo.MarkFetchedFunc = func(context.Context, models.A2AAgentCard, json.RawMessage, string, string, string) error {
				return fmt.Errorf("wrap: %w", &pgconn.PgError{Code: tt.code, Message: "unsupported Unicode escape sequence"})
			}

			h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

			retries := h.repo.MarkAttemptFailedCalls()
			require.Len(t, retries, 1)
			assert.Equal(t, a2aCardUnstorableError, retries[0].LastErr)
			assert.NotContains(t, retries[0].LastErr, "SQLSTATE")
		})
	}
}

func TestCardReconcilerStoresAValidUTF8LastError(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
		return nil, newA2APublicError("agent card request returned HTTP 502 \xff\x00 from upstream", nil)
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	retries := h.repo.MarkAttemptFailedCalls()
	require.Len(t, retries, 1)
	assert.True(t, utf8.ValidString(retries[0].LastErr))
	assert.NotContains(t, retries[0].LastErr, "\x00")
	assert.Contains(t, retries[0].LastErr, "HTTP 502")
}

func TestCardReconcilerCapsTheLastErrorLength(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
		return nil, newA2APublicError(strings.Repeat("é", 10*a2aLastErrorMaxRunes), nil)
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	retries := h.repo.MarkAttemptFailedCalls()
	require.Len(t, retries, 1)
	assert.LessOrEqual(t, utf8.RuneCountInString(retries[0].LastErr), a2aLastErrorMaxRunes)
	assert.True(t, utf8.ValidString(retries[0].LastErr))
}

// If recording the error itself fails, a fixed message must still charge the attempt.
func TestCardReconcilerFallsBackWhenTheErrorCannotBeRecorded(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
		return nil, errors.New("HTTP 503")
	}
	h.repo.MarkAttemptFailedFunc = func(_ context.Context, _ models.A2AAgentCard, lastErr, _ string, _ time.Time) error {
		if lastErr == a2aCardUnrecordableError {
			return nil
		}
		return errors.New("SQLSTATE 22021")
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	retries := h.repo.MarkAttemptFailedCalls()
	require.Len(t, retries, 2)
	assert.Equal(t, a2aCardUnrecordableError, retries[1].LastErr)
}

func TestCardReconcilerDoesNotRetryTheRecordWhenSuperseded(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
		return nil, errors.New("HTTP 503")
	}
	h.repo.MarkAttemptFailedFunc = func(context.Context, models.A2AAgentCard, string, string, time.Time) error {
		return repositories.ErrA2AAgentCardSuperseded
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	assert.Len(t, h.repo.MarkAttemptFailedCalls(), 1)
}

// rolloutBlocksUntilCancelled makes every OpenChoreo rollout read hang like an unresponsive server.
func rolloutBlocksUntilCancelled(h *cardReconcilerHarness) {
	h.ocClient.GetReleaseBindingRolloutFunc = func(ctx context.Context, _, _, _ string) (client.ReleaseBindingRollout, error) {
		<-ctx.Done()
		return client.ReleaseBindingRollout{}, ctx.Err()
	}
}

// runWithin fails the test if fn outlives limit.
func runWithin(t *testing.T, limit time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
		require.FailNow(t, "did not return in time", "limit %s", limit)
	}
}

func TestCardReconcilerBoundsEachAttempt(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	rolloutBlocksUntilCancelled(h)
	h.svc.attemptTimeout = 20 * time.Millisecond

	runWithin(t, 2*time.Second, func() {
		h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))
	})

	require.Len(t, h.repo.MarkAttemptFailedCalls(), 1, "a timed-out attempt is still charged")
}

// Rows still running when the claim lease ends could be re-claimed and fetched twice.
func TestCardReconcilerStopsTheBatchBeforeTheLeaseEnds(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	rolloutBlocksUntilCancelled(h)
	h.svc.batchBudget = 20 * time.Millisecond
	h.repo.ClaimDueFunc = func(context.Context, time.Time, int) ([]models.A2AAgentCard, error) {
		rows := make([]models.A2AAgentCard, a2aWorkerConcurrency+2)
		for i := range rows {
			rows[i] = pendingCard(models.A2AAgentCardSourcePlatform)
		}
		return rows, nil
	}

	runWithin(t, 2*time.Second, func() { h.svc.RunOnce(context.Background()) })

	assert.Len(t, h.ocClient.GetReleaseBindingRolloutCalls(), a2aWorkerConcurrency,
		"rows left at the deadline wait for their lease to lapse")
	assert.Len(t, h.repo.MarkAttemptFailedCalls(), a2aWorkerConcurrency, "only the cut-off rows are charged")
}

// One slow origin must not hold up the rest of the batch.
func TestCardReconcilerFetchesRowsConcurrently(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	started := make(chan struct{}, a2aWorkerConcurrency)
	release := make(chan struct{})
	h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
		started <- struct{}{}
		<-release
		return json.RawMessage(validTestCard), nil
	}
	h.repo.ClaimDueFunc = func(context.Context, time.Time, int) ([]models.A2AAgentCard, error) {
		rows := make([]models.A2AAgentCard, a2aWorkerConcurrency)
		for i := range rows {
			rows[i] = pendingCard(models.A2AAgentCardSourcePlatform)
		}
		return rows, nil
	}

	done := make(chan struct{})
	go func() { h.svc.RunOnce(context.Background()); close(done) }()
	for range a2aWorkerConcurrency {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "rows were not fetched concurrently")
		}
	}
	close(release)
	<-done

	assert.Len(t, h.repo.MarkFetchedCalls(), a2aWorkerConcurrency)
}

func TestCardReconcilerBatchFitsInsideTheClaimLease(t *testing.T) {
	assert.Less(t, a2aCardBatchBudget, repositories.A2AAgentCardClaimLease)
}

// The drift scan compares the attempted release, so every failure path must report it.
func TestCardReconcilerRecordsTheReleaseItTried(t *testing.T) {
	t.Run("a failed fetch", func(t *testing.T) {
		h := newCardReconcilerHarness("http://gw.example/a")
		h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
			return nil, errors.New("agent card request returned HTTP 503")
		}
		h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))
		retries := h.repo.MarkAttemptFailedCalls()
		require.Len(t, retries, 1)
		assert.Equal(t, "trip-planner-r1", retries[0].ReleaseName)
	})
	// A release that never served was not really tried, so the drift scan must still retry it once it serves.
	t.Run("a rollout still in progress", func(t *testing.T) {
		h := newCardReconcilerHarness("http://gw.example/a")
		h.ocClient.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
			return client.ReleaseBindingRollout{ReleaseName: "trip-planner-r2", Deployed: true}, nil
		}
		row := pendingCard(models.A2AAgentCardSourcePlatform)
		row.AttemptCount = a2aCardAttemptBudget - 1
		h.svc.fetchOne(context.Background(), row)
		failed := h.repo.MarkFailedCalls()
		require.Len(t, failed, 1)
		assert.Empty(t, failed[0].ReleaseName)
	})
	t.Run("the last attempt", func(t *testing.T) {
		h := newCardReconcilerHarness("http://gw.example/a")
		h.fetcher.FetchFunc = func(context.Context, string, bool) (json.RawMessage, error) {
			return nil, errors.New("agent card request returned HTTP 503")
		}
		row := pendingCard(models.A2AAgentCardSourcePlatform)
		row.AttemptCount = a2aCardAttemptBudget - 1
		h.svc.fetchOne(context.Background(), row)
		failed := h.repo.MarkFailedCalls()
		require.Len(t, failed, 1)
		assert.Equal(t, "trip-planner-r1", failed[0].ReleaseName)
	})
	t.Run("an unreadable rollout", func(t *testing.T) {
		h := newCardReconcilerHarness("http://gw.example/a")
		h.ocClient.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
			return client.ReleaseBindingRollout{}, assert.AnError
		}
		h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))
		retries := h.repo.MarkAttemptFailedCalls()
		require.Len(t, retries, 1)
		assert.Empty(t, retries[0].ReleaseName)
	})
}

// An undeployed agent's platform row goes away, as undeploy itself removes it.
func TestCardReconcilerDropsTheRowOfAnUndeployedAgent(t *testing.T) {
	for name, rollout := range map[string]client.ReleaseBindingRollout{
		"never deployed": {},
		"undeployed":     {ReleaseName: "trip-planner-r1"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCardReconcilerHarness("http://gw.example/a")
			h.ocClient.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
				return rollout, nil
			}
			h.repo.DeleteIfUnchangedFunc = func(context.Context, models.A2AAgentCard) error { return nil }
			row := pendingCard(models.A2AAgentCardSourcePlatform)

			h.svc.fetchOne(context.Background(), row)

			dropped := h.repo.DeleteIfUnchangedCalls()
			require.Len(t, dropped, 1)
			assert.Equal(t, row, dropped[0].Read)
			assert.Empty(t, h.fetcher.calls)
			assert.Empty(t, h.repo.MarkAttemptFailedCalls())
			assert.Empty(t, h.repo.MarkFailedCalls())
		})
	}
}

// A row re-queued meanwhile belongs to a newer deploy or refresh.
func TestCardReconcilerKeepsAnUndeployedRowReenqueuedMeanwhile(t *testing.T) {
	h := newCardReconcilerHarness("http://gw.example/a")
	h.ocClient.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
		return client.ReleaseBindingRollout{}, nil
	}
	h.repo.DeleteIfUnchangedFunc = func(context.Context, models.A2AAgentCard) error {
		return repositories.ErrA2AAgentCardSuperseded
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourcePlatform))

	assert.Empty(t, h.repo.MarkAttemptFailedCalls())
	assert.Empty(t, h.repo.MarkFailedCalls())
}

// Only the gateway's copy of a proxied card advertises gateway URLs.
func TestCardReconcilerFetchesAProxiedCardThroughTheGateway(t *testing.T) {
	h := newCardReconcilerHarness("")
	h.ocClient.GetReleaseBindingRolloutFunc = nil // external rows never ask OpenChoreo
	var lookedUp uuid.UUID
	h.proxies.GetByEnvUUIDFunc = func(_ context.Context, _, _, _ string, envUUID uuid.UUID) (*models.A2AProxy, error) {
		lookedUp = envUUID
		return &models.A2AProxy{}, nil
	}
	var asked repositories.GatewayFilterOptions
	h.gateways.ListWithFiltersFunc = func(opts repositories.GatewayFilterOptions) ([]*models.Gateway, error) {
		asked = opts
		return []*models.Gateway{{UUID: uuid.New(), Vhost: "https://gw.example/"}}, nil
	}
	row := pendingCard(models.A2AAgentCardSourceExternal)
	row.EnvironmentUUID = uuid.New()
	row.SourceURL = "https://agent.example/.well-known/agent-card.json"

	h.svc.fetchOne(context.Background(), row)

	require.Len(t, h.fetcher.calls, 1)
	assert.Equal(t, fakeFetchCall{URL: "https://gw.example/trip-planner/.well-known/agent-card.json", Guarded: false},
		h.fetcher.calls[0], "a platform-derived URL, loopback in local setups")
	assert.Equal(t, row.EnvironmentUUID, lookedUp)
	require.NotNil(t, asked.EnvironmentID)
	assert.Equal(t, row.EnvironmentUUID.String(), *asked.EnvironmentID)
	assert.Equal(t, models.IngressGatewayRoles, asked.FunctionalityTypeIn)
	require.Len(t, h.repo.MarkFetchedCalls(), 1)
}

// The fetched card path sits under the context the published Agent is served at.
func TestCardReconcilerGatewayCardURLFollowsTheAgentContext(t *testing.T) {
	for _, vhost := range []string{"gw.example", "https://gw.example", "https://gw.example/"} {
		t.Run(vhost, func(t *testing.T) {
			h := newCardReconcilerHarness("")
			h.proxies.GetByEnvUUIDFunc = func(context.Context, string, string, string, uuid.UUID) (*models.A2AProxy, error) {
				return &models.A2AProxy{}, nil
			}
			h.gateways.ListWithFiltersFunc = func(repositories.GatewayFilterOptions) ([]*models.Gateway, error) {
				return []*models.Gateway{{UUID: uuid.New(), Vhost: vhost}}, nil
			}

			h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourceExternal))

			require.Len(t, h.fetcher.calls, 1)
			assert.Equal(t, "https://gw.example/trip-planner/.well-known/agent-card.json", h.fetcher.calls[0].URL)
		})
	}
}

func TestCardReconcilerRetriesWhenTheProxyLookupFails(t *testing.T) {
	h := newCardReconcilerHarness("")
	h.proxies.GetByEnvUUIDFunc = func(context.Context, string, string, string, uuid.UUID) (*models.A2AProxy, error) {
		return nil, assert.AnError
	}
	row := pendingCard(models.A2AAgentCardSourceExternal)
	row.SourceURL = "https://agent.example/.well-known/agent-card.json"

	h.svc.fetchOne(context.Background(), row)

	assert.Empty(t, h.fetcher.calls, "a failed lookup must not fall back to the origin")
	require.Len(t, h.repo.MarkAttemptFailedCalls(), 1)
}

func TestCardReconcilerRetriesUntilTheIngressGatewayIsMapped(t *testing.T) {
	h := newCardReconcilerHarness("")
	h.proxies.GetByEnvUUIDFunc = func(context.Context, string, string, string, uuid.UUID) (*models.A2AProxy, error) {
		return &models.A2AProxy{}, nil
	}
	h.gateways.ListWithFiltersFunc = func(repositories.GatewayFilterOptions) ([]*models.Gateway, error) {
		return []*models.Gateway{}, nil
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourceExternal))

	failed := h.repo.MarkAttemptFailedCalls()
	require.Len(t, failed, 1)
	assert.Contains(t, failed[0].LastErr, "no ingress gateway")
}

func TestCardReconcilerHidesInternalErrorsFromLastError(t *testing.T) {
	h := newCardReconcilerHarness("")
	h.proxies.GetByEnvUUIDFunc = func(context.Context, string, string, string, uuid.UUID) (*models.A2AProxy, error) {
		return nil, errors.New("failed to connect to `user=ams database=amdb`: SQLSTATE 28P01")
	}

	h.svc.fetchOne(context.Background(), pendingCard(models.A2AAgentCardSourceExternal))

	retries := h.repo.MarkAttemptFailedCalls()
	require.Len(t, retries, 1)
	assert.Equal(t, a2aCardInternalError, retries[0].LastErr)
}

// A card whose agent was deleted, or replaced by a same-named one, is dropped once its fetch would have decided the card; a card with no
// recorded component UUID is fetched as before.
func TestCardReconcilerDropsTheCardOfAReplacedAgent(t *testing.T) {
	recorded := uuid.New()
	cases := map[string]struct {
		agentUUID *uuid.UUID
		component func() (*models.AgentResponse, error)
		dropped   bool
	}{
		"replaced": {&recorded, func() (*models.AgentResponse, error) {
			return &models.AgentResponse{UUID: uuid.NewString()}, nil
		}, true},
		"deleted": {&recorded, func() (*models.AgentResponse, error) { return nil, utils.ErrNotFound }, true},
		"same agent": {&recorded, func() (*models.AgentResponse, error) {
			return &models.AgentResponse{UUID: recorded.String()}, nil
		}, false},
		"no recorded UUID": {nil, func() (*models.AgentResponse, error) {
			return &models.AgentResponse{UUID: uuid.NewString()}, nil
		}, false},
		"lookup failed": {&recorded, func() (*models.AgentResponse, error) { return nil, assert.AnError }, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newCardReconcilerHarness("http://dev-org.gw.example/trip-planner/")
			h.ocClient.GetComponentFunc = func(context.Context, string, string, string) (*models.AgentResponse, error) {
				return tc.component()
			}
			h.repo.DeleteIfUnchangedFunc = func(context.Context, models.A2AAgentCard) error { return nil }
			row := pendingCard(models.A2AAgentCardSourcePlatform)
			row.AgentUUID = tc.agentUUID

			h.svc.fetchOne(context.Background(), row)

			if tc.dropped {
				assert.Len(t, h.repo.DeleteIfUnchangedCalls(), 1)
				assert.Empty(t, h.repo.MarkFetchedCalls(), "nothing is fetched for a replaced agent")
				return
			}
			assert.Empty(t, h.repo.DeleteIfUnchangedCalls())
			assert.Len(t, h.repo.MarkFetchedCalls(), 1)
		})
	}
}
