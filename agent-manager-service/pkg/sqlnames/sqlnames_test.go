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

package sqlnames_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlnames"
)

func TestConstraintNames(t *testing.T) {
	assert.Equal(t, "pk_agents", sqlnames.Constraint("pk", "agents", nil))
	assert.Equal(t, "uq_agents_org_id_name", sqlnames.Constraint("uq", "agents", []string{"org_id", "name"}))
	long := sqlnames.Constraint("uq", "mod_ai_gateway_mcp_proxy_endpoint_environments", []string{"mcp_proxy_id", "environment_id"})
	assert.Len(t, long, sqlnames.MaxLength)
	assert.True(t, strings.HasPrefix(long, "uq_mod_ai_gateway_mcp_proxy_endpoint_environments_mcp_"))
	assert.Equal(t, "uq_mod_ai_gateway_mcp_proxy_endpoint_environments_mcp__167b5681", long, "the name the generated schema has")
}
