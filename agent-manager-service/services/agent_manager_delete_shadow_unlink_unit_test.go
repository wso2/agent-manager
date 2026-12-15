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
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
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

// Deleting an agent clears its discovered-agent link even while Shadow Agent
// Discovery is off (SHADOW_AGENTS_ENABLED), so turning it back on never shows a
// finding linked to an agent that is gone. A database without the shadow tables
// has no links to clear, so that is skipped without a warning; any other failure
// is logged as a warning. Neither fails the delete.
func TestDeleteAgentUnlinksDiscoveredAgentsWhileOff(t *testing.T) {
	setShadowAgentsEnabled(t, false)
	for name, tc := range map[string]struct {
		unlinkErr error
		wantWarn  bool
	}{
		"the link is cleared": {},
		"the shadow tables do not exist": {
			unlinkErr: fmt.Errorf("unlink: %w", &pgconn.PgError{Code: "42P01", Message: `relation "shadow_findings" does not exist`}),
		},
		"the unlink fails": {unlinkErr: errors.New("connection reset"), wantWarn: true},
	} {
		t.Run(name, func(t *testing.T) {
			oc := deletableAgentOC(func(context.Context) error { return nil })
			shadow := &repomocks.ShadowAgentRepositoryMock{
				UnlinkAgentFunc: func(context.Context, string, string, string) (int64, error) {
					return 1, tc.unlinkErr
				},
			}
			var logs bytes.Buffer
			manager := deletionManager(oc, nil)
			manager.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			manager.shadowAgentRepo = shadow
			_, err := manager.DeleteAgent(auditableCtx(t), "org-a", "project-a", "agent-a")

			require.NoError(t, err)
			require.Len(t, shadow.UnlinkAgentCalls(), 1)
			assert.Equal(t, "agent-a", shadow.UnlinkAgentCalls()[0].Agent)
			assert.Equal(t, tc.wantWarn, strings.Contains(logs.String(), "Failed to unlink discovered agents"))
		})
	}
}
