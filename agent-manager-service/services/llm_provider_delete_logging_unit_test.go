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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const forgedGatewayID = "gw-evil\r\nlevel=ERROR msg=forged\x1b[31m"

// captureLogs routes the default logger to a JSON buffer for the test.
func captureDeleteLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// loggedErrors returns the "errors" attribute of the record with message msg.
func loggedErrors(t *testing.T, buf *bytes.Buffer, msg string) []string {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec struct {
			Msg    string   `json:"msg"`
			Errors []string `json:"errors"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if rec.Msg == msg {
			return rec.Errors
		}
	}
	t.Fatalf("no log record with msg %q", msg)
	return nil
}

func assertNoControlChars(t *testing.T, entries []string) {
	t.Helper()
	require.NotEmpty(t, entries)
	for _, e := range entries {
		assert.NotContains(t, e, "\n")
		assert.NotContains(t, e, "\r")
		assert.NotContains(t, e, "\x1b")
		assert.Contains(t, e, "gw-evil")
	}
}

func TestDelete_AllUndeploymentsFailedLogsSanitizedErrors(t *testing.T) {
	buf := captureDeleteLogs(t)
	created := createdProvider()

	providerRepo := &repomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc:            func(_, _ string) (*models.LLMProvider, error) { return created, nil },
		HasAssociatedProxiesFunc: func(_ context.Context, _ uuid.UUID) (bool, error) { return false, nil },
		MarkDeletingFunc:         func(_ uuid.UUID) (bool, error) { return true, nil },
		ClearDeletingFunc:        func(_ uuid.UUID) error { return nil },
	}
	deploymentRepo := &repomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
			return []string{forgedGatewayID}, nil
		},
		GetDeploymentsWithStateFunc: func(string, string, *string, *string, int) ([]*models.Deployment, error) {
			return nil, errors.New("unreachable\nlevel=INFO msg=forged")
		},
	}
	svc := &LLMProviderService{providerRepo: providerRepo}
	deploymentSvc := &LLMProviderDeploymentService{providerRepo: providerRepo, deploymentRepo: deploymentRepo}

	err := svc.Delete(context.Background(), created.UUID.String(), "ou-acme", deploymentSvc)

	require.ErrorIs(t, err, utils.ErrLLMProviderUndeployFailed)
	assert.Contains(t, err.Error(), forgedGatewayID, "the returned error keeps the original entries")
	assertNoControlChars(t, loggedErrors(t, buf, "LLMProviderService.Delete: all undeployments failed"))
}

func TestDelete_PartialUndeploymentFailureLogsSanitizedErrors(t *testing.T) {
	buf := captureDeleteLogs(t)
	deployed := models.DeploymentStatusDeployed
	created := createdProvider()
	gatewayID := uuid.New()
	deployment := &models.Deployment{
		DeploymentID: uuid.New(),
		ArtifactUUID: created.UUID,
		GatewayUUID:  gatewayID,
		Status:       &deployed,
	}

	providerRepo := &repomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc:            func(_, _ string) (*models.LLMProvider, error) { return created, nil },
		MarkDeletingFunc:         func(_ uuid.UUID) (bool, error) { return true, nil },
		HasAssociatedProxiesFunc: func(_ context.Context, _ uuid.UUID) (bool, error) { return false, nil },
		ClearDeletingFunc:        func(_ uuid.UUID) error { return nil },
		DeleteTxFunc:             func(context.Context, *gorm.DB, string, string) error { return nil },
	}
	deploymentRepo := &repomocks.DeploymentRepositoryMock{
		DeleteEventGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
			return []string{gatewayID.String()}, nil
		},
		PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
			return []string{gatewayID.String(), forgedGatewayID}, nil
		},
		GetDeploymentsWithStateFunc: func(_ string, _ string, gw *string, _ *string, _ int) ([]*models.Deployment, error) {
			if gw != nil && *gw == forgedGatewayID {
				return nil, errors.New("unreachable\nlevel=INFO msg=forged")
			}
			return []*models.Deployment{deployment}, nil
		},
		GetWithStateFunc: func(string, string, string) (*models.Deployment, error) { return deployment, nil },
		BeginUndeployFunc: func(context.Context, *gorm.DB, models.Placement) (bool, error) {
			return true, nil
		},
		GetStatusRecordFunc: func(context.Context, models.Placement) (*models.DeploymentStatusRecord, error) {
			return &models.DeploymentStatusRecord{
				Status: models.DeploymentStatusUndeploying, PerformedAt: models.NewPerformedAt(time.Now()),
			}, nil
		},
	}
	deploymentRepo.WithTxFunc = func(*gorm.DB) repositories.DeploymentRepository { return deploymentRepo }
	deploymentSvc := &LLMProviderDeploymentService{
		tx:             sentinelTx,
		providerRepo:   providerRepo,
		deploymentRepo: deploymentRepo,
		core:           providerCore(deploymentRepo, &stubEventHub{}),
	}
	svc := &LLMProviderService{providerRepo: providerRepo}

	err := svc.Delete(context.Background(), created.UUID.String(), "ou-acme", deploymentSvc)

	require.NoError(t, err)
	assertNoControlChars(t, loggedErrors(t, buf, "LLMProviderService.Delete: some undeployments failed, continuing with deletion"))
}
