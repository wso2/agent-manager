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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// draftTestConnector records the connection it was asked to test.
type draftTestConnector struct {
	provider string
	tested   []sa.Connection
}

func (c *draftTestConnector) Provider() string { return c.provider }
func (c *draftTestConnector) Scan(context.Context, sa.Connection) *sa.Result {
	return &sa.Result{}
}

func (c *draftTestConnector) Test(_ context.Context, conn sa.Connection) models.ShadowConnectionTestInfo {
	c.tested = append(c.tested, conn)
	return models.ShadowConnectionTestInfo{OK: true, Checks: []models.ShadowConnectionCheck{
		{Name: "GET /v1/agents", Outcome: models.ShadowCallOK, Unlocks: []string{sa.SigOpenAIAgentObject}},
	}}
}

// draftSvc is a service whose repository only reads (a nil func of the mock
// panics, so nothing is created, updated or saved), with a recording connector.
func draftSvc(repo *repomocks.ShadowAgentRepositoryMock) (*shadowAgentService, *draftTestConnector) {
	conn := &draftTestConnector{provider: models.ShadowProviderOpenAI}
	svc := NewShadowAgentService(repo, ShadowConnectors{models.ShadowProviderOpenAI: conn},
		fakeAgentLookup{}, shadowTestKey, discardLogger()).(*shadowAgentService)
	return svc, conn
}

func TestShadowTestConnectionDraft_New(t *testing.T) {
	t.Run("tests the form's values and stores nothing", func(t *testing.T) {
		svc, conn := draftSvc(&repomocks.ShadowAgentRepositoryMock{})
		res, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, nil, openAIInput())
		require.NoError(t, err)
		assert.True(t, res.OK)
		require.Len(t, res.Checks, 1)
		require.Len(t, conn.tested, 1)
		got := conn.tested[0]
		assert.Equal(t, uuid.Nil, got.ID, "not saved")
		assert.Equal(t, shadowTestOU, got.OUID)
		assert.Equal(t, "OpenAI prod", got.Name)
		assert.Equal(t, shadowProjectKey, got.Secret.ScopedKeys["proj_a"])
		assert.Equal(t, "https://api.openai.com/v1", got.Config.Endpoints[sa.EPOpenAIAPI], "the official endpoint")
	})

	invalid := map[string]ShadowConnectionInput{
		"missing credential": {Provider: models.ShadowProviderOpenAI, Settings: map[string]any{}},
		"unknown platform":   {Provider: "acme", Settings: map[string]any{}},
		"unknown setting": {Provider: models.ShadowProviderOpenAI, Settings: func() map[string]any {
			s := openAISettings()
			s["externalId"] = "x"
			return s
		}()},
		"removeSecrets without a saved connection": {
			Provider: models.ShadowProviderOpenAI, Settings: openAISettings(), RemoveSecrets: []string{"sessionToken"},
		},
		"GitHub has no credential":                   {Provider: models.ShadowProviderGitHub, Settings: map[string]any{"organization": "acme"}},
		"Bring your own inventory has no credential": {Provider: models.ShadowProviderCustom, Settings: map[string]any{}},
		"name longer than saving allows": {
			Name: strings.Repeat("n", maxShadowNameLength+1), Provider: models.ShadowProviderOpenAI, Settings: openAISettings(),
		},
		"plain http endpoint": {
			Provider: models.ShadowProviderOpenAI, Settings: openAISettings(),
			Endpoints: map[string]string{sa.EPOpenAIAPI: "http://api.openai.com/v1"},
		},
		"endpoint with a query": {
			Provider: models.ShadowProviderOpenAI, Settings: openAISettings(),
			Endpoints: map[string]string{sa.EPOpenAIAPI: "https://api.openai.com/v1?key=1"},
		},
	}
	for name, in := range invalid {
		t.Run(name, func(t *testing.T) {
			svc, conn := draftSvc(&repomocks.ShadowAgentRepositoryMock{})
			_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, nil, in)
			require.ErrorIs(t, err, utils.ErrInvalidInput)
			assert.Empty(t, conn.tested, "nothing is called")
		})
	}
}

// savedDraftConnection is a saved OpenAI connection whose repository only
// reads: an update would be a save.
func savedDraftConnection(t *testing.T) (*repomocks.ShadowAgentRepositoryMock, *models.ShadowConnection) {
	t.Helper()
	c := models.ShadowConnection{
		ID: uuid.New(), Name: "OpenAI prod", Provider: models.ShadowProviderOpenAI,
		Config: models.ShadowConnectionConfig{
			Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI), ScopedKeyIDs: []string{"proj_a"},
		},
	}
	repo, stored := storedShadowConnection(t, c, models.ShadowConnectionSecret{
		ScopedKeys: map[string]string{"proj_a": shadowProjectKey},
	})
	repo.UpdateConnectionFunc = nil
	return repo, stored
}

