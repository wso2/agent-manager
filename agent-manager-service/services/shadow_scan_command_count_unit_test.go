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
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestScanCommandCount_LimitsEachConnection(t *testing.T) {
	var c scanCommandCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	a, b := uuid.New(), uuid.New()
	for i := 0; i < scanCommandsPerConnection; i++ {
		require.NoError(t, c.take(shadowTestOU, a, now))
	}
	require.ErrorIs(t, c.take(shadowTestOU, a, now), utils.ErrShadowScanCommandLimit)
	require.NoError(t, c.take(shadowTestOU, b, now), "another connection has its own count")
}

func TestScanCommandCount_LimitsTheOrganization(t *testing.T) {
	var c scanCommandCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i := 0; i < scanCommandsPerOrg; i++ {
		require.NoError(t, c.take(shadowTestOU, uuid.New(), now))
	}
	require.ErrorIs(t, c.take(shadowTestOU, uuid.New(), now), utils.ErrShadowScanCommandLimit,
		"a new connection ID does not get past the organization's count")
	require.NoError(t, c.take("another-org", uuid.New(), now), "another organization has its own count")
}

func TestScanCommandCount_StartsAgainAfterAMinute(t *testing.T) {
	var c scanCommandCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	id := uuid.New()
	for i := 0; i < scanCommandsPerConnection; i++ {
		require.NoError(t, c.take(shadowTestOU, id, now))
	}
	require.ErrorIs(t, c.take(shadowTestOU, id, now.Add(59*time.Second)), utils.ErrShadowScanCommandLimit)
	require.NoError(t, c.take(shadowTestOU, id, now.Add(time.Minute)))
}

// A refused scan command issues no token and creates no scan.
func TestShadowCreateRunnerScan_RefusesTooManyScanCommands(t *testing.T) {
	conn := models.ShadowConnection{ID: uuid.New(), OUID: shadowTestOU, Name: "GitHub", Provider: models.ShadowProviderGitHub}
	repo := shadowRepoWith(conn)
	var created atomic.Int32
	repo.CreatePendingScanFunc = func(_ context.Context, _ *models.ShadowScan) error {
		created.Add(1)
		return nil
	}
	// The issuer's func is nil, so a token request panics.
	svc := newRunnerShadowSvc(repo, shadowRunner(&stubScanTokenIssuer{}))
	ctx := audit.WithRecorder(context.Background(), &recordingAuditor{})
	for i := 0; i < scanCommandsPerConnection; i++ {
		_, err := svc.CreateRunnerScan(ctx, shadowTestOU, conn.ID, models.ShadowScanOptions{})
		require.NoError(t, err)
	}
	_, err := svc.CreateRunnerScan(ctx, shadowTestOU, conn.ID, models.ShadowScanOptions{DirectUpload: true})
	require.ErrorIs(t, err, utils.ErrShadowScanCommandLimit)
	assert.Equal(t, int32(scanCommandsPerConnection), created.Load())
}

func TestSourceTestCount_LimitsEachConnection(t *testing.T) {
	var c sourceTestCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	a, b := uuid.New(), uuid.New()
	for i := 0; i < sourceTestsPerConnection; i++ {
		require.NoError(t, c.take(shadowTestOU, a, now))
	}
	require.ErrorIs(t, c.take(shadowTestOU, a, now), utils.ErrShadowSourceTestLimit)
	require.NoError(t, c.take(shadowTestOU, b, now), "another connection has its own count")
}

func TestSourceTestCount_LimitsTheOrganization(t *testing.T) {
	var c sourceTestCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i := 0; i < sourceTestsPerOrg; i++ {
		require.NoError(t, c.take(shadowTestOU, uuid.New(), now))
	}
	require.ErrorIs(t, c.take(shadowTestOU, uuid.New(), now), utils.ErrShadowSourceTestLimit,
		"a new connection ID does not get past the organization's count")
	require.NoError(t, c.take("another-org", uuid.New(), now), "another organization has its own count")
}

func TestSourceTestCount_StartsAgainAfterAMinute(t *testing.T) {
	var c sourceTestCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	id := uuid.New()
	for i := 0; i < sourceTestsPerConnection; i++ {
		require.NoError(t, c.take(shadowTestOU, id, now))
	}
	require.ErrorIs(t, c.take(shadowTestOU, id, now.Add(59*time.Second)), utils.ErrShadowSourceTestLimit)
	require.NoError(t, c.take(shadowTestOU, id, now.Add(time.Minute)))
}

