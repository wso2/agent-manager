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
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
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
