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
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// shadowUploadLimitsInTest sets the hourly upload limits for one test.
func shadowUploadLimitsInTest(t *testing.T, inventory, results int) {
	t.Helper()
	cfg := config.GetConfig()
	prevInventory, prevResults := cfg.ShadowAgentsInventoryUploadsPerHour, cfg.ShadowAgentsResultUploadsPerHour
	cfg.ShadowAgentsInventoryUploadsPerHour, cfg.ShadowAgentsResultUploadsPerHour = inventory, results
	t.Cleanup(func() {
		cfg.ShadowAgentsInventoryUploadsPerHour, cfg.ShadowAgentsResultUploadsPerHour = prevInventory, prevResults
	})
}

// newUploadCountSvc is a service whose clock is *now. The counts never reach
// the repository: calling it would panic.
func newUploadCountSvc(now *time.Time) *shadowAgentService {
	svc := NewShadowAgentService(&repomocks.ShadowAgentRepositoryMock{}, ShadowConnectors{}, fakeAgentLookup{},
		shadowTestKey, discardLogger()).(*shadowAgentService)
	svc.now = func() time.Time { return *now }
	return svc
}

func TestShadowUploadCount_LimitsInventoryUploads(t *testing.T) {
	shadowUploadLimitsInTest(t, 10, 30)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	svc := newUploadCountSvc(&now)
	for i := 0; i < 10; i++ {
		require.NoError(t, svc.CountInventoryUpload(shadowTestOU), "upload %d", i+1)
	}
	err := svc.CountInventoryUpload(shadowTestOU)
	require.ErrorIs(t, err, utils.ErrShadowInventoryUploadLimit)
	assert.False(t, errors.Is(err, utils.ErrShadowResultUploadLimit))
	assert.Equal(t, "This organization uploaded 10 inventory files in the last hour, the most it can. "+
		"Try again after 11:00 UTC.", err.Error())
	var limit *utils.ShadowLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, time.Hour, limit.RetryAfter, "until the hour is over")
	require.NoError(t, svc.CountResultUpload(shadowTestOU), "inventory uploads leave the results uploads")
}

// A console upload, a publish and a part all count as one results upload.
func TestShadowUploadCount_LimitsResultUploads(t *testing.T) {
	shadowUploadLimitsInTest(t, 10, 30)
	now := time.Date(2026, 12, 8, 10, 0, 30, 0, time.UTC)
	svc := newUploadCountSvc(&now)
	for i := 0; i < 30; i++ {
		require.NoError(t, svc.CountResultUpload(shadowTestOU), "upload %d", i+1)
	}
	err := svc.CountResultUpload(shadowTestOU)
	require.ErrorIs(t, err, utils.ErrShadowResultUploadLimit)
	assert.Equal(t, "This organization uploaded 30 scan results in the last hour, the most it can. "+
		"Try again after 11:01 UTC.", err.Error(), "the time is rounded up to the minute")
	var limit *utils.ShadowLimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, time.Hour, limit.RetryAfter)
	now = now.Add(20 * time.Minute)
	require.ErrorAs(t, svc.CountResultUpload(shadowTestOU), &limit)
	assert.Equal(t, 40*time.Minute, limit.RetryAfter, "what is left of the hour")
	require.NoError(t, svc.CountInventoryUpload(shadowTestOU), "results uploads leave the inventory uploads")
}

func TestShadowUploadCount_StartsAgainAfterAnHour(t *testing.T) {
	shadowUploadLimitsInTest(t, 10, 30)
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	now := start
	svc := newUploadCountSvc(&now)
	for i := 0; i < 10; i++ {
		require.NoError(t, svc.CountInventoryUpload(shadowTestOU))
	}
	now = start.Add(59 * time.Minute)
	require.ErrorIs(t, svc.CountInventoryUpload(shadowTestOU), utils.ErrShadowInventoryUploadLimit)
	now = start.Add(time.Hour)
	for i := 0; i < 10; i++ {
		require.NoError(t, svc.CountInventoryUpload(shadowTestOU), "a new hour, upload %d", i+1)
	}
	require.ErrorIs(t, svc.CountInventoryUpload(shadowTestOU), utils.ErrShadowInventoryUploadLimit)
}

func TestShadowUploadCount_EachOrganizationHasItsOwnCount(t *testing.T) {
	shadowUploadLimitsInTest(t, 10, 30)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	svc := newUploadCountSvc(&now)
	for i := 0; i < 30; i++ {
		require.NoError(t, svc.CountResultUpload(shadowTestOU))
	}
	require.ErrorIs(t, svc.CountResultUpload(shadowTestOU), utils.ErrShadowResultUploadLimit)
	for i := 0; i < 30; i++ {
		require.NoError(t, svc.CountResultUpload("another-org"), "upload %d", i+1)
	}
	require.ErrorIs(t, svc.CountResultUpload("another-org"), utils.ErrShadowResultUploadLimit)
}

// The limits come from the configuration.
func TestShadowUploadCount_ConfiguredLimits(t *testing.T) {
	shadowUploadLimitsInTest(t, 2, 3)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	svc := newUploadCountSvc(&now)
	for i := 0; i < 2; i++ {
		require.NoError(t, svc.CountInventoryUpload(shadowTestOU))
	}
	require.ErrorIs(t, svc.CountInventoryUpload(shadowTestOU), utils.ErrShadowInventoryUploadLimit)
	for i := 0; i < 3; i++ {
		require.NoError(t, svc.CountResultUpload(shadowTestOU))
	}
	err := svc.CountResultUpload(shadowTestOU)
	require.ErrorIs(t, err, utils.ErrShadowResultUploadLimit)
	assert.Contains(t, err.Error(), "uploaded 3 scan results")
}