func TestShadowTestConnectionDraft_Saved(t *testing.T) {
	saved := savedDraftConnection

	t.Run("an empty secret uses the stored one, and nothing is saved", func(t *testing.T) {
		repo, stored := saved(t)
		svc, conn := draftSvc(repo)
		id := stored.ID
		res, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, ShadowConnectionInput{
			Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": "", "proj_b": "sk-proj-BBBBBBBBBBBBBBBB"}},
		})
		require.NoError(t, err)
		assert.True(t, res.OK)
		require.Len(t, conn.tested, 1)
		got := conn.tested[0]
		assert.Equal(t, stored.ID, got.ID)
		assert.Equal(t, "OpenAI prod", got.Name, "the saved name when none is given")
		assert.Equal(t, map[string]string{"proj_a": shadowProjectKey, "proj_b": "sk-proj-BBBBBBBBBBBBBBBB"}, got.Secret.ScopedKeys)
		assert.Empty(t, repo.SaveConnectionTestCalls(), "the test result is not saved")
	})

	t.Run("after an endpoint host change the stored credential is not sent", func(t *testing.T) {
		repo, stored := saved(t)
		svc, conn := draftSvc(repo)
		id := stored.ID
		_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, ShadowConnectionInput{
			Endpoints: map[string]string{sa.EPOpenAIAPI: "https://proxy.example.com/v1"},
			Settings:  map[string]any{"scopedKeys": map[string]any{"proj_a": ""}},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), "the endpoint host changed, so enter the credential again")
		assert.Empty(t, conn.tested)
	})

	t.Run("after an endpoint host change a new credential is tested", func(t *testing.T) {
		repo, stored := saved(t)
		svc, conn := draftSvc(repo)
		id := stored.ID
		_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, ShadowConnectionInput{
			Endpoints: map[string]string{sa.EPOpenAIAPI: "https://proxy.example.com/v1"},
			Settings:  map[string]any{"scopedKeys": map[string]any{"proj_a": "sk-proj-NEWNEWNEWNEWNEWN"}},
		})
		require.NoError(t, err)
		require.Len(t, conn.tested, 1)
		assert.Equal(t, map[string]string{"proj_a": "sk-proj-NEWNEWNEWNEWNEWN"}, conn.tested[0].Secret.ScopedKeys)
		assert.Equal(t, "https://proxy.example.com/v1", conn.tested[0].Config.Endpoints[sa.EPOpenAIAPI])
	})

	t.Run("the platform cannot change", func(t *testing.T) {
		repo, stored := saved(t)
		svc, conn := draftSvc(repo)
		id := stored.ID
		_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, ShadowConnectionInput{
			Provider: models.ShadowProviderAnthropic, Settings: map[string]any{},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Empty(t, conn.tested)
	})

	t.Run("a connection is looked up in the caller's organization only", func(t *testing.T) {
		repo := &repomocks.ShadowAgentRepositoryMock{
			GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
				return nil, gorm.ErrRecordNotFound
			},
		}
		svc, conn := draftSvc(repo)
		id := uuid.New()
		_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, openAIInput())
		require.ErrorIs(t, err, utils.ErrShadowConnectionNotFound)
		assert.Empty(t, conn.tested)
		calls := repo.GetConnectionCalls()
		require.Len(t, calls, 1)
		assert.Equal(t, shadowTestOU, calls[0].OuID)
		assert.Equal(t, id, calls[0].ID)
	})

	t.Run("a name longer than saving allows is refused", func(t *testing.T) {
		repo, stored := saved(t)
		svc, conn := draftSvc(repo)
		id := stored.ID
		_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, ShadowConnectionInput{
			Name: strings.Repeat("n", maxShadowNameLength+1), Settings: map[string]any{},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Contains(t, err.Error(), "name must be at most")
		assert.Empty(t, conn.tested)
	})

	t.Run("removeSecrets removes a stored secret for the test only", func(t *testing.T) {
		repo, stored := storedShadowConnection(t, models.ShadowConnection{
			ID: uuid.New(), Name: "AWS", Provider: models.ShadowProviderBedrock,
			Config: models.ShadowConnectionConfig{
				Endpoints: sa.DefaultEndpoints(models.ShadowProviderBedrock), Regions: []string{"us-east-1"},
				AccessKeyID: "AKIAIOSFODNN7EXAMPLE",
			},
		}, models.ShadowConnectionSecret{
			SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", SessionToken: "stored-session-token",
		})
		repo.UpdateConnectionFunc = nil
		bedrock := &draftTestConnector{provider: models.ShadowProviderBedrock}
		svc := NewShadowAgentService(repo, ShadowConnectors{models.ShadowProviderBedrock: bedrock},
			fakeAgentLookup{}, shadowTestKey, discardLogger()).(*shadowAgentService)
		id := stored.ID
		_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, ShadowConnectionInput{
			Settings:      map[string]any{"regions": []any{"us-east-1"}, "accessKeyId": "AKIAIOSFODNN7EXAMPLE"},
			RemoveSecrets: []string{"sessionToken"},
		})
		require.NoError(t, err)
		require.Len(t, bedrock.tested, 1)
		assert.Empty(t, bedrock.tested[0].Secret.SessionToken, "removed for the test")
		assert.Equal(t, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", bedrock.tested[0].Secret.SecretAccessKey, "kept")
		assert.Empty(t, repo.SaveConnectionTestCalls(), "nothing is saved")
	})

	t.Run("a plain http endpoint is refused before the stored credential is sent", func(t *testing.T) {
		repo, stored := saved(t)
		svc, conn := draftSvc(repo)
		id := stored.ID
		_, err := svc.TestConnectionDraft(context.Background(), shadowTestOU, &id, ShadowConnectionInput{
			Endpoints: map[string]string{sa.EPOpenAIAPI: "http://api.openai.com/v1"},
			Settings:  map[string]any{"scopedKeys": map[string]any{"proj_a": "sk-proj-NEWNEWNEWNEWNEWN"}},
		})
		require.ErrorIs(t, err, utils.ErrInvalidInput)
		assert.Empty(t, conn.tested)
	})
}

