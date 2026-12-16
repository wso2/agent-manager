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

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// A template's gateway settings are empty until set, replaced by a second
// Put, and gone once the template's delete removes them.
func TestLLMProviderTemplateConfigRepoLifecycle(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateConfigRepo(db.GetDB())

	got, err := repo.Get(ou, "custom-tpl")
	require.NoError(t, err)
	require.Equal(t, gwmodels.TokenExtraction{}, got)

	first := gwmodels.TokenExtraction{PromptTokens: &gwmodels.ExtractionIdentifier{Location: "payload", Identifier: "$.usage.in"}}
	require.NoError(t, repo.Put(ou, "custom-tpl", first))
	second := gwmodels.TokenExtraction{TotalTokens: &gwmodels.ExtractionIdentifier{Location: "header", Identifier: "x-total"}}
	require.NoError(t, repo.Put(ou, "custom-tpl", second))

	got, err = repo.Get(ou, "custom-tpl")
	require.NoError(t, err)
	require.Equal(t, second, got, "a Put replaces the settings")

	other, err := repo.Get(newOrg(t), "custom-tpl")
	require.NoError(t, err)
	require.Equal(t, gwmodels.TokenExtraction{}, other, "settings are per organization")

	require.NoError(t, DeleteLLMProviderTemplateConfig(db.GetDB(), ou, "custom-tpl"))
	got, err = repo.Get(ou, "custom-tpl")
	require.NoError(t, err)
	require.Equal(t, gwmodels.TokenExtraction{}, got)
}

// PutTx writes inside the caller's transaction, creating then replacing, with no savepoint.
func TestTemplateConfigPutTxUsesNoSavepoint(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateConfigRepo(db.GetDB())
	recording, statements := gwtest.RecordStatements(db.GetDB())

	first := gwmodels.TokenExtraction{PromptTokens: &gwmodels.ExtractionIdentifier{Location: "payload", Identifier: "$.usage.in"}}
	second := gwmodels.TokenExtraction{TotalTokens: &gwmodels.ExtractionIdentifier{Location: "header", Identifier: "x-total"}}
	require.NoError(t, recording.Transaction(func(tx *gorm.DB) error {
		if err := repo.PutTx(context.Background(), tx, ou, "tx-tpl", first); err != nil {
			return err
		}
		return repo.PutTx(context.Background(), tx, ou, "tx-tpl", second)
	}))

	require.Zero(t, statements.Savepoints())
	got, err := repo.Get(ou, "tx-tpl")
	require.NoError(t, err)
	require.Equal(t, second, got, "the second PutTx replaces the first")
}
