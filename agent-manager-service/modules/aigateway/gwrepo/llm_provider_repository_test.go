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
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func TestSaveGatewayConfigTxUsesNoSavepoint(t *testing.T) {
	ou := newOrg(t)
	recording, statements := gwtest.RecordStatements(db.GetDB())
	repo := NewLLMProviderRepo(db.GetDB(), &gwtest.Core{})
	id := uuid.Must(uuid.NewV7())
	one, two := "/one", "/two"
	provider := &gwmodels.LLMProvider{
		UUID: id, OrgID: ou, Configuration: gwmodels.LLMProviderConfig{Handle: "prov-" + id.String()[:8], Context: &one},
	}

	require.NoError(t, recording.Transaction(func(tx *gorm.DB) error {
		if err := repo.SaveGatewayConfigTx(context.Background(), tx, provider); err != nil {
			return err
		}
		// A second save takes the update path.
		provider.Configuration.Context = &two
		provider.Configuration.Policies = []gwmodels.LLMPolicy{{Name: "pii", Version: "v1"}}
		return repo.SaveGatewayConfigTx(context.Background(), tx, provider)
	}))

	assert.Positive(t, statements.Count())
	assert.Zero(t, statements.Savepoints(), "a managed unit's transaction refuses savepoints")
	var artifact gwmodels.Artifact
	require.NoError(t, db.GetDB().Where("id = ?", id).Take(&artifact).Error)
	assert.Equal(t, gwmodels.KindLLMProvider, artifact.Kind)
	assert.Equal(t, provider.Configuration.Handle, artifact.Handle)
	assert.True(t, artifact.InCatalog)
	var row gwmodels.LLMProviderGateway
	require.NoError(t, db.GetDB().Where("provider_id = ?", id).Take(&row).Error)
	assert.Equal(t, "/two", *row.Context)
	require.Len(t, row.Policies, 1)
}

func TestSaveGatewayConfigTxRefusesAnotherKind(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderRepo(db.GetDB(), &gwtest.Core{})
	id := uuid.Must(uuid.NewV7())
	require.NoError(t, db.GetDB().Create(&gwmodels.Artifact{
		UUID: id, OUID: ou, Handle: "agent-" + id.String()[:8], Name: "agent-" + id.String()[:8],
		Version: gwmodels.LLMProviderArtifactVersion, Kind: gwmodels.KindAgent,
	}).Error)

	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		return repo.SaveGatewayConfigTx(context.Background(), tx, &gwmodels.LLMProvider{
			UUID: id, OrgID: ou, Configuration: gwmodels.LLMProviderConfig{Handle: "x"},
		})
	})

	require.Error(t, err)
}

func TestModelsOnlyProviderHandles(t *testing.T) {
	ou, other := newOrg(t), newOrg(t)
	repo := NewLLMProviderRepo(db.GetDB(), &gwtest.Core{})
	ctx := context.Background()
	none, route := gwmodels.LLMProviderExposureNone, gwmodels.LLMProviderExposureRoute
	save := func(org, handle, exposure string) {
		t.Helper()
		ctxPath := "/" + handle
		require.NoError(t, repo.SaveGatewayConfig(ctx, &gwmodels.LLMProvider{
			UUID: uuid.Must(uuid.NewV7()), OrgID: org,
			Configuration: gwmodels.LLMProviderConfig{Handle: handle, Context: &ctxPath, Exposure: exposure},
		}))
	}
	save(ou, "zeta-direct", none)
	save(ou, "alpha-direct", none)
	save(ou, "routed", route)
	save(ou, "unset", "")
	save(other, "elsewhere", none)

	handles, err := ModelsOnlyProviderHandles(ctx, db.GetDB(), ou)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha-direct", "zeta-direct"}, handles, "only this org's Models-only providers, by handle")

	empty, err := ModelsOnlyProviderHandles(ctx, db.GetDB(), newOrg(t))
	require.NoError(t, err)
	assert.Equal(t, []string{}, empty, "an org with none answers an empty list, not null")
}
