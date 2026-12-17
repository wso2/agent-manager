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

package gwsvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// splitOrg carries a line break, so a log line built from it unchanged would read as two entries.
const splitOrg = "org\n{\"level\":\"INFO\",\"msg\":\"forged\"}"

// logRecords parses the captured JSON log lines, failing on any line that is not a whole record.
func logRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record), "log line is not one JSON record: %q", line)
		records = append(records, record)
	}
	return records
}

// requireLogged finds the record with msg and checks each field holds no line break.
func requireLogged(t *testing.T, buf *bytes.Buffer, msg string, fields ...string) map[string]any {
	t.Helper()
	for _, record := range logRecords(t, buf) {
		require.NotEqual(t, "forged", record["msg"])
		if record["msg"] != msg {
			continue
		}
		for _, field := range fields {
			value, ok := record[field].(string)
			require.True(t, ok, "field %s missing from %q", field, msg)
			require.NotContains(t, value, "\n")
		}
		return record
	}
	t.Fatalf("no log record %q in %s", msg, buf.String())
	return nil
}

func TestLLMProviderServiceGet_EmptyIDLogsCleanOrg(t *testing.T) {
	buf := captureSecurityLogs(t)
	svc := &LLMProviderService{providerRepo: &gwrepomocks.LLMProviderRepositoryMock{}}

	_, err := svc.Get(context.Background(), "", splitOrg)

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	record := requireLogged(t, buf, "LLMProviderService.Get: providerID is empty", "ouID")
	require.Equal(t, strings.ReplaceAll(splitOrg, "\n", ""), record["ouID"])
}

func TestLLMProviderServiceGet_LookupOutcomes(t *testing.T) {
	providerID := uuid.NewString()
	cases := []struct {
		name    string
		repoErr error
		wantErr error
		msg     string
	}{
		{"missing row", gorm.ErrRecordNotFound, gwerr.ErrLLMProviderNotFound, "LLMProviderService.Get: provider not found"},
		{"no row and no error", nil, gwerr.ErrLLMProviderNotFound, "LLMProviderService.Get: provider not found"},
		{"lookup fails", errors.New("db down"), nil, "LLMProviderService.Get: failed to get provider"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureSecurityLogs(t)
			repo := &gwrepomocks.LLMProviderRepositoryMock{
				GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return nil, tc.repoErr },
			}
			svc := &LLMProviderService{providerRepo: repo}

			_, err := svc.Get(context.Background(), providerID, splitOrg)

			require.Error(t, err)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			}
			requireLogged(t, buf, tc.msg, "ouID", "providerID")
		})
	}
}

func TestLLMProviderServiceUpdateAndSync_SaveFailureLogsCleanIDs(t *testing.T) {
	buf := captureSecurityLogs(t)
	svc := &LLMProviderService{providerRepo: &gwrepomocks.LLMProviderRepositoryMock{}}

	// No updates fails the save before any lookup.
	_, err := svc.UpdateAndSync(context.Background(), uuid.NewString(), splitOrg, nil, nil, nil)

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	requireLogged(t, buf, "LLMProviderService.UpdateAndSync: failed to update provider", "ouID", "providerID")
}

func TestLLMProviderServiceUpdateAndSync_InvalidGatewayIDLogsCleanID(t *testing.T) {
	buf := captureSecurityLogs(t)
	providerRepo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: uuid.MustParse(id)}, nil
		},
		SaveGatewayConfigFunc: func(context.Context, *gwmodels.LLMProvider) error { return nil },
	}
	deploymentSvc := &LLMProviderDeploymentService{
		deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
			PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) { return nil, nil },
		},
		gatewayRepo: &gwrepomocks.GatewayRepositoryMock{},
	}
	svc := &LLMProviderService{providerRepo: providerRepo, gatewayRepo: &gwrepomocks.GatewayRepositoryMock{}}

	resp, err := svc.UpdateAndSync(context.Background(), uuid.NewString(), "org",
		&gwmodels.LLMProvider{}, []string{"gw\nfake"}, deploymentSvc)

	if err != nil {
		require.NotErrorIs(t, err, httpx.ErrInvalidInput)
	} else {
		require.Len(t, resp.Deployments, 1)
		require.False(t, resp.Deployments[0].Success)
	}
	record := requireLogged(t, buf, "LLMProviderService.UpdateAndSync: invalid gateway UUID", "gatewayID")
	require.Equal(t, "gwfake", record["gatewayID"])
}

