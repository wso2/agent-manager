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

// Package services is Shadow AI Discovery's service layer: platform connections, scans and the agents they found.
// It is main's services/shadow_agent_service.go, ported to the module: a connection's credential is kept in the
// module's secrets (rt.Secrets()), the caller comes from modkit, and the routes record the audit trail.
package services

// These are main's scan command tests (services/shadow_runner_scan_unit_test.go)
// without the scan token: amp-2.x gives the scan command none, and its
// results file is always uploaded from the console.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories/repomocks"
)

func TestShadowCreateRunnerScan_CreatesPendingScanAndReturnsParts(t *testing.T) {
	conn := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Name: "GitHub", Provider: models.ShadowProviderGitHub}
	repo := shadowRepoWith(conn)
	var created *models.ShadowScan
	repo.CreatePendingScanFunc = func(_ context.Context, s *models.ShadowScan) error {
		created = s
		return nil
	}
	rec := &shadowDetailRecorder{}
	ctx := modkit.WithAuditScope(context.Background(), rec)

	got, err := newShadowSvc(repo).CreateRunnerScan(ctx, shadowTestOU, conn.ID, models.ShadowScanOptions{AIReview: true})
	require.NoError(t, err)

	require.NotNil(t, created)
	assert.Equal(t, models.ShadowScanPending, created.Status)
	assert.Equal(t, shadowTestOU, created.OrgID)
	assert.Equal(t, []string{conn.ID.String()}, created.ConnectionIDs)
	assert.Equal(t, models.ShadowScanOptions{AIReview: true}, created.Options)
	assert.Equal(t, created.ID, got.ScanID)
	assert.Equal(t, "scanner:test", got.Image, "the module setting scanner_image")

	assert.Equal(t, [3]string{AuditResourceConnection, conn.ID.String(), "GitHub"}, rec.resource)
	require.Len(t, rec.details, 1)
	assert.Equal(t, map[string]any{
		AuditDetailProvider: models.ShadowProviderGitHub, AuditDetailScanID: created.ID.String(),
	}, rec.details[0])
}

// Without the module setting scanner_image there is no image to run, so the
// scan command is refused before a scan is created.
func TestShadowCreateRunnerScan_NotSetUp(t *testing.T) {
	conn := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Provider: models.ShadowProviderGitHub}
	repo := shadowRepoWith(conn) // CreatePendingScan is nil: reaching it panics
	svc := newShadowSvc(repo)
	svc.scannerImage = ""
	_, err := svc.CreateRunnerScan(auditableCtx(t), shadowTestOU, conn.ID, models.ShadowScanOptions{})
	require.ErrorIs(t, err, models.ErrShadowScanCommandUnavailable)
	assert.Contains(t, err.Error(), SettingScannerImage)
}

// A platform deleted after it was read but before its scan was created is
// not found: no pending scan is left waiting for a platform that is gone.
func TestShadowCreateRunnerScan_PlatformDeletedMeanwhile(t *testing.T) {
	conn := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Provider: models.ShadowProviderGitHub}
	repo := shadowRepoWith(conn)
	repo.CreatePendingScanFunc = func(context.Context, *models.ShadowScan) error { return gorm.ErrRecordNotFound }
	_, err := newShadowSvc(repo).CreateRunnerScan(auditableCtx(t), shadowTestOU, conn.ID, models.ShadowScanOptions{})
	require.ErrorIs(t, err, models.ErrShadowConnectionNotFound)
}

func TestShadowCreateRunnerScan_RejectsInvalidRequests(t *testing.T) {
	cloud := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Provider: models.ShadowProviderOpenAI}
	source := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Provider: models.ShadowProviderGitHub}

	t.Run("cloud platform", func(t *testing.T) {
		_, err := newShadowSvc(shadowRepoWith(cloud)).CreateRunnerScan(auditableCtx(t), shadowTestOU, cloud.ID, models.ShadowScanOptions{})
		assert.ErrorIs(t, err, models.ErrInvalidInput)
	})
	t.Run("connection not found", func(t *testing.T) {
		_, err := newShadowSvc(shadowRepoWith(source)).CreateRunnerScan(auditableCtx(t), shadowTestOU, uuid.New(), models.ShadowScanOptions{})
		assert.ErrorIs(t, err, models.ErrShadowConnectionNotFound)
	})
	t.Run("repository failure is not not-found", func(t *testing.T) {
		repo := &repomocks.ShadowAgentRepositoryMock{
			GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
				return nil, errors.New("db down")
			},
		}
		_, err := newShadowSvc(repo).CreateRunnerScan(auditableCtx(t), shadowTestOU, source.ID, models.ShadowScanOptions{})
		require.Error(t, err)
		assert.NotErrorIs(t, err, models.ErrShadowConnectionNotFound)
	})
}
