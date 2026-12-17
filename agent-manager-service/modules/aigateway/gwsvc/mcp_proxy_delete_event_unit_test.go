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
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// Deleting an MCP proxy publishes mcpcatalogv1.ProxyDeleted in the delete's own transaction, so
// the event and the delete are kept or rolled back together.
func TestMCPProxyDeletePublishesInItsTransaction(t *testing.T) {
	proxy := newDeleteTestProxy("gh-proxy", uuid.New())
	// The transaction the delete runs in, and how it ended.
	deleteTx := &gorm.DB{}
	var txErr error
	newService := func() *MCPProxyService {
		txErr = nil
		return &MCPProxyService{
			repo: &gwrepomocks.MCPProxyRepositoryMock{
				GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil },
				DeleteTxFunc:    func(context.Context, *gorm.DB, uuid.UUID, string) error { return nil },
			},
			endpointRepo: &gwrepomocks.MCPProxyEndpointRepositoryMock{
				ListEndpointEnvironmentsByProxyFunc: func(context.Context, uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error) {
					return []gwmodels.MCPProxyEndpointEnvironment{}, nil
				},
			},
			mcpProxyScopeRepo: &gwrepomocks.MCPProxyScopeRepositoryMock{
				ListByProxyFunc: func(context.Context, uuid.UUID) ([]gwmodels.MCPProxyScope, error) {
					return []gwmodels.MCPProxyScope{}, nil
				},
			},
			coreAPI: &gwtest.Core{ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) {
				return []*modkit.Environment{}, nil
			}},
			logger:  discardLogger(),
			secrets: gwtest.NewSecrets(),
			tx: func(_ context.Context, fn func(*gorm.DB) error) error {
				txErr = fn(deleteTx)
				return txErr
			},
		}
	}

	t.Run("names the proxy", func(t *testing.T) {
		svc := newService()
		var got []mcpcatalogv1.ProxyDeletion
		svc.UseDeletePublisher(func(_ context.Context, tx *gorm.DB, d mcpcatalogv1.ProxyDeletion) error {
			assert.Same(t, deleteTx, tx)
			got = append(got, d)
			return nil
		})
		require.NoError(t, svc.Delete(context.Background(), "org-uuid", "gh-proxy"))
		assert.Equal(t, []mcpcatalogv1.ProxyDeletion{{OrgID: "org-uuid", ProxyID: proxy.UUID.String()}}, got)
	})
	t.Run("a failed publish rolls the delete back", func(t *testing.T) {
		svc := newService()
		down := errors.New("queue down")
		svc.UseDeletePublisher(func(context.Context, *gorm.DB, mcpcatalogv1.ProxyDeletion) error { return down })
		assert.ErrorIs(t, svc.Delete(context.Background(), "org-uuid", "gh-proxy"), down)
		assert.ErrorIs(t, txErr, down, "the transaction fails, so it is rolled back")
	})
}
