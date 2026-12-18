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

package repositories

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// A database the Model tables are missing from fails every read and write; the repositories return the failure
// rather than a not-found or an empty list.
func TestModelReposReturnDatabaseFailures(t *testing.T) {
	ctx := context.Background()
	empty, err := gorm.Open(sqlitedialect.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	org := uuid.NewString()
	models, endpoints := NewModelRepo(empty), NewModelEndpointRepo(empty)
	model := ModelInput{Handle: "chat", Version: "v1.0", ModelName: "chat", Targets: []ModelTargetInput{{Provider: "p", Name: "gpt-4o"}}}
	endpoint := ModelEndpointInput{Handle: "partners", Version: "v1.0", Context: "/partners", InboundFormat: "openai"}

	_, err = models.List(ctx, org, ModelFilter{})
	assert.Error(t, err)
	_, err = models.List(ctx, org, ModelFilter{Provider: "p", Endpoint: "partners"})
	assert.Error(t, err)
	_, err = models.Get(ctx, org, "chat")
	assert.Error(t, err)
	_, err = models.Resolve(ctx, org, model)
	assert.Error(t, err)
	_, err = models.Create(ctx, org, model)
	assert.Error(t, err)
	_, err = models.Update(ctx, org, model)
	assert.Error(t, err)
	assert.Error(t, models.Delete(ctx, org, "chat"))

	_, err = endpoints.List(ctx, org)
	assert.Error(t, err)
	_, err = endpoints.Get(ctx, org, "partners")
	assert.Error(t, err)
	_, err = endpoints.Create(ctx, org, endpoint)
	assert.Error(t, err)
	_, err = endpoints.Update(ctx, org, endpoint)
	assert.Error(t, err)
	assert.Error(t, endpoints.Delete(ctx, org, "partners"))

	// An organization id that is not a UUID is refused before any read.
	_, err = models.Get(ctx, "not-an-org", "chat")
	assert.Error(t, err)
	_, err = endpoints.Get(ctx, "not-an-org", "partners")
	assert.Error(t, err)
}
