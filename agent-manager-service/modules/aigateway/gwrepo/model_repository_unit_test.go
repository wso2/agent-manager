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
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// A database the module's tables are missing from fails every read and write; the repo returns each failure
// rather than a Model or endpoint without its gateway config.
func TestModelRepoReturnsDatabaseFailures(t *testing.T) {
	ctx := context.Background()
	empty, err := gorm.Open(sqlitedialect.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	org := uuid.NewString()
	modelID, endpointID := uuid.New(), uuid.New()
	core := &gwtest.Core{}
	core.AddModel(org, modkit.Model{ID: modelID.String(), Handle: "chat", Version: "v1.0", ModelName: "chat"})
	core.AddModelEndpoint(org, modkit.ModelEndpoint{ID: endpointID.String(), Handle: "partners", Version: "v1.0", Context: "/partners"})
	repo := NewModelRepo(empty, core)

	_, err = repo.GetModel(ctx, org, modelID)
	assert.Error(t, err)
	_, err = repo.GetModelByHandle(ctx, org, "chat")
	assert.Error(t, err)
	_, err = repo.ListModels(ctx, org)
	assert.Error(t, err)
	_, err = repo.GetEndpoint(ctx, org, endpointID)
	assert.Error(t, err)
	_, err = repo.GetEndpointByHandle(ctx, org, "partners")
	assert.Error(t, err)
	_, err = repo.ListEndpoints(ctx, org)
	assert.Error(t, err)
	unknown, err := repo.Providers(ctx, org, []uuid.UUID{uuid.New()})
	require.NoError(t, err, "a provider the core doesn't know is skipped")
	assert.Empty(t, unknown)
	providerID := uuid.New()
	core.AddLLMProvider(org, modkit.LLMProvider{ID: providerID.String(), Handle: "openai-main"}, "")
	_, err = repo.Providers(ctx, org, []uuid.UUID{providerID})
	assert.Error(t, err)

	m := &gwmodels.Model{UUID: modelID, OrgID: org, Core: modkit.Model{ID: modelID.String(), Handle: "chat", Version: "v1.0"}}
	assert.Error(t, repo.SaveModelGateway(ctx, m, gwmodels.ModelGateway{}))
	e := &gwmodels.ModelEndpoint{UUID: endpointID, OrgID: org, Core: modkit.ModelEndpoint{ID: endpointID.String(), Handle: "partners", Version: "v1.0"}}
	assert.Error(t, repo.SaveEndpointGateway(ctx, e, gwmodels.ModelEndpointGateway{}))

	// A core row whose id is not a UUID is refused before any read.
	bad := &gwtest.Core{}
	bad.AddModel(org, modkit.Model{ID: "not-a-uuid", Handle: "odd"})
	bad.AddModelEndpoint(org, modkit.ModelEndpoint{ID: "not-a-uuid", Handle: "odd-ep"})
	_, err = NewModelRepo(empty, bad).ListModels(ctx, org)
	assert.ErrorContains(t, err, "invalid id")
	_, err = NewModelRepo(empty, bad).ListEndpoints(ctx, org)
	assert.ErrorContains(t, err, "invalid id")
}
