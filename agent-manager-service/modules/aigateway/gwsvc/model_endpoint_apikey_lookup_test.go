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

package gwsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// The endpoint key routes name an endpoint by UUID or handle, as the LLM provider key routes do.
func TestModelEndpointKeysFindTheEndpointByUUIDOrHandle(t *testing.T) {
	core := &gwtest.Core{}
	org := uuid.NewString()
	id := uuid.New()
	core.AddModelEndpoint(org, modkit.ModelEndpoint{ID: id.String(), Handle: "partners", Context: "/partners/v1"})
	svc := NewModelEndpointAPIKeyService(gwrepo.NewModelRepo(db.GetDB(), core), nil, nil, nil)

	byID, err := svc.endpoint(context.Background(), org, id.String())
	require.NoError(t, err)
	assert.Equal(t, "partners", byID.Handle())

	byHandle, err := svc.endpoint(context.Background(), org, "partners")
	require.NoError(t, err)
	assert.Equal(t, id, byHandle.UUID)

	_, err = svc.endpoint(context.Background(), org, uuid.NewString())
	assert.ErrorIs(t, err, gwerr.ErrModelEndpointNotFound)
	_, err = svc.endpoint(context.Background(), org, "missing")
	assert.ErrorIs(t, err, gwerr.ErrModelEndpointNotFound)
}
