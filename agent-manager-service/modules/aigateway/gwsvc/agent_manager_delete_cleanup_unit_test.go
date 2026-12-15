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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// stubAgentConfigurationService embeds the interface so only the two methods the
// cleanup path uses need stubbing; any other call panics on the nil interface,
// which is what makes an unexpected code path fail loudly.
type stubAgentConfigurationService struct {
	AgentConfigurationService

	ListIDsForAgentFunc        func(ctx context.Context, ouID string, agentID uuid.UUID) ([]uuid.UUID, error)
	DeleteForAgentDeletionFunc func(ctx context.Context, configUUID uuid.UUID, ouID string, agentID uuid.UUID, isExternalAgent bool) error
}

func (s *stubAgentConfigurationService) ListIDsForAgent(ctx context.Context, ouID string, agentID uuid.UUID) ([]uuid.UUID, error) {
	return s.ListIDsForAgentFunc(ctx, ouID, agentID)
}

func (s *stubAgentConfigurationService) DeleteForAgentDeletion(
	ctx context.Context, configUUID uuid.UUID, ouID string, agentID uuid.UUID, isExternalAgent bool,
) error {
	return s.DeleteForAgentDeletionFunc(ctx, configUUID, ouID, agentID, isExternalAgent)
}

// newAIAppServiceForCleanup builds a real AIApplicationService over mocked repos that
// report no applications, so the cleanup's final step is a no-op.
func newAIAppServiceForCleanup() *AIApplicationService {
	appRepo := &gwrepomocks.AIApplicationRepositoryMock{
		ListByAgentFunc: func(context.Context, string, uuid.UUID) ([]gwmodels.AIApplication, error) {
			return []gwmodels.AIApplication{}, nil
		},
		DeleteByAgentFunc: func(context.Context, string, uuid.UUID) error { return nil },
	}
	return NewAIApplicationService(appRepo, &gwrepomocks.GatewayRepositoryMock{}, nil, discardLogger())
}

// TestRevokeAgentConfigurations covers what keeps LLM proxy credentials from surviving an
// agent deletion: every configuration the agent owns is handed to DeleteForAgentDeletion once,
// a failure on one does not abandon the rest but is reported so the teardown is retried, and
// the per-agent AI application records go only once every configuration is gone.
func TestRevokeAgentConfigurations(t *testing.T) {
	const org = "acme"
	agent := uuid.New()

	newSvc := func(cfgSvc AgentConfigurationService) *AgentGatewayService {
		return &AgentGatewayService{
			agentConfigurationService: cfgSvc,
			aiApplicationService:      newAIAppServiceForCleanup(),
			logger:                    discardLogger(),
		}
	}

	listOf := func(ids ...uuid.UUID) func(context.Context, string, uuid.UUID) ([]uuid.UUID, error) {
		return func(_ context.Context, gotOU string, gotAgent uuid.UUID) ([]uuid.UUID, error) {
			assert.Equal(t, org, gotOU)
			assert.Equal(t, agent, gotAgent)
			return ids, nil
		}
	}

	t.Run("revokes every configuration the agent owns", func(t *testing.T) {
		first, second := uuid.New(), uuid.New()
		var revoked []uuid.UUID
		cfgSvc := &stubAgentConfigurationService{
			ListIDsForAgentFunc: listOf(first, second),
			DeleteForAgentDeletionFunc: func(_ context.Context, got uuid.UUID, gotOU string, gotAgent uuid.UUID, external bool) error {
				assert.Equal(t, org, gotOU)
				assert.Equal(t, agent, gotAgent)
				assert.True(t, external, "AMP 2.x registers external agents only")
				revoked = append(revoked, got)
				return nil
			},
		}
		require.NoError(t, newSvc(cfgSvc).revokeAgentConfigurations(context.Background(), org, agent))
		assert.ElementsMatch(t, []uuid.UUID{first, second}, revoked)
	})

	t.Run("reports a failure after trying the rest", func(t *testing.T) {
		doomed, healthy := uuid.New(), uuid.New()
		attempts := map[uuid.UUID]int{}
		cfgSvc := &stubAgentConfigurationService{
			ListIDsForAgentFunc: listOf(doomed, healthy),
			DeleteForAgentDeletionFunc: func(_ context.Context, got uuid.UUID, _ string, _ uuid.UUID, _ bool) error {
				attempts[got]++
				if got == doomed {
					return errors.New("external cleanup incomplete, DB record preserved for retry")
				}
				return nil
			},
		}
		err := newSvc(cfgSvc).revokeAgentConfigurations(context.Background(), org, agent)
		require.Error(t, err, "the teardown is retried")
		assert.Equal(t, 1, attempts[doomed])
		assert.Equal(t, 1, attempts[healthy])
	})

	t.Run("reports a list failure", func(t *testing.T) {
		cfgSvc := &stubAgentConfigurationService{
			ListIDsForAgentFunc: func(context.Context, string, uuid.UUID) ([]uuid.UUID, error) {
				return nil, errors.New("db unavailable")
			},
		}
		require.Error(t, newSvc(cfgSvc).revokeAgentConfigurations(context.Background(), org, agent))
	})
}
