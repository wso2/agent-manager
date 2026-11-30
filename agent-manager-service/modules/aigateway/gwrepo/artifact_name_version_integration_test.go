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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func TestArtifactNameVersionTaken(t *testing.T) {
	ou := newOrg(t)
	repo := NewArtifactRepo(db.GetDB(), nil)
	held := newArtifact(t, ou, gwmodels.KindLLMProxy, "holder") // named "holder", version "v1.0"
	other := newArtifact(t, ou, gwmodels.KindLLMProvider, "other")

	taken, err := repo.NameVersionTaken(ou, "holder", "v1.0", nil)
	require.NoError(t, err)
	assert.True(t, taken, "any kind holds the pair")

	taken, err = repo.NameVersionTaken(ou, "holder", "v1.0", &held)
	require.NoError(t, err)
	assert.False(t, taken, "the excluded artifact does not count")

	taken, err = repo.NameVersionTaken(ou, "holder", "v1.0", &other)
	require.NoError(t, err)
	assert.True(t, taken, "another artifact's exclusion does not hide the holder")

	taken, err = repo.NameVersionTaken(ou, "holder", "v2.0", nil)
	require.NoError(t, err)
	assert.False(t, taken)

	taken, err = repo.NameVersionTaken(newOrg(t), "holder", "v1.0", nil)
	require.NoError(t, err)
	assert.False(t, taken, "another organization's artifact does not count")
}
