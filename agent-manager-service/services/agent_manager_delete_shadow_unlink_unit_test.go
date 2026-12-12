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

package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// setShadowAgentsEnabled sets SHADOW_AGENTS_ENABLED for one test.
func setShadowAgentsEnabled(t *testing.T, on bool) {
	t.Helper()
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsEnabled
	cfg.ShadowAgentsEnabled = on
	t.Cleanup(func() { cfg.ShadowAgentsEnabled = prev })
}

// A Shadow Agent Discovery finding onboarded as an agent stays "Managed" until
// the link is removed, so deleting the agent must remove it (issue #2720).
func TestDeleteAgentUnlinksDiscoveredAgents(t *testing.T) {
	setShadowAgentsEnabled(t, true)
	const org, proj, agent = "org-a", "project-a", "agent-a"

	run := func(t *testing.T, deleteErr, unlinkErr error) (*repomocks.ShadowAgentRepositoryMock, []string, error) {
		t.Helper()
		var events []string
		oc := deletableAgentOC(func(context.Context) error {
			events = append(events, "component-delete")
			return deleteErr
		})
		shadow := &repomocks.ShadowAgentRepositoryMock{
			UnlinkAgentFunc: func(_ context.Context, _, _, _ string) (int64, error) {
				events = append(events, "unlink")
				return 2, unlinkErr
			},
		}
		manager := deletionManager(oc, nil)
		manager.shadowAgentRepo = shadow
		_, err := manager.DeleteAgent(auditableCtx(t), org, proj, agent)
		return shadow, events, err
	}

	t.Run("unlinks the agent's findings once the component is deleted", func(t *testing.T) {
		shadow, events, err := run(t, nil, nil)

		require.NoError(t, err)
		require.Len(t, shadow.UnlinkAgentCalls(), 1)
		call := shadow.UnlinkAgentCalls()[0]
		assert.Equal(t, org, call.OuID)
		assert.Equal(t, proj, call.Project)
		assert.Equal(t, agent, call.Agent)
		assert.Equal(t, []string{"component-delete", "unlink"}, events)
	})

	t.Run("a failed unlink does not fail the delete", func(t *testing.T) {
		shadow, _, err := run(t, nil, errors.New("db unavailable"))

		require.NoError(t, err)
		assert.Len(t, shadow.UnlinkAgentCalls(), 1)
	})

	t.Run("deleting an agent that is already gone unlinks it too", func(t *testing.T) {
		// A retry repairs a link an earlier delete left behind.
		shadow, _, err := run(t, utils.ErrNotFound, nil)

		require.NoError(t, err)
		require.Len(t, shadow.UnlinkAgentCalls(), 1)
		assert.Equal(t, agent, shadow.UnlinkAgentCalls()[0].Agent)
	})

	t.Run("a component delete that fails keeps the link", func(t *testing.T) {
		shadow, _, err := run(t, errors.New("openchoreo unavailable"), nil)

		require.Error(t, err)
		assert.Empty(t, shadow.UnlinkAgentCalls())
	})
}

// While Shadow Agent Discovery is off (SHADOW_AGENTS_ENABLED), deleting an
// agent never queries the shadow tables, which a database that never ran their
// migration lacks.
func TestDeleteAgentSkipsShadowUnlinkWhileOff(t *testing.T) {
	setShadowAgentsEnabled(t, false)
	for name, deleteErr := range map[string]error{
		"the component is deleted":  nil,
		"the agent is already gone": utils.ErrNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			oc := deletableAgentOC(func(context.Context) error { return deleteErr })
			shadow := &repomocks.ShadowAgentRepositoryMock{
				UnlinkAgentFunc: func(context.Context, string, string, string) (int64, error) {
					return 0, nil
				},
			}
			manager := deletionManager(oc, nil)
			manager.shadowAgentRepo = shadow
			_, err := manager.DeleteAgent(auditableCtx(t), "org-a", "project-a", "agent-a")

			require.NoError(t, err)
			assert.Empty(t, shadow.UnlinkAgentCalls())
		})
	}
}
