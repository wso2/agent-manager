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
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// shadowScansPerHourInTest sets the hourly scan limit for one test.
func shadowScansPerHourInTest(t *testing.T, n int) {
	t.Helper()
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsScansPerHour
	cfg.ShadowAgentsScansPerHour = n
	t.Cleanup(func() { cfg.ShadowAgentsScansPerHour = prev })
}

// newScanCountSvc is a service whose clock is *now, with one platform
// connection in every organization. It records the organization of each
// scan it creates; a non-nil *refuse is the repository's error instead.
func newScanCountSvc(now *time.Time, created *[]string, refuse *error) (*shadowAgentService, uuid.UUID) {
	conn := models.ShadowConnection{ID: uuid.New(), Provider: models.ShadowProviderFoundry}
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{conn}, nil
		},
		CreateScanFunc: func(_ context.Context, s *models.ShadowScan) error {
			if *refuse != nil {
				return *refuse
			}
			*created = append(*created, s.OUID)
			return nil
		},
	}
	svc := NewShadowAgentService(repo, ShadowConnectors{}, fakeAgentLookup{}, shadowTestKey,
		discardLogger()).(*shadowAgentService)
	svc.now = func() time.Time { return *now }
	return svc, conn.ID
}

// Scan now starts at most SHADOW_AGENTS_SCANS_PER_HOUR scans an hour for an
// organization; one more is refused before the scan is created, with when
// to try again.
func TestShadowScanCount_LimitsScans(t *testing.T) {
	shadowScansPerHourInTest(t, 3)
	now := time.Date(2026, 12, 8, 10, 0, 30, 0, time.UTC)
	var created []string
	var refuse error
	svc, connID := newScanCountSvc(&now, &created, &refuse)
	ctx := auditableCtx(t)

	_, err := svc.CreateScan(ctx, shadowTestOU, []uuid.UUID{uuid.New()})
	require.ErrorIs(t, err, utils.ErrInvalidInput, "an invalid request does not count")
	for i := 0; i < 2; i++ {
		_, err := svc.CreateScan(ctx, shadowTestOU, nil)
		require.NoError(t, err, "scan %d", i+1)
	}
	refuse = utils.ErrShadowScanInProgress
	for i := 0; i < 5; i++ {
		_, err = svc.CreateScan(ctx, shadowTestOU, []uuid.UUID{connID})
		require.ErrorIs(t, err, utils.ErrShadowScanInProgress, "a scan refused as one is running does not count")
	}
	refuse = errors.New("the database is down")
	_, err = svc.CreateScan(ctx, shadowTestOU, nil)
	require.ErrorContains(t, err, "the database is down", "a scan that fails to be created does not count")
	refuse = nil
	_, err = svc.CreateScan(ctx, shadowTestOU, nil)
	require.NoError(t, err, "scan 3")

	_, err = svc.CreateScan(ctx, shadowTestOU, nil)
	require.ErrorIs(t, err, utils.ErrShadowScanLimit)
	assert.Equal(t, "This organization started 3 scans in the last hour, the most it can. "+
		"Try again after 11:01 UTC.", err.Error(), "the time is rounded up to the minute")
	var limit *utils.ShadowLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, time.Hour, limit.RetryAfter, "until the hour is over")
	assert.Equal(t, []string{shadowTestOU, shadowTestOU, shadowTestOU}, created, "the refused scan is not created")

	_, err = svc.CreateScan(ctx, "another-org", nil)
	require.NoError(t, err, "each organization has its own count")

	now = now.Add(20 * time.Minute)
	_, err = svc.CreateScan(ctx, shadowTestOU, nil)
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, 40*time.Minute, limit.RetryAfter, "what is left of the hour")

	now = now.Add(40 * time.Minute)
	_, err = svc.CreateScan(ctx, shadowTestOU, nil)
	require.NoError(t, err, "a new hour starts the count again")
}

// An organization starts 10 scans an hour by default.
func TestShadowScanCount_TenAnHourByDefault(t *testing.T) {
	require.Equal(t, 10, config.GetConfig().ShadowAgentsScansPerHour)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	var created []string
	var refuse error
	svc, _ := newScanCountSvc(&now, &created, &refuse)
	for i := 0; i < 10; i++ {
		_, err := svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
		require.NoError(t, err, "scan %d", i+1)
	}
	_, err := svc.CreateScan(auditableCtx(t), shadowTestOU, nil)
	require.ErrorIs(t, err, utils.ErrShadowScanLimit)
	assert.Len(t, created, 10)
}
