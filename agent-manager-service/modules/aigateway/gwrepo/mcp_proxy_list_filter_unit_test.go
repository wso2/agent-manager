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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// dryRunDB builds statements without a database connection.
func dryRunDB(t *testing.T) *gorm.DB {
	t.Helper()
	g, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=localhost user=x dbname=x"}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true})
	require.NoError(t, err)
	return g
}

func listSQL(t *testing.T, f MCPProxyListFilter) (string, []interface{}) {
	t.Helper()
	var out []*gwmodels.MCPProxy
	stmt := f.apply(dryRunDB(t).Model(&gwmodels.MCPProxy{}).
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_mcp_proxies.id = a.id"), "org-1").Find(&out).Statement
	return stmt.SQL.String(), stmt.Vars
}

func TestMCPProxyListFilterDefaultsToOrgOwnedOnly(t *testing.T) {
	sql, vars := listSQL(t, MCPProxyListFilter{})
	assert.Contains(t, sql, "mod_ai_gateway_mcp_proxies.project_id IS NULL")
	assert.NotContains(t, sql, "LIMIT")
	assert.Equal(t, []interface{}{"org-1", "McpProxy"}, vars)
}

func TestMCPProxyListFilterProjectOnly(t *testing.T) {
	p := "p-1"
	sql, vars := listSQL(t, MCPProxyListFilter{ProjectUUID: &p})
	assert.Contains(t, sql, "mod_ai_gateway_mcp_proxies.project_id = $3")
	assert.NotContains(t, sql, "IS NULL")
	assert.Equal(t, "p-1", vars[2])
}

func TestMCPProxyListFilterProjectPlusOrgOwned(t *testing.T) {
	p := "p-1"
	sql, vars := listSQL(t, MCPProxyListFilter{ProjectUUID: &p, IncludeOrgOwned: true})
	assert.Contains(t, sql, "(mod_ai_gateway_mcp_proxies.project_id = $3 OR mod_ai_gateway_mcp_proxies.project_id IS NULL)")
	assert.Equal(t, "p-1", vars[2])
}

func TestMCPProxyListFilterIgnoresIncludeOrgOwnedWithoutProject(t *testing.T) {
	sql, _ := listSQL(t, MCPProxyListFilter{IncludeOrgOwned: true})
	assert.Contains(t, sql, "mod_ai_gateway_mcp_proxies.project_id IS NULL")
}

func TestMCPProxyListFilterAllProjectsHasNoProjectPredicate(t *testing.T) {
	p := "p-1"
	sql, vars := listSQL(t, MCPProxyListFilter{AllProjects: true, ProjectUUID: &p, IncludeOrgOwned: true})
	assert.NotContains(t, sql[strings.Index(sql, "WHERE"):], "project_id")
	assert.Equal(t, []interface{}{"org-1", "McpProxy"}, vars)
}
