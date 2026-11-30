//go:build integration

// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

var errRollBack = errors.New("roll back")

func artifactCount(t *testing.T, handle, ou string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Model(&gwmodels.Artifact{}).Where("handle = ? AND org_id = ?", handle, ou).Count(&n).Error)
	return n
}

func withTxProvider(handle string) *gwmodels.LLMProvider {
	return &gwmodels.LLMProvider{
		TemplateHandle: "openai",
		Configuration: gwmodels.LLMProviderConfig{
			Name: handle, Handle: handle, Version: "v1",
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://llm.example.com"}},
		},
	}
}

func TestProviderRepoWithTxRollsBack(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderRepo(gdb, gwtest.NewSecrets())
	ou := newOrg(t)
	handle := "prov-" + uuid.NewString()[:8]

	err := gdb.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, repo.WithTx(tx).Create(tx, withTxProvider(handle), handle, handle, "v1", ou))
		return errRollBack
	})
	require.ErrorIs(t, err, errRollBack)

	_, err = repo.GetByHandle(handle, ou)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Zero(t, artifactCount(t, handle, ou))
}

func TestProxyRepoWithTxRollsBack(t *testing.T) {
	gdb := db.GetDB()
	secrets := gwtest.NewSecrets()
	providers := NewLLMProviderRepo(gdb, secrets)
	repo := NewLLMProxyRepo(gdb, secrets)
	ou := newOrg(t)
	p, _ := covProvider(t, providers, ou, "sk-provider")
	project := dbtest.Project(t, gdb, ou, "wt-"+uuid.NewString()[:8])
	handle := "px-" + uuid.NewString()[:8]

	err := gdb.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, repo.WithTx(tx).Create(context.Background(),
			&gwmodels.LLMProxy{ProjectUUID: project, ProviderUUID: p.UUID}, handle, handle, "v1", ou))
		return errRollBack
	})
	require.ErrorIs(t, err, errRollBack)

	assert.Zero(t, artifactCount(t, handle, ou))
	exists, err := repo.Exists(handle, ou)
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestTemplateRepoWithTxRollsBack(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderTemplateRepo(gdb)
	ou := newOrg(t)
	handle := "tpl-" + uuid.NewString()[:8]

	err := gdb.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, repo.WithTx(tx).Create(&gwmodels.LLMProviderTemplate{OUID: ou, Handle: handle, Name: "T"}))
		return errRollBack
	})
	require.ErrorIs(t, err, errRollBack)

	_, err = repo.GetByHandle(handle, ou)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestProviderRepoWithTxUpdateCommits(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderRepo(gdb, gwtest.NewSecrets())
	ou := newOrg(t)
	p, handle := covProvider(t, repo, ou, "sk-provider")

	require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error {
		changed := withTxProvider(handle)
		changed.Configuration.Upstream.Main.URL = "https://changed.example.com"
		return repo.WithTx(tx).Update(context.Background(), changed, p.UUID.String(), ou)
	}))

	got, err := repo.GetByHandle(handle, ou)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "https://changed.example.com", got.Configuration.Upstream.Main.URL)
}

func TestProviderRepoWithTxUpdateRollsBack(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderRepo(gdb, gwtest.NewSecrets())
	ou := newOrg(t)
	p, handle := covProvider(t, repo, ou, "sk-provider")

	err := gdb.Transaction(func(tx *gorm.DB) error {
		changed := withTxProvider(handle)
		changed.Configuration.Upstream.Main.URL = "https://changed.example.com"
		require.NoError(t, repo.WithTx(tx).Update(context.Background(), changed, p.UUID.String(), ou))
		return errRollBack
	})
	require.ErrorIs(t, err, errRollBack)

	got, err := repo.GetByHandle(handle, ou)
	require.NoError(t, err)
	assert.Equal(t, "https://llm.example.com", got.Configuration.Upstream.Main.URL)
}