// TestShadowTestConnectionDraft_SharesTheSourceTestLimit: testing a form
// shares the limit of testing a saved connection, or it would get around it.
// With a saved connection it counts for that source and the organization; a
// new connection has no source yet, so it counts for the organization only.
func TestShadowTestConnectionDraft_SharesTheSourceTestLimit(t *testing.T) {
	ctx := context.Background()
	edit := ShadowConnectionInput{Settings: map[string]any{"scopedKeys": map[string]any{"proj_a": ""}}}

	t.Run("a saved connection: its own count, shared with testing it saved", func(t *testing.T) {
		repo, stored := savedDraftConnection(t)
		repo.SaveConnectionTestFunc = func(context.Context, string, uuid.UUID, time.Time, models.ShadowConnectionTestInfo) error {
			return nil
		}
		svc, conn := draftSvc(repo)
		id := stored.ID
		for i := 0; i < sourceTestsPerConnection-1; i++ {
			_, err := svc.TestConnectionDraft(ctx, shadowTestOU, &id, edit)
			require.NoError(t, err)
		}
		_, err := svc.TestConnection(ctx, shadowTestOU, id)
		require.NoError(t, err)
		_, err = svc.TestConnectionDraft(ctx, shadowTestOU, &id, edit)
		require.ErrorIs(t, err, utils.ErrShadowSourceTestLimit)
		_, err = svc.TestConnection(ctx, shadowTestOU, id)
		require.ErrorIs(t, err, utils.ErrShadowSourceTestLimit)
		assert.Len(t, conn.tested, sourceTestsPerConnection, "the platform is not called once refused")
		// The organization has tests left for a new connection.
		_, err = svc.TestConnectionDraft(ctx, shadowTestOU, nil, openAIInput())
		require.NoError(t, err)
	})

	t.Run("a new connection: the organization's count only", func(t *testing.T) {
		svc, conn := draftSvc(&repomocks.ShadowAgentRepositoryMock{})
		// More than one source's share: a new connection has no source count.
		for i := 0; i < sourceTestsPerOrg; i++ {
			_, err := svc.TestConnectionDraft(ctx, shadowTestOU, nil, openAIInput())
			require.NoError(t, err)
		}
		_, err := svc.TestConnectionDraft(ctx, shadowTestOU, nil, openAIInput())
		require.ErrorIs(t, err, utils.ErrShadowSourceTestLimit)
		assert.Len(t, conn.tested, sourceTestsPerOrg)
		_, err = svc.TestConnectionDraft(ctx, "another-org", nil, openAIInput())
		require.NoError(t, err, "another organization has its own count")
	})

	t.Run("new connections use up the organization's count for saved ones", func(t *testing.T) {
		repo, stored := savedDraftConnection(t)
		svc, conn := draftSvc(repo)
		id := stored.ID
		for i := 0; i < sourceTestsPerOrg; i++ {
			_, err := svc.TestConnectionDraft(ctx, shadowTestOU, nil, openAIInput())
			require.NoError(t, err)
		}
		_, err := svc.TestConnectionDraft(ctx, shadowTestOU, &id, edit)
		require.ErrorIs(t, err, utils.ErrShadowSourceTestLimit)
		assert.Len(t, conn.tested, sourceTestsPerOrg)
	})

	t.Run("a refused or unknown connection's test counts nothing", func(t *testing.T) {
		repo := &repomocks.ShadowAgentRepositoryMock{
			GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
				return nil, gorm.ErrRecordNotFound
			},
		}
		svc, conn := draftSvc(repo)
		missing := ShadowConnectionInput{Provider: models.ShadowProviderOpenAI, Settings: map[string]any{}}
		for i := 0; i < sourceTestsPerOrg; i++ {
			_, err := svc.TestConnectionDraft(ctx, shadowTestOU, nil, missing)
			require.ErrorIs(t, err, utils.ErrInvalidInput)
			id := uuid.New()
			_, err = svc.TestConnectionDraft(ctx, shadowTestOU, &id, edit)
			require.ErrorIs(t, err, utils.ErrShadowConnectionNotFound)
		}
		_, err := svc.TestConnectionDraft(ctx, shadowTestOU, nil, openAIInput())
		require.NoError(t, err)
		assert.Len(t, conn.tested, 1)
	})
}

