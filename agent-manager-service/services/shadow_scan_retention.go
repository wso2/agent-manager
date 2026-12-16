// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// shadowPruneTimeout bounds one delete of old scans.
const shadowPruneTimeout = 30 * time.Second

// pruneShadowScans deletes the old finished scans of connectionIDs, the
// connections of an org's scan that just finished, past the newest
// SHADOW_AGENTS_SCANS_KEPT_PER_SOURCE of each (see
// repositories.ShadowAgentRepository.PruneScans). It runs after the scan is
// saved, for at most shadowPruneTimeout even when ctx is cancelled, and a
// failure is only logged: it never fails the scan.
func pruneShadowScans(
	ctx context.Context, repo repositories.ShadowAgentRepository, logger *slog.Logger,
	ouID string, connectionIDs []string,
) {
	if prune := shadowScanPrune(repo, logger, ouID, connectionIDs); prune != nil {
		prune(ctx)
	}
}

// pruneScansLater runs pruneShadowScans in its own goroutine, so a request
// that finished a scan, and the upload slot it may hold, does not wait for
// the delete. Tests wait for it with s.prunes.
func (s *shadowAgentService) pruneScansLater(ctx context.Context, ouID string, connectionIDs []string) {
	prune := shadowScanPrune(s.repo, s.logger, ouID, connectionIDs)
	if prune == nil {
		return
	}
	s.prunes.Add(1)
	go func() {
		defer s.prunes.Done()
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("Deleting old shadow agent scans panicked", "orgId", ouID, "panic", r)
			}
		}()
		prune(ctx)
	}()
}

// shadowScanPrune reads the connections and the count to keep now, and
// returns the delete to run, or nil when the scan lists no connection.
func shadowScanPrune(
	repo repositories.ShadowAgentRepository, logger *slog.Logger, ouID string, connectionIDs []string,
) func(context.Context) {
	ids := make([]uuid.UUID, 0, len(connectionIDs))
	for _, s := range connectionIDs {
		if id, err := uuid.Parse(s); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	keep := max(config.GetConfig().ShadowAgentsScansKeptPerSource, 1)
	return func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shadowPruneTimeout)
		defer cancel()
		n, err := repo.PruneScans(ctx, ouID, ids, keep)
		if err != nil {
			logger.Warn("Failed to delete old shadow agent scans", "orgId", ouID, "error", err)
			return
		}
		if n > 0 {
			logger.Info("Deleted old shadow agent scans", "orgId", ouID, "scans", n, "keptPerSource", keep)
		}
	}
}
