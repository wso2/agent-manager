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
	"fmt"
	"strconv"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// shadowUploadCount counts the uploads of one kind made in the current hour,
// per organization, in this process. Make it with newShadowUploadCount.
type shadowUploadCount struct{ windowCount }

// newShadowUploadCount returns an hourly upload count.
func newShadowUploadCount() *shadowUploadCount {
	return &shadowUploadCount{windowCount{window: time.Hour}}
}

// take counts one upload of ouID at now. It fails with a
// *utils.ShadowLimitError for limitErr, counting nothing, when the
// organization has made perOrg uploads this hour; its message names the
// limit, what was uploaded, and when to try again.
func (c *shadowUploadCount) take(perOrg int, what string, limitErr error, ouID string, now time.Time) error {
	ends, ok := c.takeOrg(perOrg, ouID, now)
	if ok {
		return nil
	}
	return &utils.ShadowLimitError{Sentinel: limitErr, Message: fmt.Sprintf(
		"This organization uploaded %d %s in the last hour, the most it can. Try again after %s.",
		perOrg, what, shadowRetryAt(ends)), RetryAfter: ends.Sub(now)}
}

// shadowRetryAt is when an hourly count that ends at ends lets a request
// through, rounded up to the minute so a retry at that time is not refused.
func shadowRetryAt(ends time.Time) string {
	return ends.UTC().Add(time.Minute - time.Nanosecond).Truncate(time.Minute).Format("15:04 UTC")
}

// shadowScanCount counts the platform scans started in the current hour, per
// organization, in this process. Make it with newShadowScanCount.
type shadowScanCount struct{ windowCount }

// newShadowScanCount returns an hourly scan count.
func newShadowScanCount() *shadowScanCount {
	return &shadowScanCount{windowCount{window: time.Hour}}
}

// check fails with a *utils.ShadowLimitError for utils.ErrShadowScanLimit
// when ouID has started perOrg scans this hour at now; its message names the
// limit and when to try again. It counts nothing: record counts a scan once
// it is created.
func (c *shadowScanCount) check(perOrg int, ouID string, now time.Time) error {
	ends, ok := c.checkOrg(perOrg, ouID, now)
	if ok {
		return nil
	}
	return &utils.ShadowLimitError{Sentinel: utils.ErrShadowScanLimit, Message: fmt.Sprintf(
		"This organization started %d scans in the last hour, the most it can. Try again after %s.",
		perOrg, shadowRetryAt(ends)), RetryAfter: ends.Sub(now)}
}

// record counts one scan of ouID, created at now.
func (c *shadowScanCount) record(ouID string, now time.Time) {
	c.addOrg(ouID, now)
}

// CountInventoryUpload counts one inventory file upload of ouID, before its
// file is read.
func (s *shadowAgentService) CountInventoryUpload(ouID string) error {
	perOrg := max(config.GetConfig().ShadowAgentsInventoryUploadsPerHour, 1)
	return s.inventoryUploads.take(perOrg, "inventory files", utils.ErrShadowInventoryUploadLimit, ouID, s.now())
}

// CountResultUpload counts one source code scan results upload from the
// console, or one publish or part with a scan token, of ouID, before its body
// is read. Both share one count.
func (s *shadowAgentService) CountResultUpload(ouID string) error {
	perOrg := max(config.GetConfig().ShadowAgentsResultUploadsPerHour, 1)
	return s.resultUploads.take(perOrg, "scan results", utils.ErrShadowResultUploadLimit, ouID, s.now())
}

// checkStoredAgents refuses an inventory upload, or a scan results upload or
// publish, with a *utils.ShadowLimitError for
// utils.ErrShadowStoredAgentsLimit while the organization stores
// SHADOW_AGENTS_MAX_STORED_AGENTS finding rows or more, present or not. It is
// one count before the save, so an upload, or several running at once, may
// take the organization past the cap. Platform scans are never refused: they list the platforms' real
// agents.
func (s *shadowAgentService) checkStoredAgents(ctx context.Context, ouID string) error {
	stored, err := s.repo.CountStoredFindings(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to count the stored agents: %w", err)
	}
	limit := max(config.GetConfig().ShadowAgentsMaxStoredAgents, 1)
	if stored < int64(limit) {
		return nil
	}
	return &utils.ShadowLimitError{Sentinel: utils.ErrShadowStoredAgentsLimit, Message: fmt.Sprintf(
		"This organization stores %s discovered agents, the most it can. Delete the agents it no longer needs "+
			"in Unmanaged agents, or delete a source and its agents in Sources, then upload again.",
		withThousands(limit)), RetryAfter: 0}
}

// withThousands writes n with a comma between each group of three digits.
func withThousands(n int) string {
	out := strconv.Itoa(n)
	for i := len(out) - 3; i > 0 && out[i-1] != '-'; i -= 3 {
		out = out[:i] + "," + out[i:]
	}
	return out
}