// blockingTestConnector holds each test until release is closed, and
// panics while panicNext is set.
type blockingTestConnector struct {
	draftTestConnector
	mu        sync.Mutex
	started   chan struct{}
	release   chan struct{}
	panicNext bool
}

func (c *blockingTestConnector) Test(ctx context.Context, conn sa.Connection) models.ShadowConnectionTestInfo {
	if c.panicNext {
		panic("the test failed")
	}
	c.started <- struct{}{}
	<-c.release
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.draftTestConnector.Test(ctx, conn)
}

// At most maxShadowSourceTestsInFlight source tests run at once, from both
// test routes: another is refused at once and counts nothing. A slot is
// given back however a test ends, a panic included.
func TestShadowSourceTests_SlotsLimitTestsInFlight(t *testing.T) {
	ctx := context.Background()
	repo, stored := savedDraftConnection(t)
	repo.SaveConnectionTestFunc = func(context.Context, string, uuid.UUID, time.Time, models.ShadowConnectionTestInfo) error {
		return nil
	}
	conn := &blockingTestConnector{
		draftTestConnector: draftTestConnector{provider: models.ShadowProviderOpenAI},
		started:            make(chan struct{}), release: make(chan struct{}),
	}
	svc := NewShadowAgentService(repo, ShadowConnectors{models.ShadowProviderOpenAI: conn},
		fakeAgentLookup{}, shadowTestKey, discardLogger()).(*shadowAgentService)
	assert.Equal(t, maxShadowSourceTestsInFlight, cap(svc.testSlots))
	assert.Equal(t, svc.testSlots, NewShadowAgentService(repo, nil, nil, nil, discardLogger()).(*shadowAgentService).testSlots,
		"every service of the process shares the slots")
	svc.testSlots = make(chan struct{}, 2)
	id := stored.ID

	done := make(chan error, 2)
	go func() {
		_, err := svc.TestConnection(ctx, shadowTestOU, id)
		done <- err
	}()
	go func() {
		_, err := svc.TestConnectionDraft(ctx, shadowTestOU, nil, openAIInput())
		done <- err
	}()
	<-conn.started
	<-conn.started

	_, err := svc.TestConnection(ctx, shadowTestOU, id)
	require.ErrorIs(t, err, utils.ErrShadowSourceTestBusy)
	_, err = svc.TestConnectionDraft(ctx, shadowTestOU, &id, ShadowConnectionInput{})
	require.ErrorIs(t, err, utils.ErrShadowSourceTestBusy)

	close(conn.release)
	require.NoError(t, <-done)
	require.NoError(t, <-done)
	assert.Empty(t, svc.testSlots, "both slots were given back")

	// The busy answers counted nothing: the source has its tests left.
	for i := 0; i < sourceTestsPerConnection-1; i++ {
		go func() { <-conn.started }()
		_, err := svc.TestConnection(ctx, shadowTestOU, id)
		require.NoError(t, err)
	}

	conn.panicNext = true
	assert.Panics(t, func() { _, _ = svc.TestConnectionDraft(ctx, shadowTestOU, nil, openAIInput()) })
	assert.Empty(t, svc.testSlots, "a test that panics gives its slot back")
}