// A refused test does not use up the organization's count.
func TestSourceTestCount_RefusedCountsNothing(t *testing.T) {
	var c sourceTestCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	a := uuid.New()
	for i := 0; i < sourceTestsPerConnection; i++ {
		require.NoError(t, c.take(shadowTestOU, a, now))
	}
	for i := 0; i < 10; i++ {
		require.ErrorIs(t, c.take(shadowTestOU, a, now), utils.ErrShadowSourceTestLimit)
	}
	for i := sourceTestsPerConnection; i < sourceTestsPerOrg; i++ {
		require.NoError(t, c.take(shadowTestOU, uuid.New(), now))
	}
	require.ErrorIs(t, c.take(shadowTestOU, uuid.New(), now), utils.ErrShadowSourceTestLimit)
}

// countingTestConnector counts the platform tests it runs.
type countingTestConnector struct {
	fakeShadowConnector
	tests atomic.Int32
}

func (f *countingTestConnector) Test(ctx context.Context, conn sa.Connection) models.ShadowConnectionTestInfo {
	f.tests.Add(1)
	return f.fakeShadowConnector.Test(ctx, conn)
}

// newTestLimitSvc serves conn, and not found for any other ID, with a
// connector that counts its tests.
func newTestLimitSvc(t *testing.T, conn models.ShadowConnection) (*shadowAgentService, *countingTestConnector) {
	t.Helper()
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(_ context.Context, ouID string, id uuid.UUID) (*models.ShadowConnection, error) {
			if ouID != conn.OUID || id != conn.ID {
				return nil, gorm.ErrRecordNotFound
			}
			c := conn
			return &c, nil
		},
		SaveConnectionTestFunc: func(context.Context, string, uuid.UUID, time.Time, models.ShadowConnectionTestInfo) error {
			return nil
		},
	}
	connector := &countingTestConnector{fakeShadowConnector: fakeShadowConnector{provider: models.ShadowProviderOpenAI}}
	svc := NewShadowAgentService(repo, ShadowConnectors{models.ShadowProviderOpenAI: connector},
		fakeAgentLookup{}, shadowTestKey, discardLogger()).(*shadowAgentService)
	return svc, connector
}

// Past the limit a test is refused before the platform is called, and an
// unknown connection is not found and counts nothing.
func TestShadowTestConnection_RefusesTooManyTests(t *testing.T) {
	conn := shadowTestConnection(t, "OpenAI prod")
	svc, connector := newTestLimitSvc(t, conn)
	for i := 0; i < sourceTestsPerOrg+5; i++ {
		_, err := svc.TestConnection(context.Background(), shadowTestOU, uuid.New())
		require.ErrorIs(t, err, utils.ErrShadowConnectionNotFound)
	}
	for i := 0; i < sourceTestsPerConnection; i++ {
		_, err := svc.TestConnection(context.Background(), shadowTestOU, conn.ID)
		require.NoError(t, err)
	}
	_, err := svc.TestConnection(context.Background(), shadowTestOU, conn.ID)
	require.ErrorIs(t, err, utils.ErrShadowSourceTestLimit)
	assert.False(t, errors.Is(err, utils.ErrShadowScanCommandLimit))
	assert.Equal(t, int32(sourceTestsPerConnection), connector.tests.Load())
}

// Tests and scan commands are counted apart: one does not use up the other.
func TestShadowTestConnection_CountedApartFromScanCommands(t *testing.T) {
	conn := shadowTestConnection(t, "OpenAI prod")

	svc, connector := newTestLimitSvc(t, conn)
	for i := 0; i < scanCommandsPerConnection; i++ {
		require.NoError(t, svc.commands.take(shadowTestOU, conn.ID, svc.now()))
	}
	_, err := svc.TestConnection(context.Background(), shadowTestOU, conn.ID)
	require.NoError(t, err, "used up scan commands leave the tests")
	assert.Equal(t, int32(1), connector.tests.Load())

	svc, _ = newTestLimitSvc(t, conn)
	for i := 0; i < sourceTestsPerConnection; i++ {
		_, err = svc.TestConnection(context.Background(), shadowTestOU, conn.ID)
		require.NoError(t, err)
	}
	require.NoError(t, svc.commands.take(shadowTestOU, conn.ID, svc.now()), "used up tests leave the scan commands")
}
