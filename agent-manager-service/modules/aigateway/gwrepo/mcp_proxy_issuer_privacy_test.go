//go:build integration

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

package gwrepo

import (
	"bytes"
	"context"
	"log"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMCPProxyIssuerSQLPrivacy(t *testing.T) {
	ctx := context.Background()
	database := db.GetDB()
	ou := newOrg(t)
	proxies := NewMCPProxyRepo(database, repositories.NewCoreReadAPI(database, nil, nil))
	proxy := createMCPProxyForTest(t, proxies, ou, "privacy-probe", nil, nil, nil)
	var logs bytes.Buffer
	logged := database.Session(&gorm.Session{Logger: logger.New(log.New(&logs, "", 0), logger.Config{LogLevel: logger.Info})})
	repo := NewMCPProxyIssuerRepository(logged)
	identity := &gwmodels.MCPProxyIssuer{OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://private-tenant.example.com", Rules: []gwmodels.MCPProxyToolRule{{ToolName: "balance", Claims: `[{"claim":"roles","values":["private-role-marker"]}]`}}}
	require.NoError(t, repo.Create(ctx, identity))
	identity.Rules[0].Claims = `[{"claim":"roles","values":["changed-private-role-marker"]}]`
	require.NoError(t, repo.Replace(ctx, identity))
	_, err := repo.Get(ctx, ou, proxy.UUID, identity.UUID)
	require.NoError(t, err)
	bad := &gwmodels.MCPProxyIssuer{OrgID: ou, MCPProxyUUID: uuid.New(), Issuer: identity.Issuer}
	require.Error(t, repo.Create(ctx, bad))
	require.Contains(t, logs.String(), "[statement omitted]")
	for _, value := range []string{identity.Issuer, "private-role-marker", "changed-private-role-marker"} {
		require.NotContains(t, logs.String(), value)
	}
}