func TestLLMProviderServiceUpdateCatalogStatus_MissingProviderLogsCleanIDs(t *testing.T) {
	cases := []struct {
		name    string
		repoErr error
		msg     string
	}{
		{"missing row", gorm.ErrRecordNotFound, "LLMProviderService.UpdateCatalogStatus: provider not found"},
		{"no row and no error", nil, "LLMProviderService.UpdateCatalogStatus: provider not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureSecurityLogs(t)
			repo := &gwrepomocks.LLMProviderRepositoryMock{
				GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return nil, tc.repoErr },
			}
			svc := &LLMProviderService{db: memoryDB(t), providerRepo: repo}

			_, err := svc.UpdateCatalogStatus(context.Background(), uuid.NewString(), splitOrg, true)

			require.ErrorIs(t, err, gwerr.ErrLLMProviderNotFound)
			requireLogged(t, buf, tc.msg, "ouID", "providerID")
		})
	}
}

func TestDeployLLMProvider_FailuresLogCleanIDs(t *testing.T) {
	egress := newGateway(t, gwmodels.GatewayRoleEgress, true)
	egress.OUID = splitOrg
	gateways := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return egress, nil },
	}
	providerUUID := uuid.New()
	found := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: providerUUID}, nil
		},
		GetByHandleFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: providerUUID}, nil
		},
	}
	req := &gwmodels.DeployAPIRequest{GatewayID: egress.UUID.String()}

	t.Run("gateway in another org", func(t *testing.T) {
		buf := captureSecurityLogs(t)
		svc := &LLMProviderDeploymentService{gatewayRepo: gateways, providerRepo: found}
		_, err := svc.DeployLLMProvider(context.Background(), providerUUID.String(), req, "org\nother")
		require.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
		requireLogged(t, buf, "LLMProviderDeploymentService.DeployLLMProvider: gateway not found or org mismatch", "ouID", "providerID", "gatewayID")
	})

	t.Run("provider lookup fails", func(t *testing.T) {
		buf := captureSecurityLogs(t)
		failing := &gwrepomocks.LLMProviderRepositoryMock{
			GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
				return nil, errors.New("db down")
			},
		}
		svc := &LLMProviderDeploymentService{gatewayRepo: gateways, providerRepo: failing}
		_, err := svc.DeployLLMProvider(context.Background(), providerUUID.String(), req, splitOrg)
		require.Error(t, err)
		requireLogged(t, buf, "LLMProviderDeploymentService.DeployLLMProvider: failed to get provider", "ouID", "providerID")
	})

	t.Run("deploy fails", func(t *testing.T) {
		buf := captureSecurityLogs(t)
		svc := &LLMProviderDeploymentService{
			gatewayRepo:  gateways,
			providerRepo: found,
			deploymentRepo: &gwrepomocks.DeploymentRepositoryMock{
				PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) { return nil, nil },
			},
			tx: func(context.Context, func(*gorm.DB) error) error { return errors.New("tx failed") },
		}
		_, err := svc.DeployLLMProvider(context.Background(), "provider\nid", req, splitOrg)
		require.ErrorContains(t, err, "failed to create deployment")
		requireLogged(t, buf, "LLMProviderDeploymentService.DeployLLMProvider: failed to deploy", "providerID")
	})
}

// memoryDB opens a private in-memory SQLite database, so code that only needs to open a transaction runs without a server.
func memoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	g, err := gorm.Open(sqlitedialect.Open("file:"+t.Name()+"?mode=memory"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := g.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return g
}
