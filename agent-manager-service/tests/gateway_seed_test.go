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

package tests

import (
	"testing"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
)

// seedIngressGatewayForDefaultEnvironment inserts an INGRESS gateway mapped to
// the default environment, because an API agent is published through its
// environment's ingress gateway and the test database carries none by default.
func seedIngressGatewayForDefaultEnvironment(t *testing.T, ouID string) uuid.UUID {
	t.Helper()
	gdb := db.GetDB()
	env := uuid.MustParse(apitestutils.DefaultEnvironmentUUID)
	dbtest.EnvironmentNamed(t, gdb, ouID, env, "default-"+env.String()[:8])
	return gwtest.GatewayIn(t, gdb, ouID, gwmodels.GatewayRoleIngress, env).UUID
}
